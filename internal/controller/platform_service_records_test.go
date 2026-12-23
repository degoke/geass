package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

// dnsZone is Cloudflare with the DNS records of one zone, which it keeps.
type dnsZone struct {
	inner   http.RoundTripper
	taken   string
	written []string
	tunnels []string
}

func (z *dnsZone) RoundTrip(req *http.Request) (*http.Response, error) {
	respond := func(body string) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	}
	if strings.HasSuffix(req.URL.Path, "/cfd_tunnel") && req.Method == http.MethodGet {
		z.tunnels = append(z.tunnels, req.URL.Query().Get("name"))
	}
	if !strings.Contains(req.URL.Path, "/dns_records") {
		return z.inner.RoundTrip(req)
	}
	if req.Method == http.MethodGet {
		if z.taken != "" && req.URL.Query().Get("name") == z.taken {
			return respond(`{"success":true,"result":[{"id":"r1","type":"A","content":"198.51.100.1"}]}`)
		}
		return respond(`{"success":true,"result":[]}`)
	}
	raw, _ := io.ReadAll(req.Body)
	var record struct {
		Type, Name, Content string
		Proxied             bool
	}
	_ = json.NewDecoder(bytes.NewReader(raw)).Decode(&record)
	line := req.Method + " " + record.Type + " " + record.Name + " " + record.Content
	if record.Proxied {
		line += " proxied"
	}
	z.written = append(z.written, line)
	return respond(`{"success":true,"result":{}}`)
}

func publishedApp(name, host string) *geassv1alpha1.GeassApp {
	return &geassv1alpha1.GeassApp{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: platform.SystemNamespace},
		Spec:       geassv1alpha1.GeassAppSpec{Project: "shop", Environment: "production", Ingress: geassv1alpha1.GeassAppIngressSpec{Host: host}},
	}
}

func workerWithAddress(address string) *corev1.Node {
	return &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "w1"},
		Status: corev1.NodeStatus{
			Addresses:  []corev1.NodeAddress{{Type: corev1.NodeExternalIP, Address: address}},
			Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
		},
	}
}

const consoleURL = "https://console.example.net"

// newHostedFixture is the operator of a customer of hosted Geass, whose dashboard is served from somewhere else.
func newHostedFixture(t *testing.T, exposure geassv1alpha1.DashboardExposure, extra ...client.Object) (*tunnelFixture, *dnsZone) {
	t.Helper()
	f := newTunnelFixture(t, append(extra, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: metav1.NamespaceSystem, UID: "cluster-1"}})...)
	f.r.DashboardElsewhere = true
	zone := &dnsZone{inner: f.calls.inner}
	f.calls.inner = zone
	config := f.config(t)
	config.Spec.DashboardURL = consoleURL
	config.Spec.DashboardExposure = exposure
	require.NoError(t, f.c.Update(context.Background(), config))
	return f, zone
}

func (f *tunnelFixture) config(t *testing.T) *geassv1alpha1.GeassPlatformConfig {
	t.Helper()
	config := &geassv1alpha1.GeassPlatformConfig{}
	require.NoError(t, f.c.Get(context.Background(), client.ObjectKey{Name: platform.HAReadinessName, Namespace: platform.SystemNamespace}, config))
	return config
}

func (f *tunnelFixture) cloudflareCondition(t *testing.T) *metav1.Condition {
	t.Helper()
	condition := meta.FindStatusCondition(f.config(t).Status.Conditions, platform.ConditionCloudflareReady)
	require.NotNil(t, condition)
	return condition
}

func TestHostedServicesGetDNSRecordsAndTheConsoleGetsNone(t *testing.T) {
	f, zone := newHostedFixture(t, geassv1alpha1.DashboardExposureIngress,
		publishedApp("web", "web.example.com"), publishedApp("api", "api.example.com"), workerWithAddress("203.0.113.10"))

	f.reconcile(t)

	require.Equal(t, []string{"POST A api.example.com 203.0.113.10", "POST A web.example.com 203.0.113.10"}, zone.written)
	require.Empty(t, zone.tunnels)
	require.Equal(t, metav1.ConditionTrue, f.cloudflareCondition(t).Status)
	require.Equal(t, consoleURL, f.config(t).Spec.DashboardURL)

	before := f.calls.total()
	f.reconcile(t)
	require.Equal(t, before, f.calls.total(), "what is in sync costs no requests")
}

func TestHostedServicesMoveWithTheServersAddress(t *testing.T) {
	node := workerWithAddress("203.0.113.10")
	f, zone := newHostedFixture(t, geassv1alpha1.DashboardExposureIngress, publishedApp("web", "web.example.com"), node)
	f.reconcile(t)

	require.NoError(t, f.c.Get(context.Background(), client.ObjectKeyFromObject(node), node))
	node.Status.Addresses[0].Address = "203.0.113.20"
	require.NoError(t, f.c.Status().Update(context.Background(), node))
	f.reconcile(t)

	require.Equal(t, "POST A web.example.com 203.0.113.20", zone.written[len(zone.written)-1])
}

func TestAHostedServiceDoesNotTakeOverARecordThatIsNotGeasss(t *testing.T) {
	f, zone := newHostedFixture(t, geassv1alpha1.DashboardExposureIngress,
		publishedApp("web", "web.example.com"), publishedApp("api", "api.example.com"), workerWithAddress("203.0.113.10"))
	zone.taken = "api.example.com"

	f.reconcile(t)

	require.Equal(t, []string{"POST A web.example.com 203.0.113.10"}, zone.written)
	condition := f.cloudflareCondition(t)
	require.Equal(t, metav1.ConditionTrue, condition.Status, "the other services work")
	require.Equal(t, platform.CloudflareReasonRecordExists, condition.Reason)
	require.Contains(t, condition.Message, "api.example.com")
}

func TestHostedDNSRecordsWaitForAnAddressAndADomain(t *testing.T) {
	f, zone := newHostedFixture(t, geassv1alpha1.DashboardExposureIngress, publishedApp("web", "web.example.com"), workerWithAddress("10.0.0.5"))
	f.reconcile(t)
	require.Equal(t, "AddressRequired", f.cloudflareCondition(t).Reason)

	config := f.config(t)
	config.Spec.RootDomain = ""
	require.NoError(t, f.c.Update(context.Background(), config))
	f.reconcile(t)
	require.Equal(t, "DomainRequired", f.cloudflareCondition(t).Reason)
	require.Empty(t, zone.written)
}

func TestAHostedTunnelIsTheClustersOwnAndLeavesTheConsoleOut(t *testing.T) {
	f, zone := newHostedFixture(t, geassv1alpha1.DashboardExposureCloudflareTunnel, publishedApp("web", "web.example.com"))

	f.reconcile(t)

	require.Equal(t, []string{"geass-cluster-1"}, zone.tunnels, "clusters that share an account do not share a tunnel")
	require.Equal(t, []string{"POST CNAME web.example.com tunnel-1.cfargotunnel.com proxied"}, zone.written)
	require.False(t, slices.ContainsFunc(zone.written, func(line string) bool { return strings.Contains(line, "console") }))
	require.Equal(t, consoleURL, f.config(t).Spec.DashboardURL)
}

func TestADefaultHostHasACertificateOnlyWhenVisitorsReachTheServer(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, geassv1alpha1.AddToScheme(scheme))
	for name, tt := range map[string]struct {
		elsewhere bool
		exposure  geassv1alpha1.DashboardExposure
		want      bool
	}{
		"hosted, DNS records": {true, geassv1alpha1.DashboardExposureIngress, true},
		"hosted, tunnel":      {true, geassv1alpha1.DashboardExposureCloudflareTunnel, false},
		"in the cluster":      {false, geassv1alpha1.DashboardExposureIngress, false},
	} {
		app := publishedApp("web", "")
		config := &geassv1alpha1.GeassPlatformConfig{
			ObjectMeta: metav1.ObjectMeta{Name: platform.HAReadinessName, Namespace: platform.SystemNamespace},
			Spec:       geassv1alpha1.GeassPlatformConfigSpec{RootDomain: "example.com", DashboardExposure: tt.exposure},
			Status: geassv1alpha1.GeassPlatformConfigStatus{Conditions: []metav1.Condition{
				{Type: platform.ConditionCloudflareReady, Status: metav1.ConditionTrue},
			}},
		}
		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(app, config).WithStatusSubresource(config).Build()
		r := &GeassAppReconciler{Client: c, Scheme: scheme, DashboardElsewhere: tt.elsewhere}
		require.NoError(t, r.ensureCloudflarePublicHost(context.Background(), app))
		saved := &geassv1alpha1.GeassApp{}
		require.NoError(t, c.Get(context.Background(), client.ObjectKeyFromObject(app), saved))
		require.True(t, strings.HasSuffix(saved.Spec.Ingress.Host, ".example.com"), name)
		require.Equal(t, tt.want, saved.Spec.Ingress.TLSEnabled, name)
	}
}
