package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAHostedDashboardReadsOnlyItsTenantsMetrics(t *testing.T) {
	var label string
	store := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		label = r.URL.Query().Get("extra_label")
		_, _ = w.Write([]byte(`{"status":"success","data":{"result":[{"value":[0,"3"]}]}}`))
	}))
	defer store.Close()
	s := &Server{MetricsStore: store.URL, MetricsTenant: "geass-cp/acme"}

	got, err := s.metricsClient(context.Background(), true).QueryInstant(context.Background(), "sum(kubelet_running_pods)")
	require.NoError(t, err)
	require.Equal(t, "3.00", got)
	require.Equal(t, "geass_tenant=geass-cp/acme", label)
	require.Equal(t, kubeletOverviewMetrics, s.overviewMetrics())
	for _, q := range (metricScope{all: true, kubeletOnly: true}).queries() {
		require.NotContains(t, q.query, "node_cpu_seconds_total", "no node exporter on a hosted cluster")
	}
}
