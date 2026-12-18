package controller

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/common/expfmt"
	"github.com/prometheus/common/model"
	"google.golang.org/protobuf/proto"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

// MetricsShipper sends a hosted customer's metrics to the management server's VictoriaMetrics, each series with the
// customer's tenant label. It reads each node's kubelet and the ingress controller through the API server's proxy, so
// the customer's servers run nothing for it and open no port.
type MetricsShipper struct {
	Client client.Reader
	// Proxy GETs a path of the customer's API server.
	Proxy    func(ctx context.Context, path string) ([]byte, error)
	Gatherer prometheus.Gatherer
	Store    string
	Tenant   string
	HTTP     *http.Client
	Every    time.Duration
}

const (
	metricsTenantLabel  = "geass_tenant"
	metricsShipEvery    = 30 * time.Second
	traefikMetricsPort  = "9100"
	operatorMetricsJob  = "geass-operator"
	metricsShipperField = "node"
)

// kubeletMetrics are the series the dashboard reads, by the kubelet endpoint that has them.
var kubeletMetrics = map[string][]string{
	"metrics/cadvisor": {"container_cpu_usage_seconds_total", "container_memory_working_set_bytes",
		"container_network_transmit_bytes_total", "container_network_receive_bytes_total",
		"machine_cpu_cores", "machine_memory_bytes"},
	"metrics/resource": {"node_cpu_usage_seconds_total", "node_memory_working_set_bytes"},
	"metrics":          {"kubelet_volume_stats_used_bytes", "kubelet_running_pods"},
}

var operatorMetricPrefixes = []string{"geass_", "controller_runtime_", "rest_client_requests_total", "workqueue_depth",
	"process_resident_memory_bytes"}

func (m *MetricsShipper) NeedLeaderElection() bool { return true }

func (m *MetricsShipper) Start(ctx context.Context) error {
	every := m.Every
	if every == 0 {
		every = metricsShipEvery
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		if err := m.Ship(ctx); err != nil {
			logf.FromContext(ctx).Error(err, "Could not send metrics to the management server")
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// Ship collects one round of metrics and sends it. A node or an ingress controller that does not answer is left out.
func (m *MetricsShipper) Ship(ctx context.Context) error {
	log := logf.FromContext(ctx)
	var families []*dto.MetricFamily

	nodes := &corev1.NodeList{}
	if err := m.Client.List(ctx, nodes); err != nil {
		return fmt.Errorf("list nodes: %w", err)
	}
	for _, node := range nodes.Items {
		for endpoint, names := range kubeletMetrics {
			got, err := m.scrape(ctx, "/api/v1/nodes/"+node.Name+"/proxy/"+endpoint, names)
			if err != nil {
				log.V(1).Info("Could not read kubelet metrics", "node", node.Name, "endpoint", endpoint, "error", err.Error())
				continue
			}
			families = append(families, withLabel(got, metricsShipperField, node.Name)...)
		}
	}

	pods := &corev1.PodList{}
	if err := m.Client.List(ctx, pods, client.InNamespace("kube-system"),
		client.MatchingLabels{"app.kubernetes.io/name": "traefik"}); err == nil {
		for _, pod := range pods.Items {
			if pod.Status.Phase != corev1.PodRunning {
				continue
			}
			got, err := m.scrape(ctx, "/api/v1/namespaces/kube-system/pods/"+pod.Name+":"+traefikMetricsPort+"/proxy/metrics",
				[]string{"traefik_service_requests_total"})
			if err != nil {
				log.V(1).Info("Could not read Traefik metrics", "pod", pod.Name, "error", err.Error())
				continue
			}
			families = append(families, got...)
		}
	}

	if m.Gatherer != nil {
		own, err := m.Gatherer.Gather()
		if err == nil {
			own = keepFamilies(own, func(name string) bool {
				for _, prefix := range operatorMetricPrefixes {
					if strings.HasPrefix(name, prefix) {
						return true
					}
				}
				return false
			})
			families = append(families, withLabel(withLabel(own, "job", operatorMetricsJob), "instance", m.Tenant)...)
		}
	}
	if len(families) == 0 {
		return nil
	}
	return m.send(ctx, families)
}

func (m *MetricsShipper) scrape(ctx context.Context, path string, names []string) ([]*dto.MetricFamily, error) {
	raw, err := m.Proxy(ctx, path)
	if err != nil {
		return nil, err
	}
	parser := expfmt.NewTextParser(model.UTF8Validation)
	parsed, err := parser.TextToMetricFamilies(bytes.NewReader(raw))
	if err != nil && len(parsed) == 0 {
		return nil, err
	}
	wanted := map[string]bool{}
	for _, name := range names {
		wanted[name] = true
	}
	var out []*dto.MetricFamily
	for name, family := range parsed {
		if !wanted[name] {
			continue
		}
		if strings.HasPrefix(name, "container_") {
			// Series with no namespace are the machine's own cgroups: no dashboard chart reads them.
			family.Metric = withNamespace(family.Metric)
		}
		out = append(out, family)
	}
	return out, nil
}

func withNamespace(metrics []*dto.Metric) []*dto.Metric {
	kept := metrics[:0]
	for _, metric := range metrics {
		for _, label := range metric.GetLabel() {
			if label.GetName() == "namespace" && label.GetValue() != "" {
				kept = append(kept, metric)
				break
			}
		}
	}
	return kept
}

func keepFamilies(families []*dto.MetricFamily, keep func(string) bool) []*dto.MetricFamily {
	var out []*dto.MetricFamily
	for _, family := range families {
		if keep(family.GetName()) {
			out = append(out, family)
		}
	}
	return out
}

// withLabel sets a label on every series, replacing one of the same name.
func withLabel(families []*dto.MetricFamily, name, value string) []*dto.MetricFamily {
	for _, family := range families {
		for _, metric := range family.Metric {
			labels := metric.Label[:0]
			for _, label := range metric.Label {
				if label.GetName() != name {
					labels = append(labels, label)
				}
			}
			metric.Label = append(labels, &dto.LabelPair{Name: proto.String(name), Value: proto.String(value)})
		}
	}
	return families
}

func (m *MetricsShipper) send(ctx context.Context, families []*dto.MetricFamily) error {
	var body bytes.Buffer
	for _, family := range families {
		if len(family.Metric) == 0 {
			continue
		}
		if _, err := expfmt.MetricFamilyToText(&body, family); err != nil {
			return fmt.Errorf("encode %s: %w", family.GetName(), err)
		}
	}
	target := m.Store + "/api/v1/import/prometheus?" +
		url.Values{"extra_label": {metricsTenantLabel + "=" + m.Tenant}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, &body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "text/plain")
	httpClient := m.HTTP
	if httpClient == nil {
		httpClient = DirectHTTPClient(20 * time.Second)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("the metrics store answered %s", resp.Status)
	}
	return nil
}

// DeleteTenantMetrics removes every series of a customer from the metrics store.
func DeleteTenantMetrics(ctx context.Context, httpClient *http.Client, store, tenant string) error {
	target := store + "/api/v1/admin/tsdb/delete_series?" +
		url.Values{"match[]": {"{" + metricsTenantLabel + "=" + fmt.Sprintf("%q", tenant) + "}"}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, nil)
	if err != nil {
		return err
	}
	if httpClient == nil {
		httpClient = DirectHTTPClient(30 * time.Second)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("the metrics store answered %s", resp.Status)
	}
	return nil
}

// DirectHTTPClient dials the management cluster itself. A customer's operator sends the default transport's Service
// names through the customer's API server.
func DirectHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: &http.Transport{
		DialContext:         (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		MaxIdleConnsPerHost: 2,
		IdleConnTimeout:     90 * time.Second,
	}}
}
