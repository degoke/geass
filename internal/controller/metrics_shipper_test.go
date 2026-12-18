package controller

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

const cadvisorSample = `# TYPE container_memory_working_set_bytes gauge
container_memory_working_set_bytes{container="web",namespace="shop",pod="web-1"} 1.5e+07
container_memory_working_set_bytes{container="",id="/",namespace=""} 9e+08
# TYPE machine_cpu_cores gauge
machine_cpu_cores 2
# TYPE container_fs_reads_total counter
container_fs_reads_total{container="web",namespace="shop",pod="web-1"} 7
`

func TestTheShipperSendsTheDashboardsSeriesWithTheTenantLabel(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	reader := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "srv-1"}},
		&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "traefik-abc", Namespace: "kube-system",
			Labels: map[string]string{"app.kubernetes.io/name": "traefik"}}, Status: corev1.PodStatus{Phase: corev1.PodRunning}},
	).Build()

	var paths []string
	proxy := func(_ context.Context, path string) ([]byte, error) {
		paths = append(paths, path)
		switch {
		case strings.HasSuffix(path, "/metrics/cadvisor"):
			return []byte(cadvisorSample), nil
		case strings.Contains(path, "traefik-abc:9100"):
			return []byte("traefik_service_requests_total{service=\"shop-web@kubernetes\"} 4\ntraefik_open_connections 1\n"), nil
		}
		return []byte(""), nil
	}
	own := prometheus.NewRegistry()
	own.MustRegister(prometheus.NewCounter(prometheus.CounterOpts{Name: "geass_status_writes_total"}))
	own.MustRegister(prometheus.NewCounter(prometheus.CounterOpts{Name: "unrelated_total"}))

	var query, body string
	store := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/api/v1/import/prometheus", r.URL.Path)
		query = r.URL.Query().Get("extra_label")
		raw, _ := io.ReadAll(r.Body)
		body = string(raw)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer store.Close()

	shipper := &MetricsShipper{Client: reader, Proxy: proxy, Gatherer: own, Store: store.URL, Tenant: "geass-cp/acme"}
	require.NoError(t, shipper.Ship(context.Background()))

	require.Contains(t, paths, "/api/v1/nodes/srv-1/proxy/metrics/cadvisor")
	require.Contains(t, paths, "/api/v1/namespaces/kube-system/pods/traefik-abc:9100/proxy/metrics")
	require.Equal(t, "geass_tenant=geass-cp/acme", query)
	require.Contains(t, body, `container_memory_working_set_bytes{container="web",namespace="shop",pod="web-1",node="srv-1"} 1.5e+07`)
	require.Contains(t, body, `machine_cpu_cores{node="srv-1"} 2`)
	require.Contains(t, body, `traefik_service_requests_total{service="shop-web@kubernetes"} 4`)
	require.Contains(t, body, `geass_status_writes_total{job="geass-operator",instance="geass-cp/acme"} 0`)
	require.NotContains(t, body, `id="/"`, "the machine's own cgroups are left out")
	require.NotContains(t, body, "container_fs_reads_total")
	require.NotContains(t, body, "traefik_open_connections")
	require.NotContains(t, body, "unrelated_total")
}

func TestTenantMetricsAreDeletedByTheirLabel(t *testing.T) {
	var match string
	store := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/api/v1/admin/tsdb/delete_series", r.URL.Path)
		match = r.URL.Query().Get("match[]")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer store.Close()
	require.NoError(t, DeleteTenantMetrics(context.Background(), nil, store.URL, "geass-cp/acme"))
	require.Equal(t, `{geass_tenant="geass-cp/acme"}`, match)
}
