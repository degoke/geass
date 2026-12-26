package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	monitoringv1alpha1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1alpha1"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/alerts"
	"github.com/degoke/geass/pkg/platform"
)

// slackStandIn is one Slack for every customer: what was posted, by the path of the webhook URL.
type slackStandIn struct {
	*httptest.Server
	mu     sync.Mutex
	posted map[string][]string
}

func newSlackStandIn(t *testing.T) *slackStandIn {
	t.Helper()
	slack := &slackStandIn{posted: map[string][]string{}}
	slack.Server = httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var body struct {
			Attachments []struct{ Title, Text string } `json:"attachments"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		slack.mu.Lock()
		defer slack.mu.Unlock()
		for _, message := range body.Attachments {
			slack.posted[r.URL.Path] = append(slack.posted[r.URL.Path], message.Title+"\n"+message.Text)
		}
	}))
	t.Cleanup(slack.Close)
	return slack
}

func (s *slackStandIn) to(path string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.posted[path], "\n---\n")
}

// hostedCustomer is one customer's cluster, and the operator that looks after it.
type hostedCustomer struct {
	client.Client
	alerts *HostedAlerts
	now    time.Time
	// kubelets is what each server's kubelet says. A server that is not in it does not answer.
	kubelets map[string]string
	problems []problem
}

func newHostedCustomer(t *testing.T, slack *slackStandIn, path string, objects ...client.Object) *hostedCustomer {
	t.Helper()
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{geassv1alpha1.AddToScheme, clientgoscheme.AddToScheme, monitoringv1.AddToScheme, monitoringv1alpha1.AddToScheme} {
		require.NoError(t, add(scheme))
	}
	scheme.AddKnownTypeWithName(longhornVolumeKind, &unstructured.Unstructured{})
	scheme.AddKnownTypeWithName(longhornVolumeListKind, &unstructured.UnstructuredList{})
	secret := slackSecret()
	secret.Data["aaaaaaa1"] = []byte(slack.URL + path)
	customer := &hostedCustomer{
		Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(append(objects, slackPlatform(), secret)...).Build(),
		now:    alertNow, kubelets: map[string]string{},
	}
	collector := NewProblemCollector()
	collector.now = func() time.Time { return customer.now }
	customer.alerts = &HostedAlerts{
		Client: customer.Client, Problems: collector, Sender: &alerts.Sender{HTTP: slack.Client()},
		Now: func() time.Time { return customer.now },
		Proxy: func(_ context.Context, path string) ([]byte, error) {
			node := strings.TrimSuffix(strings.TrimPrefix(path, "/api/v1/nodes/"), "/proxy/stats/summary")
			if said, ok := customer.kubelets[node]; ok {
				return []byte(said), nil
			}
			return nil, errors.New("no answer")
		},
	}
	return customer
}

var hostedNamespaces = []namespaceInfo{
	{Namespace: "p1-production", Project: "p1", ProjectName: "Payments", Environment: "production"},
	{Namespace: "p1-pr-7", Project: "p1", ProjectName: "Payments", Environment: "pr-7", PullRequest: true},
}

// run looks every 30 seconds for a while.
func (c *hostedCustomer) run(t *testing.T, wait time.Duration) {
	t.Helper()
	for end := c.now.Add(wait); c.now.Before(end); c.now = c.now.Add(30 * time.Second) {
		c.alerts.Problems.set(c.problems, hostedNamespaces, c.now)
		require.NoError(t, c.alerts.Look(context.Background()))
	}
}

func failedDeploy(name string) problem {
	return problem{Key: "deploy.failed/service/" + name, Kind: geassv1alpha1.AlertDeployFailed, Severity: alerts.SeverityCritical,
		Project: "p1", ProjectName: "Payments", Environment: "production", Resource: name, ResourceKind: "service", Path: "/projects/p1/apps/" + name}
}

func hostedNode(name string) *corev1.Node {
	return &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: name}}
}

func crashingPod(namespace, name string) *corev1.Pod {
	return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name}, Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{
		{State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}}}}}
}

func hostedCluster(longhorn, monitoring bool) *geassv1alpha1.GeassCluster {
	cluster := &geassv1alpha1.GeassCluster{ObjectMeta: metav1.ObjectMeta{Name: "default", Namespace: platform.SystemNamespace}}
	cluster.Spec.Addons.Longhorn.Enabled = &longhorn
	cluster.Spec.Addons.Monitoring.Enabled = &monitoring
	return cluster
}

// Two customers whose clusters use the same names for everything, down to the id of the channel: all that tells them apart
// is whose operator it is.
func TestACustomerNeverGetsAnothersAlerts(t *testing.T) {
	slack := newSlackStandIn(t)
	acme := newHostedCustomer(t, slack, "/acme", hostedNode("worker-1"), hostedCluster(false, false))
	globex := newHostedCustomer(t, slack, "/globex", hostedNode("worker-1"), hostedCluster(false, false), crashingPod("p1-production", "globex-pod"))
	quiet := newHostedCustomer(t, slack, "/quiet", hostedNode("worker-1"), hostedCluster(false, false))
	acme.kubelets["worker-1"], globex.kubelets["worker-1"], quiet.kubelets["worker-1"] = "{}", "{}", "{}"
	acme.problems, globex.problems = []problem{failedDeploy("acme-web")}, []problem{failedDeploy("globex-web")}

	var operators sync.WaitGroup
	for _, customer := range []*hostedCustomer{acme, globex, quiet} {
		operators.Go(func() { customer.run(t, 30*time.Minute) })
	}
	operators.Wait()
	acme.problems, globex.problems = nil, nil
	for _, customer := range []*hostedCustomer{acme, globex, quiet} {
		customer.run(t, 30*time.Minute)
	}

	require.Contains(t, slack.to("/acme"), "acme-web (Payments / production)")
	require.Contains(t, slack.to("/acme"), "Resolved: Deploy failed")
	require.NotContains(t, slack.to("/acme"), "globex")
	require.Contains(t, slack.to("/globex"), "globex-web (Payments / production)")
	require.Contains(t, slack.to("/globex"), "globex-pod")
	require.NotContains(t, slack.to("/globex"), "acme")
	require.Empty(t, slack.to("/quiet"))
	require.Len(t, slack.posted, 2, "and nothing was posted anywhere else")

	// What an operator keeps about its alerts is in its own customer's cluster.
	for customer, other := range map[*hostedCustomer]string{acme: "globex", globex: "acme"} {
		stored := &corev1.ConfigMap{}
		require.NoError(t, customer.Get(context.Background(), client.ObjectKey{Name: alerts.StateConfigMapName, Namespace: platform.SystemNamespace}, stored))
		require.NotContains(t, fmt.Sprint(stored.Data), other)
	}
}

// The other half of keeping customers apart: an operator has no way into a cluster but its own customer's.
func TestEachCustomersOperatorHasItsOwnClustersCredentialsAlone(t *testing.T) {
	for _, name := range []string{"acme", "globex"} {
		cp := &geassv1alpha1.GeassControlPlane{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: CustomersNamespace}}
		pod := customerOperatorPodSpec(cp, testOperatorImage, "")
		require.False(t, *pod.AutomountServiceAccountToken)
		require.Len(t, pod.Volumes, 1)
		require.Equal(t, name+"-kubeconfig", pod.Volumes[0].Secret.SecretName)
		require.Len(t, pod.Containers[0].EnvFrom, 1)
		require.Equal(t, name+"-geass-auth", pod.Containers[0].EnvFrom[0].SecretRef.Name)
	}
}

func TestAHostedCustomerIsToldWithoutAnyAddOnAndOnlyOnce(t *testing.T) {
	slack := newSlackStandIn(t)
	customer := newHostedCustomer(t, slack, "/acme", hostedCluster(false, false))
	customer.problems = []problem{failedDeploy("web")}

	customer.run(t, 90*time.Second)
	require.Len(t, slack.posted["/acme"], 1, "about a minute after the problem")

	// The operator restarts, and reads what it had sent.
	customer.alerts.tracker, customer.alerts.stored = nil, ""
	customer.run(t, time.Hour)
	require.Len(t, slack.posted["/acme"], 1)
}

func TestAnOperatorThatHasNotLookedYetSaysNothingIsOver(t *testing.T) {
	slack := newSlackStandIn(t)
	customer := newHostedCustomer(t, slack, "/acme", hostedCluster(false, false))
	customer.problems = []problem{failedDeploy("web")}
	customer.run(t, 5*time.Minute)

	customer.alerts.Problems.clear()
	for range 60 {
		customer.now = customer.now.Add(30 * time.Second)
		require.NoError(t, customer.alerts.Look(context.Background()))
	}
	require.Len(t, slack.posted["/acme"], 1)
}

// found is what one look sees, as the alert, the resource and the project of each.
func (c *hostedCustomer) found(t *testing.T) ([]string, observation) {
	t.Helper()
	rules, err := hostedRules()
	require.NoError(t, err)
	c.alerts.rules = rules
	seen, err := c.alerts.observe(context.Background(), c.problems, hostedNamespaces)
	require.NoError(t, err)
	out := make([]string, 0, len(seen.found))
	for _, alert := range seen.found {
		require.NotEmpty(t, alert.Annotations["title"], alert.Rule)
		require.NotEmpty(t, alert.Annotations["summary"], alert.Rule)
		require.NotEmpty(t, alert.Labels[alerts.LabelSeverity], alert.Rule)
		require.True(t, alerts.ValidKind(alert.Labels[alerts.LabelKind]), alert.Rule)
		out = append(out, strings.TrimSpace(alert.Rule+" "+alert.Labels[alerts.LabelResource]+" "+alert.Labels[alerts.LabelProject]))
	}
	return out, seen
}

func TestPodsThatCrashAreTheProjectsOrThePlatformsAndAPullRequestsAreNobodys(t *testing.T) {
	healthy := crashingPod("p1-production", "healthy")
	healthy.Status.ContainerStatuses[0].State = corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}
	customer := newHostedCustomer(t, newSlackStandIn(t), "/acme",
		healthy, crashingPod("p1-production", "web-1"), crashingPod("p1-pr-7", "web-2"), crashingPod("kube-system", "coredns-1"))

	found, _ := customer.found(t)
	require.ElementsMatch(t, []string{"GeassPodCrashLooping web-1 p1", "GeassSystemPodCrashLooping coredns-1"}, found)
}

func TestTheKubeletSaysHowFullDisksAndVolumesAre(t *testing.T) {
	customer := newHostedCustomer(t, newSlackStandIn(t), "/acme", hostedNode("full"), hostedNode("roomy"), hostedNode("gone"))
	volume := func(namespace, name string, percentFree int) string {
		return fmt.Sprintf(`{"availableBytes":%d,"capacityBytes":100,"pvcRef":{"name":%q,"namespace":%q}}`, percentFree, name, namespace)
	}
	customer.kubelets["full"] = `{"node":{"fs":{"availableBytes":50,"capacityBytes":100},"runtime":{"imageFs":{"availableBytes":9,"capacityBytes":100}}},"pods":[{"volume":[` +
		strings.Join([]string{
			volume("p1-production", "ok", 15), volume("p1-production", "filling", 14), volume("p1-production", "nearly", 5), volume("p1-production", "full", 4),
			volume("p1-pr-7", "preview", 1), volume("monitoring", "system-ok", 10), volume("monitoring", "system-full", 9),
			`{"availableBytes":1,"capacityBytes":100,"name":"scratch"}`, `{"pvcRef":{"name":"unknown","namespace":"p1-production"}}`,
		}, ",") + `]},{}]}`
	customer.kubelets["roomy"] = `{"node":{"fs":{"availableBytes":10,"capacityBytes":100}}}`

	found, seen := customer.found(t)

	require.ElementsMatch(t, []string{
		"GeassNodeDiskFilling full", "GeassVolumeFillingUp filling p1", "GeassVolumeFillingUp nearly p1", "GeassVolumeAlmostFull full p1",
		"GeassSystemVolumeFillingUp system-full",
	}, found)
	require.True(t, seen.unknown(alerts.Alert{Rule: alertNodeDisk, Node: "gone"}), "a full disk often takes its server down with it, and is not emptied by that")
	require.False(t, seen.unknown(alerts.Alert{Rule: alertNodeDisk, Node: "full"}))
	require.False(t, seen.unknown(alerts.Alert{Rule: alertNodeDisk, Node: "removed"}), "a server that was removed has no disk")
}

func TestTheKubeletSaysWhenAServerIsNearlyOutOfMemory(t *testing.T) {
	sized := func(name string) *corev1.Node {
		node := hostedNode(name)
		node.Status.Capacity = corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("1000")}
		return node
	}
	customer := newHostedCustomer(t, newSlackStandIn(t), "/acme", sized("low"), sized("roomy"), hostedNode("unsized"))
	customer.kubelets["low"] = `{"node":{"memory":{"availableBytes":99}}}`
	customer.kubelets["roomy"] = `{"node":{"memory":{"availableBytes":100}}}`
	customer.kubelets["unsized"] = `{"node":{"memory":{"availableBytes":1}}}`

	found, _ := customer.found(t)
	require.Equal(t, []string{"GeassNodeMemoryLow low"}, found)
}

func TestLonghornSaysWhichVolumesLostCopies(t *testing.T) {
	volume := func(name, robustness, namespace, claim string) client.Object {
		object := &unstructured.Unstructured{Object: map[string]any{"status": map[string]any{
			"robustness": robustness, "kubernetesStatus": map[string]any{"namespace": namespace, "pvcName": claim}}}}
		object.SetGroupVersionKind(longhornVolumeKind)
		object.SetName(name)
		object.SetNamespace(platform.LonghornTargetNS)
		return object
	}
	customer := newHostedCustomer(t, newSlackStandIn(t), "/acme", hostedCluster(true, false),
		volume("v1", "degraded", "p1-production", "db"), volume("v2", "faulted", "p1-production", "files"), volume("v3", "healthy", "p1-production", "ok"),
		volume("v4", "degraded", "monitoring", "metrics"), volume("v5", "faulted", "", ""))

	found, seen := customer.found(t)

	require.ElementsMatch(t, []string{"GeassVolumeDegraded db p1", "GeassVolumeUnavailable files p1", "GeassSystemVolumeDegraded metrics"}, found)
	require.False(t, seen.unknown(alerts.Alert{Rule: alertVolumeLost}))
}

func TestTheMetricsAddOnAddsWhatOnlyItsNodeExporterKnows(t *testing.T) {
	answer := func(w http.ResponseWriter, r *http.Request) {
		result := `[]`
		if strings.Contains(r.URL.Query().Get("query"), "node_filesystem_readonly") {
			result = `[{"metric":{"instance":"10.0.0.2:9100","nodename":"worker-1","resource":"worker-1","path":"/cluster"},"value":[0,"1"]}]`
		}
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":%s}}`, result)
	}
	prometheus := httptest.NewServer(http.HandlerFunc(answer))
	defer prometheus.Close()
	customer := newHostedCustomer(t, newSlackStandIn(t), "/acme", hostedCluster(false, true))
	customer.alerts.Prometheus = prometheus.URL

	found, seen := customer.found(t)
	require.Equal(t, []string{"GeassNodeDiskReadOnly worker-1"}, found)
	require.NotContains(t, seen.found[0].Labels, "instance", "the same disk, seen by the kubelet, is the same alert")
	require.False(t, seen.unknown(seen.found[0]))

	prometheus.Close()
	_, down := customer.found(t)
	require.True(t, down.unknown(seen.found[0]), "a disk is not repaired because Prometheus does not answer")
}

func TestEveryAlertRuleHasAHostedCounterpart(t *testing.T) {
	hosted := append(slices.Collect(maps.Values(problemAlerts)), alertPodCrashing, alertSystemPodCrashing, alertVolumeFilling,
		alertVolumeFull, alertSystemVolume, alertNodeDisk, alertNodeMemory, alertNodeReadOnly, alertVolumeDegraded, alertVolumeLost,
		alertSystemDegraded, alertSystemLost)
	all := allAlertRules()
	rules := make([]string, 0, len(all))
	for _, rule := range all {
		rules = append(rules, rule.Alert)
	}
	require.ElementsMatch(t, rules, hosted, "a rule that is new needs a look at the cluster in hosted_alerts.go")

	made, err := hostedRules()
	require.NoError(t, err)
	require.Equal(t, alerts.Timing{For: 15 * time.Minute, Keep: 5 * time.Minute, Linger: 5 * time.Minute}, made[alertPodCrashing].timing)
	require.Equal(t, alerts.Timing{Keep: 5 * time.Minute}, made["GeassDeployFailed"].timing)
}

func TestAClusterWhoseOperatorSendsHasNoSecondSender(t *testing.T) {
	ctx := context.Background()
	c := routingClient(t, slackPlatform(), slackSecret())
	_, err := (&AlertRoutingReconciler{Client: c}).Reconcile(ctx, ctrl.Request{})
	require.NoError(t, err)

	_, err = (&AlertRoutingReconciler{Client: c, Elsewhere: true}).Reconcile(ctx, ctrl.Request{})
	require.NoError(t, err)

	key := client.ObjectKey{Name: alerts.AlertmanagerConfigName, Namespace: platform.SystemNamespace}
	require.True(t, apierrors.IsNotFound(c.Get(ctx, key, &monitoringv1alpha1.AlertmanagerConfig{})))
}
