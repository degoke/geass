package servernet

import (
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

var start = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

func server(name, private, public string) Server {
	s := Server{Name: name, Key: "key-" + name, Port: 51820}
	if private != "" {
		s.Private = netip.MustParseAddr(private)
	}
	if public != "" {
		s.Public = netip.MustParseAddr(public)
	}
	return s
}

func at(s string) netip.AddrPort { return netip.MustParseAddrPort(s) }

// tried steps a peer that never answers and returns the addresses it was given, in order.
func tried(self, peer Server, learned []netip.AddrPort, rounds int) []netip.AddrPort {
	picker, now := &Picker{}, start
	link := Link{Endpoint: netip.AddrPortFrom(peer.Public, peer.Port)}
	out := make([]netip.AddrPort, 0, rounds)
	for range rounds {
		set, _ := picker.Step(now, self, []Server{peer}, map[string]Link{peer.Key: link}, map[string][]netip.AddrPort{peer.Name: learned})
		if endpoint, ok := set[peer.Key]; ok {
			link.Endpoint = endpoint
		}
		out = append(out, link.Endpoint)
		now = now.Add(tryFor)
	}
	return out
}

func TestServersBehindOneRouterUseTheirPrivateAddress(t *testing.T) {
	got := tried(server("a", "192.168.1.10", "203.0.113.7"), server("b", "192.168.1.11", "203.0.113.7"), nil, 2)
	require.Equal(t, []netip.AddrPort{at("192.168.1.11:51820"), at("192.168.1.11:51820")}, got,
		"the router's address is this server's own and is never tried")
}

func TestServersInTwoCloudsTryThePublicAddressFirst(t *testing.T) {
	got := tried(server("aws", "172.31.4.10", "198.51.100.1"), server("gcp", "10.128.0.2", "203.0.113.7"), nil, 3)
	require.Equal(t, []netip.AddrPort{at("203.0.113.7:51820"), at("10.128.0.2:51820"), at("203.0.113.7:51820")}, got)
}

func TestAnEndpointAnotherServerUsesIsTried(t *testing.T) {
	got := tried(server("office", "192.168.1.10", "198.51.100.1"), server("clinic", "10.0.0.5", "203.0.113.7"),
		[]netip.AddrPort{at("203.0.113.7:40001")}, 3)
	require.Equal(t, []netip.AddrPort{at("203.0.113.7:51820"), at("203.0.113.7:40001"), at("10.0.0.5:51820")}, got)
}

func TestAnAddressKeepsItsTimeToAnswer(t *testing.T) {
	picker := &Picker{}
	self, peer := server("a", "10.0.0.1", "198.51.100.1"), server("b", "10.9.0.1", "203.0.113.7")
	links := map[string]Link{peer.Key: {Endpoint: at("203.0.113.7:51820")}}
	step := func(after time.Duration) int {
		set, _ := picker.Step(start.Add(after), self, []Server{peer}, links, nil)
		return len(set)
	}
	require.Zero(t, step(0), "it already has the first address")
	require.Zero(t, step(tryFor-time.Second))
	require.Equal(t, 1, step(tryFor))
}

func TestAWorkingPeerIsLeftAlone(t *testing.T) {
	picker := &Picker{}
	self, peer := server("aws", "172.31.4.10", "198.51.100.1"), server("gcp", "10.128.0.2", "203.0.113.7")
	links := map[string]Link{peer.Key: {Endpoint: at("203.0.113.7:9999"), LastHandshake: start}}
	set, states := picker.Step(start.Add(time.Minute), self, []Server{peer}, links, nil)
	require.Empty(t, set)
	require.Equal(t, []PeerState{{Name: "gcp", Connected: true, Endpoint: "203.0.113.7:9999", Since: start.Add(time.Minute)}}, states)

	set, states = picker.Step(start.Add(connectedFor), self, []Server{peer}, links, nil)
	require.False(t, states[0].Connected)
	require.Equal(t, at("203.0.113.7:51820"), set[peer.Key], "an address that stopped working is given up")
}

func TestAWorkingPeerAtTheSameSiteMovesToItsPrivateAddress(t *testing.T) {
	self, peer := server("a", "172.31.4.10", "198.51.100.1"), server("b", "172.31.4.11", "198.51.100.2")
	public, private := at("198.51.100.2:51820"), at("172.31.4.11:51820")
	begin := func() (*Picker, func(after time.Duration, endpoint netip.AddrPort, received int64) map[string]netip.AddrPort) {
		picker := &Picker{}
		step := func(after time.Duration, endpoint netip.AddrPort, received int64) map[string]netip.AddrPort {
			now := start.Add(after)
			set, _ := picker.Step(now, self, []Server{peer}, map[string]Link{peer.Key: {Endpoint: endpoint, LastHandshake: now, Received: received}}, nil)
			return set
		}
		require.Equal(t, private, step(0, public, 10)[peer.Key])
		return picker, step
	}

	_, step := begin()
	require.Empty(t, step(5*time.Second, private, 20), "it answered there")
	require.Empty(t, step(time.Hour, private, 30))

	_, step = begin()
	require.Empty(t, step(5*time.Second, private, 10))
	require.Equal(t, public, step(moveFor, private, 10)[peer.Key], "nothing arrived, so it goes back")
	require.Empty(t, step(moveFor+time.Minute, public, 40), "and is not moved again soon")
	require.Equal(t, private, step(moveEvery+time.Second, public, 50)[peer.Key])

	_, step = begin()
	require.Empty(t, step(5*time.Second, public, 20), "the peer's own traffic took it back")
}

func TestAPeerWireGuardDoesNotKnowIsSkipped(t *testing.T) {
	picker := &Picker{}
	set, states := picker.Step(start, server("a", "10.0.0.1", ""), []Server{server("b", "10.0.0.2", "")}, nil, nil)
	require.Empty(t, set)
	require.Empty(t, states)
}

func TestAPeerWithNoAddressDoesNotPanic(t *testing.T) {
	require.Equal(t, []netip.AddrPort{{}}, func() []netip.AddrPort {
		picker, peer := &Picker{}, Server{Name: "b", Key: "k", Port: 51820}
		set, _ := picker.Step(start, server("a", "10.0.0.1", ""), []Server{peer}, map[string]Link{"k": {}}, nil)
		return []netip.AddrPort{set["k"]}
	}())
}
