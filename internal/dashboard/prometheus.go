package dashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// MetricsClient queries Prometheus for cluster overview cards.
type MetricsClient interface {
	QueryInstant(ctx context.Context, query string) (string, error)
}

// PrometheusClient queries a Prometheus HTTP API.
type PrometheusClient struct {
	BaseURL    string
	HTTPClient *http.Client
	// Header is sent with every query: the tenant and the credentials of a store outside the cluster.
	Header http.Header
	// External says the client reads a store outside the cluster, which is what a page says when it does not answer.
	External bool
	// Params are sent with every query, such as VictoriaMetrics' extra_label, which keeps a query to one tenant.
	Params url.Values
}

func (p *PrometheusClient) endpoint(base, path string) (*url.URL, error) {
	u, err := url.Parse(base + path)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	for name, values := range p.Params {
		q[name] = append(q[name], values...)
	}
	u.RawQuery = q.Encode()
	return u, nil
}

func defaultPrometheusURL() string {
	if v := os.Getenv("GEASS_PROMETHEUS_URL"); v != "" {
		return v
	}
	return "http://" + platform.MonitoringPrometheusService + "." + platform.MonitoringTargetNS + ".svc:9090"
}

func (p *PrometheusClient) QueryInstant(ctx context.Context, query string) (string, error) {
	httpClient := p.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 5 * time.Second}
	}
	base := p.BaseURL
	if base == "" {
		base = defaultPrometheusURL()
	}
	u, err := p.endpoint(base, "/api/v1/query")
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("query", query)
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	addHeader(req, p.Header)
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if resp.StatusCode >= 400 {
		return "", &storeError{status: resp.StatusCode, text: "prometheus query failed: " + string(body)}
	}

	var parsed struct {
		Status string `json:"status"`
		Data   struct {
			Result []struct {
				Value []any `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", err
	}
	if len(parsed.Data.Result) == 0 || len(parsed.Data.Result[0].Value) < 2 {
		return "N/A", nil
	}
	switch v := parsed.Data.Result[0].Value[1].(type) {
	case string:
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return fmt.Sprintf("%.2f", f), nil
		}
		return v, nil
	default:
		return fmt.Sprintf("%v", v), nil
	}
}

type metricCard struct {
	Title string
	Query string
}

var overviewMetrics = []metricCard{
	{Title: "Running pods", Query: `count(kube_pod_status_phase{phase="Running"})`},
	{Title: "Nodes", Query: `count(kube_node_info)`},
	{Title: "CPU cores used (5m rate)", Query: `sum(rate(container_cpu_usage_seconds_total{container!=""}[5m]))`},
}

// kubeletOverviewMetrics are overviewMetrics from the kubelets' own metrics, for a cluster with no kube-state-metrics.
var kubeletOverviewMetrics = []metricCard{
	{Title: "Running pods", Query: `sum(kubelet_running_pods)`},
	{Title: "Nodes", Query: `count(machine_cpu_cores)`},
	overviewMetrics[2],
}

// MetricsTenantLabel holds the customer on every series in the management server's metrics store.
const MetricsTenantLabel = "geass_tenant"

func (s *Server) overviewMetrics() []metricCard {
	if s.MetricsStore != "" {
		return kubeletOverviewMetrics
	}
	return overviewMetrics
}

// metricsClient is the client the dashboard reads metrics with: the one a test set, the metrics store outside the cluster
// that the platform configuration names, the platform's own Prometheus URL, or the cluster's Prometheus. Without
// readPlatformConfig (a viewer's overview numbers) the platform configuration is not read at all, and that is the
// cluster's Prometheus.
func (s *Server) metricsClient(ctx context.Context, readPlatformConfig bool) MetricsClient {
	if s.Metrics != nil {
		return s.Metrics
	}
	if s.MetricsStore != "" {
		return &PrometheusClient{BaseURL: s.MetricsStore, External: true, HTTPClient: s.MetricsHTTP,
			Params: url.Values{"extra_label": {MetricsTenantLabel + "=" + s.MetricsTenant}}}
	}
	prometheusURL := ""
	if readPlatformConfig && s.Client != nil {
		config := &geassv1alpha1.GeassPlatformConfig{}
		if err := s.Client.Get(asSystem(ctx), client.ObjectKey{Name: platform.HAReadinessName, Namespace: platform.SystemNamespace}, config); err == nil {
			if external := s.externalMetricsClient(ctx, config); external != nil {
				return external
			}
			prometheusURL = config.Spec.PrometheusURL
		}
	}
	return &PrometheusClient{BaseURL: prometheusURL}
}
