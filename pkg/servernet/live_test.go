//go:build live && linux

package servernet

import (
	"encoding/json"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestLive runs the picker on real WireGuard interfaces, in network namespaces: a cloud server, two servers behind the
// router of an office, and one behind the router of a clinic. The clinic's server has the private address of an office
// server. Run it as root in a container with hack/server-network-test.sh.
func TestLive(t *testing.T) {
	if name := os.Getenv("SERVERNET_AGENT"); name != "" {
		runLiveAgent(t, name)
		return
	}
	dir := t.TempDir()
	sh := func(script string) string {
		out, err := exec.Command("sh", "-ec", script).CombinedOutput()
		require.NoError(t, err, "%s\n%s", script, out)
		return strings.TrimSpace(string(out))
	}
	sh(`
	for ns in inet office clinic cloud a b d; do ip netns add $ns; ip -n $ns link set lo up; done
	ip -n inet link add br0 type bridge; ip -n inet link set br0 up
	wire() { ip link add v$1 netns $1 type veth peer name p$1 netns $2; ip -n $1 link set v$1 up; ip -n $2 link set p$1 up; ip -n $2 link set p$1 master br0; ip -n $1 addr add $3 dev v$1; }
	wire cloud inet 203.0.113.10/24; wire office inet 203.0.113.20/24; wire clinic inet 203.0.113.30/24
	for r in office clinic; do
	  ip -n $r link add br0 type bridge; ip -n $r link set br0 up; ip -n $r addr add 192.168.1.1/24 dev br0
	  ip netns exec $r sysctl -qw net.ipv4.ip_forward=1
	  ip netns exec $r iptables -t nat -A POSTROUTING -o v$r -j MASQUERADE
	  ip netns exec $r iptables -P INPUT DROP; ip netns exec $r iptables -P FORWARD DROP
	  ip netns exec $r iptables -A FORWARD -i br0 -j ACCEPT
	  ip netns exec $r iptables -A FORWARD -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT
	done
	# The router of the clinic changes the port, as many do.
	ip netns exec clinic iptables -t nat -I POSTROUTING -o vclinic -p udp --sport 51820 -j SNAT --to-source 203.0.113.30:40001
	wire a office 192.168.1.10/24; wire b office 192.168.1.11/24; wire d clinic 192.168.1.10/24
	for ns in a b d; do ip -n $ns route add default via 192.168.1.1; done`)

	servers := []Server{server("cloud", "10.0.0.5", "203.0.113.10"), server("a", "192.168.1.10", "203.0.113.20"),
		server("b", "192.168.1.11", "203.0.113.20"), server("d", "192.168.1.10", "203.0.113.30")}
	overlay := map[string]string{"cloud": "10.42.0.1", "a": "10.42.1.1", "b": "10.42.2.1", "d": "10.42.3.1"}
	for i := range servers {
		name := servers[i].Name
		servers[i].Key = sh(`umask 077; wg genkey > ` + dir + `/` + name + `.key; wg pubkey < ` + dir + `/` + name + `.key
		ip -n ` + name + ` link add flannel-wg type wireguard >&2
		ip netns exec ` + name + ` wg set flannel-wg listen-port 51820 private-key ` + dir + `/` + name + `.key
		ip -n ` + name + ` addr add ` + overlay[name] + `/16 dev flannel-wg; ip -n ` + name + ` link set flannel-wg up`)
	}
	// What flannel does: every peer at its public address.
	for _, self := range servers {
		for _, peer := range servers {
			if self.Name != peer.Name {
				sh(`ip netns exec ` + self.Name + ` wg set flannel-wg peer ` + peer.Key + ` persistent-keepalive 25 allowed-ips ` +
					overlay[peer.Name] + `/32 endpoint ` + peer.Public.String() + `:51820`)
			}
		}
	}
	reach := func(from, to string) bool {
		return exec.Command("ip", "netns", "exec", from, "ping", "-c1", "-W1", overlay[to]).Run() == nil
	}
	time.Sleep(6 * time.Second)
	require.True(t, reach("a", "cloud"), "a public server is reachable without the agent")
	require.False(t, reach("a", "b"), "two servers behind one router are not")
	require.False(t, reach("a", "d"), "nor are two behind routers, when one changes the port")

	raw, err := json.Marshal(servers)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "servers.json"), raw, 0o600))
	for _, s := range servers {
		cmd := exec.Command("ip", "netns", "exec", s.Name, os.Args[0], "-test.run", "^TestLive$")
		cmd.Env = append(os.Environ(), "SERVERNET_AGENT="+s.Name, "SERVERNET_DIR="+dir)
		cmd.Stderr = os.Stderr
		require.NoError(t, cmd.Start())
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	}
	started := time.Now()
	for _, pair := range [][2]string{{"a", "b"}, {"b", "a"}, {"cloud", "a"}, {"cloud", "b"}, {"d", "cloud"}, {"a", "d"}, {"d", "a"}} {
		require.Eventually(t, func() bool { return reach(pair[0], pair[1]) }, 90*time.Second, time.Second, "%s to %s\n%s", pair[0], pair[1],
			sh(`for ns in cloud a b d; do echo "== $ns"; ip netns exec $ns wg show flannel-wg | grep -vi 'private key'; done`))
		t.Logf("%s reaches %s after %s", pair[0], pair[1], time.Since(started).Round(time.Second))
	}
	require.Contains(t, sh(`ip netns exec a wg show flannel-wg endpoints`), "192.168.1.11:51820", "the office's servers talk directly")
	t.Logf("b reaches d: %t (both behind a router, and b does not have its router's port 51820)", reach("b", "d"))
}

func runLiveAgent(t *testing.T, name string) {
	dir := os.Getenv("SERVERNET_DIR")
	raw, err := os.ReadFile(filepath.Join(dir, "servers.json"))
	require.NoError(t, err)
	var all, peers []Server
	require.NoError(t, json.Unmarshal(raw, &all))
	var self Server
	for _, s := range all {
		if s.Name == name {
			self = s
		} else {
			peers = append(peers, s)
		}
	}
	kernel, err := NewKernel()
	require.NoError(t, err)
	picker := &Picker{}
	for {
		reports := map[string]string{}
		for _, peer := range peers {
			if raw, err := os.ReadFile(filepath.Join(dir, peer.Name+".report")); err == nil {
				reports[peer.Name] = string(raw)
			}
		}
		links, err := kernel.Links()
		require.NoError(t, err)
		var set map[string]netip.AddrPort
		set, states := picker.Step(time.Now(), self, peers, links, learnedFrom(reports, name))
		for key, endpoint := range set {
			require.NoError(t, kernel.SetEndpoint(key, endpoint))
		}
		report, err := json.Marshal(Report{At: time.Now(), Peers: states})
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(dir, name+".tmp"), report, 0o600))
		require.NoError(t, os.Rename(filepath.Join(dir, name+".tmp"), filepath.Join(dir, name+".report")))
		time.Sleep(lookEvery)
	}
}
