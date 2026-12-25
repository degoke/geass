package servernet

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"time"

	"golang.zx2c4.com/wireguard/wgctrl"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

const (
	// AgentCommand is the argument that runs the agent.
	AgentCommand = "network"
	// Namespace and ReportName are the ConfigMap with one report for each server, under the server's name.
	Namespace  = "geass-system"
	ReportName = "geass-server-network"

	device      = "flannel-wg"
	defaultPort = 51820
	keepalive   = 25 * time.Second
	// mostMTU keeps a packet whole on the way to another site. Flannel takes the MTU of the server's own network, which is
	// 9001 at AWS, and the internet cuts such a packet in seven. With WireGuard's 60 bytes, 1380 fits Google Cloud's 1460.
	mostMTU = 1380

	lookEvery = 5 * time.Second
	// listEvery is how often the servers are read from the API, and listSoon while a peer is not connected.
	listEvery = time.Minute
	listSoon  = 15 * time.Second
	// ReportEvery is how often a report with no change is written again. An older report is from a stopped agent.
	ReportEvery = 10 * time.Minute

	annotationBackendType = "flannel.alpha.coreos.com/backend-type"
	annotationBackendData = "flannel.alpha.coreos.com/backend-data"
)

// Report is what one server says about its peers.
type Report struct {
	At    time.Time   `json:"at"`
	Peers []PeerState `json:"peers"`
}

// WireGuard reads and changes the tunnels of this server.
type WireGuard interface {
	Links() (map[string]Link, error)
	SetEndpoint(key string, endpoint netip.AddrPort) error
	LimitMTU(most int) error
}

// Agent keeps one server connected to the others.
type Agent struct {
	Client client.Client
	Node   string
	WG     WireGuard

	picker   Picker
	self     Server
	peers    []Server
	learned  map[string][]netip.AddrPort
	listedAt time.Time
	settled  bool
	reported Report
}

// Run works until ctx ends.
func (a *Agent) Run(ctx context.Context) error {
	log := logf.FromContext(ctx)
	for {
		if err := a.Tick(ctx, time.Now()); err != nil {
			log.Info("Could not check the network between the servers", "reason", err.Error())
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(lookEvery):
		}
	}
}

// Tick looks at the peers once.
func (a *Agent) Tick(ctx context.Context, now time.Time) error {
	every := listEvery
	if !a.settled {
		every = listSoon
	}
	if a.listedAt.IsZero() || now.Sub(a.listedAt) >= every {
		// The tunnels stay as they are while the API cannot be reached, and are still looked after.
		if err := a.list(ctx); err != nil {
			if a.listedAt.IsZero() {
				return err
			}
			logf.FromContext(ctx).Info("Could not read the servers", "reason", err.Error())
		}
		a.listedAt = now
	}
	// Each time, because K3s sets its own when it starts.
	if err := a.WG.LimitMTU(mostMTU); err != nil {
		logf.FromContext(ctx).Info("Could not limit the size of packets between the servers", "reason", err.Error())
	}
	links, err := a.WG.Links()
	if err != nil {
		return fmt.Errorf("read the tunnels: %w", err)
	}
	set, states := a.picker.Step(now, a.self, a.peers, links, a.learned)
	for key, endpoint := range set {
		if err := a.WG.SetEndpoint(key, endpoint); err != nil {
			logf.FromContext(ctx).Info("Could not change the address of a server", "endpoint", endpoint.String(), "reason", err.Error())
		}
	}
	a.settled = !slices.ContainsFunc(states, func(s PeerState) bool { return !s.Connected })
	return a.report(ctx, now, states)
}

func (a *Agent) list(ctx context.Context) error {
	var nodes corev1.NodeList
	if err := a.Client.List(ctx, &nodes); err != nil {
		return err
	}
	var reports corev1.ConfigMap
	if err := a.Client.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: ReportName}, &reports); client.IgnoreNotFound(err) != nil {
		return err
	}
	self, peers := Server{Name: a.Node}, []Server(nil)
	for i := range nodes.Items {
		server, ok := ServerOf(&nodes.Items[i])
		switch {
		case nodes.Items[i].Name == a.Node:
			self = server
		case ok:
			peers = append(peers, server)
		}
	}
	a.self, a.peers, a.learned = self, peers, learnedFrom(reports.Data, a.Node)
	return nil
}

func (a *Agent) report(ctx context.Context, now time.Time, states []PeerState) error {
	if now.Sub(a.reported.At) < ReportEvery && slices.Equal(a.reported.Peers, states) {
		return nil
	}
	report := Report{At: now.UTC().Truncate(time.Second), Peers: states}
	raw, err := json.Marshal(report)
	if err != nil {
		return err
	}
	patch, err := json.Marshal(map[string]any{"data": map[string]string{a.Node: string(raw)}})
	if err != nil {
		return err
	}
	cm := &corev1.ConfigMap{}
	cm.Namespace, cm.Name = Namespace, ReportName
	if err := a.Client.Patch(ctx, cm, client.RawPatch("application/merge-patch+json", patch)); err != nil {
		return fmt.Errorf("write the report: %w", err)
	}
	a.reported = Report{At: now, Peers: states}
	return nil
}

// ServerOf reads a server from its Node. It is false for a node that does not use the WireGuard backend.
func ServerOf(node *corev1.Node) (Server, bool) {
	server := Server{Name: node.Name, Port: defaultPort}
	for _, address := range node.Status.Addresses {
		ip, err := netip.ParseAddr(address.Address)
		if err != nil || !ip.Unmap().Is4() {
			continue
		}
		switch {
		case address.Type == corev1.NodeInternalIP && !server.Private.IsValid():
			server.Private = ip.Unmap()
		case address.Type == corev1.NodeExternalIP && !server.Public.IsValid():
			server.Public = ip.Unmap()
		}
	}
	if node.Annotations[annotationBackendType] != "wireguard" {
		return server, false
	}
	var data struct {
		PublicKey string
		Port      uint16
	}
	if json.Unmarshal([]byte(node.Annotations[annotationBackendData]), &data) != nil || data.PublicKey == "" {
		return server, false
	}
	server.Key = data.PublicKey
	if data.Port != 0 {
		server.Port = data.Port
	}
	return server, true
}

// ParseReports reads the reports, by server. One that cannot be read is left out.
func ParseReports(data map[string]string) map[string]Report {
	out := map[string]Report{}
	for name, raw := range data {
		var report Report
		if json.Unmarshal([]byte(raw), &report) == nil {
			out[name] = report
		}
	}
	return out
}

func learnedFrom(data map[string]string, self string) map[string][]netip.AddrPort {
	out := map[string][]netip.AddrPort{}
	for name, report := range ParseReports(data) {
		if name == self {
			continue
		}
		for _, peer := range report.Peers {
			endpoint, err := netip.ParseAddrPort(peer.Endpoint)
			if err == nil && peer.Connected && peer.Name != self && !slices.Contains(out[peer.Name], endpoint) {
				out[peer.Name] = append(out[peer.Name], endpoint)
			}
		}
	}
	for _, endpoints := range out {
		slices.SortFunc(endpoints, netip.AddrPort.Compare)
	}
	return out
}

// Kernel is the WireGuard interface that K3s makes.
type Kernel struct{ client *wgctrl.Client }

// NewKernel opens the kernel's WireGuard interface.
func NewKernel() (*Kernel, error) {
	c, err := wgctrl.New()
	if err != nil {
		return nil, err
	}
	return &Kernel{client: c}, nil
}

// Links reads the peers of the interface.
func (k *Kernel) Links() (map[string]Link, error) {
	dev, err := k.client.Device(device)
	if err != nil {
		return nil, err
	}
	out := make(map[string]Link, len(dev.Peers))
	for _, peer := range dev.Peers {
		link := Link{LastHandshake: peer.LastHandshakeTime, Received: peer.ReceiveBytes}
		if peer.Endpoint != nil {
			endpoint := peer.Endpoint.AddrPort()
			link.Endpoint = netip.AddrPortFrom(endpoint.Addr().Unmap(), endpoint.Port())
		}
		out[peer.PublicKey.String()] = link
	}
	return out, nil
}

// SetEndpoint changes where a peer is reached. The keepalive goes off and on, because WireGuard sends one at once when
// it is turned on, and the peer gets a handshake without waiting for traffic.
func (k *Kernel) SetEndpoint(key string, endpoint netip.AddrPort) error {
	peer, err := wgtypes.ParseKey(key)
	if err != nil {
		return err
	}
	off, on := time.Duration(0), keepalive
	for _, change := range []wgtypes.PeerConfig{
		{PublicKey: peer, UpdateOnly: true, PersistentKeepaliveInterval: &off},
		{PublicKey: peer, UpdateOnly: true, Endpoint: net.UDPAddrFromAddrPort(endpoint), PersistentKeepaliveInterval: &on},
	} {
		if err := k.client.ConfigureDevice(device, wgtypes.Config{Peers: []wgtypes.PeerConfig{change}}); err != nil {
			return err
		}
	}
	return nil
}
