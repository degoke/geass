package servernet

import (
	"context"
	"encoding/json"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

type fakeWG struct {
	mtu   int
	links map[string]Link
	set   map[string]netip.AddrPort
}

func (f *fakeWG) LimitMTU(most int) error { f.mtu = most; return nil }

func (f *fakeWG) Links() (map[string]Link, error) { return f.links, nil }

func (f *fakeWG) SetEndpoint(key string, endpoint netip.AddrPort) error {
	f.set[key] = endpoint
	return nil
}

func node(name, private, public string) *corev1.Node {
	n := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: name, Annotations: map[string]string{
		annotationBackendType: "wireguard", annotationBackendData: `{"PublicKey":"key-` + name + `","Port":51820}`}}}
	n.Status.Addresses = []corev1.NodeAddress{{Type: corev1.NodeInternalIP, Address: private}, {Type: corev1.NodeExternalIP, Address: public}}
	return n
}

func TestTheAgentMovesAPeerAndReportsIt(t *testing.T) {
	ctx := context.Background()
	other, _ := json.Marshal(Report{At: start, Peers: []PeerState{{Name: "clinic", Connected: true, Endpoint: "203.0.113.7:40001"}}})
	c := fake.NewClientBuilder().WithObjects(
		node("office", "192.168.1.10", "198.51.100.1"), node("clinic", "10.0.0.5", "203.0.113.7"),
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: Namespace, Name: ReportName}, Data: map[string]string{"cloud": string(other)}},
	).Build()
	wg := &fakeWG{links: map[string]Link{"key-clinic": {Endpoint: at("203.0.113.7:51820")}}, set: map[string]netip.AddrPort{}}
	agent := &Agent{Client: c, Node: "office", WG: wg}

	require.NoError(t, agent.Tick(ctx, start))
	require.Empty(t, wg.set)
	require.NoError(t, agent.Tick(ctx, start.Add(tryFor)))
	require.Equal(t, at("203.0.113.7:40001"), wg.set["key-clinic"], "the endpoint that the cloud server uses")

	var cm corev1.ConfigMap
	read := func() map[string]Report {
		require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: ReportName}, &cm))
		return ParseReports(cm.Data)
	}
	reports := read()
	require.Len(t, reports, 2, "another server's report stays")
	require.False(t, reports["office"].Peers[0].Connected)

	now := start.Add(time.Minute)
	wg.links["key-clinic"] = Link{Endpoint: at("203.0.113.7:40001"), LastHandshake: now}
	require.NoError(t, agent.Tick(ctx, now))
	require.True(t, read()["office"].Peers[0].Connected)
	version := cm.ResourceVersion
	wg.links["key-clinic"] = Link{Endpoint: at("203.0.113.7:40001"), LastHandshake: now, Received: 99}
	require.NoError(t, agent.Tick(ctx, now.Add(lookEvery)))
	read()
	require.Equal(t, version, cm.ResourceVersion, "no change is not written")
}

func TestServerOfReadsOnlyWireGuardNodes(t *testing.T) {
	n := node("a", "10.0.0.1", "203.0.113.7")
	server, ok := ServerOf(n)
	require.True(t, ok)
	require.Equal(t, Server{Name: "a", Key: "key-a", Private: netip.MustParseAddr("10.0.0.1"), Public: netip.MustParseAddr("203.0.113.7"), Port: 51820}, server)
	n.Annotations[annotationBackendType] = "vxlan"
	_, ok = ServerOf(n)
	require.False(t, ok)
	n.Annotations[annotationBackendType], n.Annotations[annotationBackendData] = "wireguard", "null"
	_, ok = ServerOf(n)
	require.False(t, ok)
}
