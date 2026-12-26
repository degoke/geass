package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"text/template"
	"time"

	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	"github.com/prometheus/common/model"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/alerts"
	"github.com/degoke/geass/pkg/platform"
)

const (
	// hostedAlertsTimeout bounds one look and the messages that come of it. What is not sent by then is due again.
	hostedAlertsTimeout = 2 * time.Minute
	// crashLinger is how long a pod that crashes may run in between, as in the rule's max_over_time.
	crashLinger = 5 * time.Minute

	alertPodCrashing       = "GeassPodCrashLooping"
	alertSystemPodCrashing = "GeassSystemPodCrashLooping"
	alertVolumeFilling     = "GeassVolumeFillingUp"
	alertVolumeFull        = "GeassVolumeAlmostFull"
	alertSystemVolume      = "GeassSystemVolumeFillingUp"
	alertNodeDisk          = "GeassNodeDiskFilling"
	alertNodeMemory        = "GeassNodeMemoryLow"
	alertNodeReadOnly      = "GeassNodeDiskReadOnly"
	alertVolumeDegraded    = "GeassVolumeDegraded"
	alertVolumeLost        = "GeassVolumeUnavailable"
	alertSystemDegraded    = "GeassSystemVolumeDegraded"
	alertSystemLost        = "GeassSystemVolumeUnavailable"
)

// problemAlerts is the alert that each kind of problem is.
var problemAlerts = map[string]string{
	geassv1alpha1.AlertBuildFailed:   "GeassBuildFailed",
	geassv1alpha1.AlertDeployFailed:  "GeassDeployFailed",
	geassv1alpha1.AlertServiceDown:   "GeassServiceDown",
	geassv1alpha1.AlertBackupFailed:  "GeassBackupsFailing",
	geassv1alpha1.AlertBackupMissing: "GeassBackupStorageMissing",
	geassv1alpha1.AlertNodeUnhealthy: "GeassNodeNotReady",
	geassv1alpha1.AlertClusterIssue:  "GeassClusterProblem",
}

// HostedAlerts tells a hosted customer's channels what is wrong in the customer's cluster. It stands in for the Prometheus
// rules and the Alertmanager of a cluster that has its own: a customer's servers run neither unless the Metrics add-on is on.
//
// It runs in the customer's own operator, which has the credentials of that customer's cluster and of nothing else. The
// problems, the channels, their secrets, and what was already sent are all read from there, so there is no list of customers
// to filter, and no other customer's channel that a mistake could reach.
//
// The rules say what each alert is called, how long it waits, and what its message says: only their queries are replaced,
// by a look at the API server and at each kubelet.
type HostedAlerts struct {
	Client client.Client
	// Problems is what the problem exporter of the same process fills.
	Problems *ProblemCollector
	// Proxy GETs a path of the customer's API server.
	Proxy  func(ctx context.Context, path string) ([]byte, error)
	Sender *alerts.Sender
	// Prometheus is the address of the Metrics add-on's Prometheus. Empty uses the add-on's Service.
	Prometheus string
	Every      time.Duration
	// Now is the time, for tests.
	Now func() time.Time

	rules   map[string]hostedRule
	tracker *alerts.Tracker
	stored  string
}

// NeedLeaderElection makes only one operator send.
func (h *HostedAlerts) NeedLeaderElection() bool { return true }

// Start looks and sends until the context ends.
func (h *HostedAlerts) Start(ctx context.Context) error {
	ticker := time.NewTicker(orDefault(h.Every, problemInterval))
	defer ticker.Stop()
	for {
		if err := h.Look(ctx); err != nil && ctx.Err() == nil {
			logf.FromContext(ctx).Error(err, "Could not look for alerts")
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return nil
		}
	}
}

func (h *HostedAlerts) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

// Look finds what is wrong once, and sends the messages that are due.
func (h *HostedAlerts) Look(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, hostedAlertsTimeout)
	defer cancel()
	if h.rules == nil {
		rules, err := hostedRules()
		if err != nil {
			return err
		}
		h.rules = rules
	}
	if h.tracker == nil {
		tracker, err := alerts.LoadTracker(ctx, h.Client, platform.SystemNamespace, h.now())
		if err != nil {
			return fmt.Errorf("read what was sent: %w", err)
		}
		h.tracker = tracker
	}
	problems, namespaces, ok := h.Problems.latest()
	if !ok {
		// The first look at the cluster is not done yet, or the operator has stopped looking. Neither is news.
		return nil
	}

	seen, err := h.observe(ctx, problems, namespaces)
	if err != nil {
		return err
	}
	h.tracker.Observe(h.now(), seen.found, func(rule string) alerts.Timing { return h.rules[rule].timing }, seen.unknown)

	config, err := alerts.Load(ctx, h.Client, platform.SystemNamespace)
	if err != nil {
		return fmt.Errorf("read the alert settings: %w", err)
	}
	h.send(ctx, config, h.tracker.Due(h.now(), config))

	encoded, err := h.tracker.Encode()
	if err != nil || encoded == h.stored {
		return err
	}
	if err := alerts.SaveTracker(ctx, h.Client, platform.SystemNamespace, encoded); err != nil {
		return fmt.Errorf("store what was sent: %w", err)
	}
	h.stored = encoded
	return nil
}

// send delivers the messages, the channels side by side and each channel's one after another. A channel that fails is not
// tried again in the same look, so one that hangs costs one timeout and holds up no other.
func (h *HostedAlerts) send(ctx context.Context, config alerts.Config, due []alerts.Message) {
	byChannel := map[string][]alerts.Message{}
	for _, message := range due {
		byChannel[message.Channel.ID] = append(byChannel[message.Channel.ID], message)
	}
	var mu sync.Mutex
	var channels sync.WaitGroup
	for _, messages := range byChannel {
		channels.Go(func() {
			var failed error
			for _, message := range messages {
				if failed == nil {
					failed = h.Sender.Send(ctx, config, message)
					if failed != nil {
						logf.FromContext(ctx).Error(failed, "Could not send alert", "channel", message.Channel.ID)
					}
				}
				mu.Lock()
				h.tracker.Done(message, h.now(), failed)
				mu.Unlock()
			}
		})
	}
	channels.Wait()
}

// hostedRule is what a Prometheus rule says besides its query.
type hostedRule struct {
	expr        string
	timing      alerts.Timing
	labels      map[string]string
	annotations map[string]*template.Template
}

func hostedRules() (map[string]hostedRule, error) {
	out := map[string]hostedRule{}
	for _, group := range alertRules().Spec.Groups {
		for _, rule := range group.Rules {
			made, err := hostedRuleOf(rule)
			if err != nil {
				return nil, fmt.Errorf("alert rule %s: %w", rule.Alert, err)
			}
			out[rule.Alert] = made
		}
	}
	return out, nil
}

func hostedRuleOf(rule monitoringv1.Rule) (hostedRule, error) {
	made := hostedRule{expr: rule.Expr.String(), labels: rule.Labels, annotations: map[string]*template.Template{}}
	if rule.For != nil {
		wait, err := model.ParseDuration(string(*rule.For))
		if err != nil {
			return made, err
		}
		made.timing.For = time.Duration(wait)
	}
	if rule.KeepFiringFor != nil {
		keep, err := model.ParseDuration(string(*rule.KeepFiringFor))
		if err != nil {
			return made, err
		}
		made.timing.Keep = time.Duration(keep)
	}
	if rule.Alert == alertPodCrashing || rule.Alert == alertSystemPodCrashing {
		made.timing.Linger = crashLinger
	}
	for name, text := range rule.Annotations {
		// Prometheus gives a rule's templates the labels under this name.
		parsed, err := template.New(name).Parse(`{{ $labels := . }}` + text)
		if err != nil {
			return made, err
		}
		made.annotations[name] = parsed
	}
	return made, nil
}

// alert is an alert as the rule would make it from a series with these labels.
func (h *HostedAlerts) alert(name string, labels map[string]string, node string) alerts.Alert {
	rule := h.rules[name]
	made := alerts.Alert{Rule: name, Labels: map[string]string{}, Annotations: map[string]string{}, Node: node}
	for _, from := range []map[string]string{labels, rule.labels} {
		for label, value := range from {
			if value != "" {
				made.Labels[label] = alerts.SafeLabel(value)
			}
		}
	}
	for annotation, text := range rule.annotations {
		var out strings.Builder
		if err := text.Execute(&out, made.Labels); err == nil {
			made.Annotations[annotation] = out.String()
		}
	}
	return made
}

// observation is one look: what is wrong, and what could not be looked at.
type observation struct {
	found []alerts.Alert
	// silent are the servers whose kubelet did not answer. noVolumes says that Longhorn did not, and noExporter that the
	// Metrics add-on's Prometheus did not.
	silent                map[string]bool
	noVolumes, noExporter bool
}

// unknown says whether nobody could tell if an alert is over.
func (o observation) unknown(alert alerts.Alert) bool {
	switch alert.Rule {
	case alertNodeReadOnly:
		return o.noExporter
	case alertVolumeDegraded, alertVolumeLost, alertSystemDegraded, alertSystemLost:
		return o.noVolumes
	}
	return o.silent[alert.Node]
}

func (h *HostedAlerts) observe(ctx context.Context, problems []problem, namespaces []namespaceInfo) (observation, error) {
	seen := observation{silent: map[string]bool{}}
	for _, p := range problems {
		seen.found = append(seen.found, h.alert(problemAlerts[p.Kind], map[string]string{
			alerts.LabelKind: p.Kind, alerts.LabelSeverity: string(p.Severity), alerts.LabelProject: p.Project,
			alerts.LabelProjectName: p.ProjectName, alerts.LabelEnvironment: p.Environment, alerts.LabelResource: p.Resource,
			alerts.LabelResourceKind: p.ResourceKind, alerts.LabelPath: p.Path, alerts.LabelDetail: p.Detail,
		}, ""))
	}
	owners := make(map[string]namespaceInfo, len(namespaces))
	for _, namespace := range namespaces {
		owners[namespace.Namespace] = namespace
	}
	// in adds an alert about something in a namespace: ours when a project owns it, system when none does. What a pull
	// request made fails as a matter of course, and is neither.
	in := func(namespace, resource, node, ours, system string) {
		owner, owned := owners[namespace]
		switch {
		case owned && !owner.PullRequest && ours != "":
			seen.found = append(seen.found, h.alert(ours, map[string]string{
				"namespace": namespace, alerts.LabelProject: owner.Project, alerts.LabelProjectName: owner.ProjectName,
				alerts.LabelEnvironment: owner.Environment, alerts.LabelResource: resource, alerts.LabelPath: "/projects/" + owner.Project,
			}, node))
		case !owned && system != "":
			seen.found = append(seen.found, h.alert(system, map[string]string{"namespace": namespace, alerts.LabelResource: resource}, node))
		}
	}

	pods := &corev1.PodList{}
	if err := h.Client.List(ctx, pods, client.UnsafeDisableDeepCopy); err != nil {
		return seen, fmt.Errorf("list pods: %w", err)
	}
	for i := range pods.Items {
		if crashLooping(&pods.Items[i]) {
			in(pods.Items[i].Namespace, pods.Items[i].Name, "", alertPodCrashing, alertSystemPodCrashing)
		}
	}

	if err := h.observeDisks(ctx, &seen, in); err != nil {
		return seen, err
	}

	clusters := &geassv1alpha1.GeassClusterList{}
	if err := h.Client.List(ctx, clusters, client.InNamespace(platform.SystemNamespace)); err != nil {
		return seen, fmt.Errorf("list clusters: %w", err)
	}
	for i := range clusters.Items {
		addons := clusters.Items[i].Spec.Addons
		if geassv1alpha1.LonghornEnabled(addons) {
			seen.noVolumes = !h.observeReplicas(ctx, in)
		}
		if geassv1alpha1.AddonEnabled(addons.Monitoring.Enabled) {
			seen.noExporter = !h.observeNodeExporter(ctx, &seen)
		}
	}
	return seen, nil
}

func crashLooping(pod *corev1.Pod) bool {
	for _, container := range pod.Status.ContainerStatuses {
		if container.State.Waiting != nil && container.State.Waiting.Reason == "CrashLoopBackOff" {
			return true
		}
	}
	return false
}

// kubeletSummary is the part of the kubelet's /stats/summary that says how full disks and memory are.
type kubeletSummary struct {
	Node struct {
		Memory *struct {
			Available *uint64 `json:"availableBytes"`
		} `json:"memory"`
		Fs      *kubeletFs `json:"fs"`
		Runtime *struct {
			ImageFs *kubeletFs `json:"imageFs"`
		} `json:"runtime"`
	} `json:"node"`
	Pods []struct {
		Volumes []struct {
			kubeletFs
			PVCRef *struct {
				Name      string `json:"name"`
				Namespace string `json:"namespace"`
			} `json:"pvcRef"`
		} `json:"volume"`
	} `json:"pods"`
}

type kubeletFs struct {
	Available *uint64 `json:"availableBytes"`
	Capacity  *uint64 `json:"capacityBytes"`
}

// free is the part of a filesystem that is free, or false when the kubelet does not say.
func (f *kubeletFs) free() (float64, bool) {
	if f == nil || f.Available == nil || f.Capacity == nil || *f.Capacity == 0 {
		return 0, false
	}
	return float64(*f.Available) / float64(*f.Capacity), true
}

// observeDisks asks each server's kubelet how full its memory, its disk and its volumes are.
func (h *HostedAlerts) observeDisks(ctx context.Context, seen *observation, in func(namespace, resource, node, ours, system string)) error {
	nodes := &corev1.NodeList{}
	if err := h.Client.List(ctx, nodes); err != nil {
		return fmt.Errorf("list nodes: %w", err)
	}
	type answer struct {
		summary kubeletSummary
		err     error
	}
	answers := make([]answer, len(nodes.Items))
	// A server that is down answers after a timeout, so the servers are asked side by side.
	slots := make(chan struct{}, 8)
	var asked sync.WaitGroup
	for i := range nodes.Items {
		asked.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			raw, err := h.Proxy(ctx, "/api/v1/nodes/"+nodes.Items[i].Name+"/proxy/stats/summary")
			if err == nil {
				err = json.Unmarshal(raw, &answers[i].summary)
			}
			answers[i].err = err
		})
	}
	asked.Wait()

	for i := range nodes.Items {
		node, summary := nodes.Items[i].Name, answers[i].summary
		if err := answers[i].err; err != nil {
			seen.silent[node] = true
			logf.FromContext(ctx).V(1).Info("Could not read kubelet stats", "node", node, "error", err.Error())
			continue
		}
		size := nodes.Items[i].Status.Capacity.Memory().Value()
		if memory := summary.Node.Memory; memory != nil && memory.Available != nil && size > 0 && float64(*memory.Available)/float64(size) < 0.10 {
			seen.found = append(seen.found, h.alert(alertNodeMemory, map[string]string{alerts.LabelResource: node, alerts.LabelPath: "/cluster"}, node))
		}
		disks := []*kubeletFs{summary.Node.Fs}
		if summary.Node.Runtime != nil {
			disks = append(disks, summary.Node.Runtime.ImageFs)
		}
		for _, disk := range disks {
			if free, ok := disk.free(); ok && free < 0.10 {
				seen.found = append(seen.found, h.alert(alertNodeDisk, map[string]string{alerts.LabelResource: node, alerts.LabelPath: "/cluster"}, node))
				break
			}
		}
		for _, pod := range summary.Pods {
			for _, volume := range pod.Volumes {
				free, ok := volume.free()
				if volume.PVCRef == nil || !ok {
					continue
				}
				ours, system := "", ""
				switch {
				case free < 0.05:
					ours, system = alertVolumeFull, alertSystemVolume
				case free < 0.10:
					ours, system = alertVolumeFilling, alertSystemVolume
				case free < 0.15:
					ours = alertVolumeFilling
				}
				in(volume.PVCRef.Namespace, volume.PVCRef.Name, node, ours, system)
			}
		}
	}
	return nil
}

// observeReplicas asks Longhorn which volumes have lost copies of their data. It says false when it could not.
func (h *HostedAlerts) observeReplicas(ctx context.Context, in func(namespace, resource, node, ours, system string)) bool {
	volumes := &unstructured.UnstructuredList{}
	volumes.SetGroupVersionKind(longhornVolumeListKind)
	if err := h.Client.List(ctx, volumes, client.InNamespace(platform.LonghornTargetNS)); err != nil {
		// Longhorn is not installed yet, and so has no volumes.
		return meta.IsNoMatchError(err)
	}
	for i := range volumes.Items {
		read := func(fields ...string) string {
			value, _, _ := unstructured.NestedString(volumes.Items[i].Object, append([]string{"status"}, fields...)...)
			return value
		}
		claim, namespace := read("kubernetesStatus", "pvcName"), read("kubernetesStatus", "namespace")
		if claim == "" {
			continue
		}
		switch read("robustness") {
		case "degraded":
			in(namespace, claim, "", alertVolumeDegraded, alertSystemDegraded)
		case "faulted":
			in(namespace, claim, "", alertVolumeLost, alertSystemLost)
		}
	}
	return true
}

// observeNodeExporter asks the Metrics add-on's Prometheus what only its node exporter knows: a disk that became read-only,
// and how full the disks are that the kubelet does not use. It is the rule's own query. It says false when it got no answer.
func (h *HostedAlerts) observeNodeExporter(ctx context.Context, seen *observation) bool {
	for _, name := range []string{alertNodeDisk, alertNodeReadOnly} {
		results, err := h.query(ctx, h.rules[name].expr)
		if err != nil {
			logf.FromContext(ctx).V(1).Info("Could not ask Prometheus", "alert", name, "error", err.Error())
			return false
		}
		for _, labels := range results {
			node := labels[alerts.LabelResource]
			seen.found = append(seen.found, h.alert(name, map[string]string{alerts.LabelResource: node, alerts.LabelPath: labels[alerts.LabelPath]}, node))
		}
	}
	return true
}

func (h *HostedAlerts) query(ctx context.Context, expr string) ([]map[string]string, error) {
	base := h.Prometheus
	if base == "" {
		base = "http://" + platform.MonitoringPrometheusService + "." + platform.MonitoringTargetNS + ".svc:9090"
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v1/query?"+url.Values{"query": {expr}}.Encode(), nil)
	if err != nil {
		return nil, err
	}
	// The default transport sends a Service's name through the customer's API server.
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, errors.New("Prometheus answered " + response.Status)
	}
	var parsed struct {
		Data struct {
			Result []struct {
				Metric map[string]string `json:"metric"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&parsed); err != nil {
		return nil, err
	}
	out := make([]map[string]string, 0, len(parsed.Data.Result))
	for _, result := range parsed.Data.Result {
		out = append(out, result.Metric)
	}
	return out, nil
}
