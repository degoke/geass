package controller

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

type reserveEnv struct {
	t *testing.T
	c client.Client
	r *GeassNodeReserveReconciler
	// at is the time.
	at time.Time
}

func newReserveEnv(t *testing.T, objects ...client.Object) *reserveEnv {
	t.Helper()
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{geassv1alpha1.AddToScheme, corev1.AddToScheme, batchv1.AddToScheme} {
		require.NoError(t, add(scheme))
	}
	objects = append(objects, &geassv1alpha1.GeassCluster{ObjectMeta: metav1.ObjectMeta{Name: "main", Namespace: platform.SystemNamespace}})
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).WithStatusSubresource(&corev1.Node{}, &batchv1.Job{}).Build()
	e := &reserveEnv{t: t, c: c, at: time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)}
	e.r = &GeassNodeReserveReconciler{Client: c, now: func() time.Time { return e.at }}
	return e
}

func (e *reserveEnv) reconcile() ctrl.Result {
	e.t.Helper()
	result, err := e.r.Reconcile(context.Background(), ctrl.Request{NamespacedName: client.ObjectKey{Namespace: platform.SystemNamespace, Name: "main"}})
	require.NoError(e.t, err)
	return result
}

func (e *reserveEnv) jobs() []batchv1.Job {
	e.t.Helper()
	var jobs batchv1.JobList
	require.NoError(e.t, e.c.List(context.Background(), &jobs))
	return jobs.Items
}

func (e *reserveEnv) node(name string) *corev1.Node {
	e.t.Helper()
	var node corev1.Node
	require.NoError(e.t, e.c.Get(context.Background(), client.ObjectKey{Name: name}, &node))
	return &node
}

func (e *reserveEnv) finish(condition batchv1.JobConditionType) {
	e.t.Helper()
	job := e.jobs()[0]
	job.Status.Conditions = []batchv1.JobCondition{{Type: condition, Status: corev1.ConditionTrue, LastTransitionTime: metav1.NewTime(e.at)}}
	require.NoError(e.t, e.c.Status().Update(context.Background(), &job))
}

func (e *reserveEnv) offer(name, memory string) {
	e.t.Helper()
	node := e.node(name)
	node.Status.Allocatable[corev1.ResourceMemory] = resource.MustParse(memory)
	require.NoError(e.t, e.c.Status().Update(context.Background(), node))
}

func worker(name string, mutate ...func(*corev1.Node)) *corev1.Node {
	size := func() corev1.ResourceList {
		return corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2"), corev1.ResourceMemory: resource.MustParse("4Gi")}
	}
	node := kubeNode(name, corev1.ConditionTrue)
	node.Status.Capacity, node.Status.Allocatable = size(), size()
	node.Status.NodeInfo.KubeletVersion = "v1.36.5+k3s1"
	for _, m := range mutate {
		m(&node)
	}
	return &node
}

func podReserving(node, memory string) *corev1.Pod {
	return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "app", Namespace: "shop"}, Spec: corev1.PodSpec{NodeName: node, Containers: []corev1.Container{{
		Name: "app", Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse(memory)}}}}}}
}

func TestServersThatJoinedWithoutTheReserveGetItOneAtATime(t *testing.T) {
	e := newReserveEnv(t, worker("a"), worker("b"), worker("server", func(n *corev1.Node) { n.Labels = map[string]string{controlPlaneLabel: "true"} }))

	e.reconcile()
	require.Len(t, e.jobs(), 1)
	pod := e.jobs()[0].Spec.Template.Spec
	require.Equal(t, "a", pod.NodeName)
	require.True(t, pod.HostPID)
	require.True(t, *pod.Containers[0].SecurityContext.Privileged)

	e.finish(batchv1.JobComplete)
	require.Equal(t, nodeReserveRecheck, e.reconcile().RequeueAfter, "the server is restarting K3s")
	require.Len(t, e.jobs(), 1, "the second server waits for the first")

	e.offer("a", "2900Mi")
	e.reconcile()
	require.Len(t, e.jobs(), 1)
	require.Equal(t, "b", e.jobs()[0].Spec.Template.Spec.NodeName)

	e.finish(batchv1.JobComplete)
	e.offer("b", "2900Mi")
	require.Equal(t, nodeReserveIdle, e.reconcile().RequeueAfter)
	require.Empty(t, e.jobs(), "the control plane server is the installer's")
}

func TestAServerThatIsTooFullIsLeftAloneAndSaysWhy(t *testing.T) {
	e := newReserveEnv(t, worker("full"), podReserving("full", "3900Mi"))
	e.reconcile()
	require.Empty(t, e.jobs())
	require.Contains(t, e.node("full").Annotations[platform.AnnotationNodeReserveOff], "more memory than would be left")

	require.NoError(t, e.c.Delete(context.Background(), podReserving("full", "1")))
	e.reconcile()
	require.Len(t, e.jobs(), 1, "it is looked at again when there is room")
	e.offer("full", "2900Mi")
	e.finish(batchv1.JobComplete)
	e.reconcile()
	require.NotContains(t, e.node("full").Annotations, platform.AnnotationNodeReserveOff)
}

func TestNothingIsRestartedWhileAServerIsDown(t *testing.T) {
	e := newReserveEnv(t, worker("a"), worker("b", func(n *corev1.Node) { n.Status.Conditions[0].Status = corev1.ConditionFalse }))
	require.Equal(t, nodeReserveWait, e.reconcile().RequeueAfter)
	require.Empty(t, e.jobs())
}

func TestServersThatAreNotOursToChangeAreSkipped(t *testing.T) {
	e := newReserveEnv(t,
		worker("cordoned", func(n *corev1.Node) { n.Spec.Unschedulable = true }),
		worker("not-k3s", func(n *corev1.Node) { n.Status.NodeInfo.KubeletVersion = "v1.36.5" }),
		worker("tried", func(n *corev1.Node) {
			n.Annotations = map[string]string{platform.AnnotationNodeReserveTried: platform.NodeReserveVersion}
		}))
	e.reconcile()
	require.Empty(t, e.jobs())
}

func failedReservePod(job batchv1.Job, code int32, message string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "p", Namespace: job.Namespace, Labels: map[string]string{batchv1.JobNameLabel: job.Name}},
		Status: corev1.PodStatus{Phase: corev1.PodFailed, ContainerStatuses: []corev1.ContainerStatus{{
			State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: code, Message: message}}}}},
	}
}

func TestAServerThatIsBusyIsTriedAgainAfterAnHourAndOneWithItsOwnSettingsIsNot(t *testing.T) {
	for name, tt := range map[string]struct {
		code  int32
		tries int
	}{"busy": {platform.NodeReserveExitBusy, 1}, "own settings": {platform.NodeReserveExitOwnSettings, 0}} {
		t.Run(name, func(t *testing.T) {
			e := newReserveEnv(t, worker("a"))
			e.reconcile()
			require.NoError(t, e.c.Create(context.Background(), failedReservePod(e.jobs()[0], tt.code, "the reason\n")))
			e.finish(batchv1.JobFailed)

			e.reconcile()
			require.Equal(t, "the reason", e.node("a").Annotations[platform.AnnotationNodeReserveOff])
			require.Len(t, e.jobs(), 1, "the failed Job marks the wait")

			e.at = e.at.Add(nodeReserveRetry + time.Minute)
			e.reconcile() // The Job goes, and
			e.reconcile() // the server is looked at again.
			require.Len(t, e.jobs(), tt.tries)
		})
	}
}

func TestAServerThatWentBackIsNotTriedAgain(t *testing.T) {
	e := newReserveEnv(t, worker("a"))
	e.reconcile()
	e.finish(batchv1.JobComplete)
	e.at = e.at.Add(nodeReserveSettle + time.Minute)
	e.reconcile()
	require.Contains(t, e.node("a").Annotations[platform.AnnotationNodeReserveOff], "turned off again")
	e.reconcile()
	require.Empty(t, e.jobs())
}
