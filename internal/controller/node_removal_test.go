package controller

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/degoke/geass/pkg/platform"
)

type joinedFixture struct {
	r   *NodeRemovalReconciler
	now time.Time
}

// newJoinedFixture is a server called laptop with one pod on it, which leaves when it is asked unless held.
func newJoinedFixture(t *testing.T, ready, asked, held bool, labels map[string]string) *joinedFixture {
	t.Helper()
	f := &joinedFixture{now: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	status := corev1.ConditionUnknown
	if ready {
		status = corev1.ConditionTrue
	}
	node := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "laptop", UID: types.UID("node-uid"), Labels: labels},
		Status:     corev1.NodeStatus{Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: status}}},
	}
	if asked {
		node.Annotations = map[string]string{platform.AnnotationRemoveNode: f.now.Format(time.RFC3339)}
	}
	controller := true
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "shop", OwnerReferences: []metav1.OwnerReference{
			{APIVersion: "apps/v1", Kind: "ReplicaSet", Name: "web", UID: "rs", Controller: &controller},
		}},
		Spec: corev1.PodSpec{NodeName: "laptop"},
	}
	if held {
		pod.Finalizers = []string{"example.com/held"}
	}
	c := fake.NewClientBuilder().WithScheme(testPlatformScheme()).WithObjects(node, pod).
		WithIndex(&corev1.Pod{}, "spec.nodeName", func(o client.Object) []string { return []string{o.(*corev1.Pod).Spec.NodeName} }).Build()
	f.r = &NodeRemovalReconciler{Client: c, Now: func() time.Time { return f.now }}
	return f
}

func (f *joinedFixture) step(t *testing.T) time.Duration {
	t.Helper()
	result, err := f.r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Name: "laptop"}})
	require.NoError(t, err)
	return result.RequeueAfter
}

func (f *joinedFixture) node(t *testing.T) *corev1.Node {
	t.Helper()
	node := &corev1.Node{}
	err := f.r.Get(context.Background(), client.ObjectKey{Name: "laptop"}, node)
	if apierrors.IsNotFound(err) {
		return nil
	}
	require.NoError(t, err)
	return node
}

func TestARemovedServersWorkMovesBeforeItsNodeGoes(t *testing.T) {
	f := newJoinedFixture(t, true, true, false, nil)

	require.Equal(t, nodeRemovalPoll, f.step(t))
	node := f.node(t)
	require.NotNil(t, node, "the node stays until its pods have left")
	require.True(t, node.Spec.Unschedulable)
	err := f.r.Get(context.Background(), client.ObjectKey{Name: "web", Namespace: "shop"}, &corev1.Pod{})
	require.True(t, apierrors.IsNotFound(err), "the pod was evicted")

	require.Zero(t, f.step(t))
	require.Nil(t, f.node(t))
}

func TestAPodThatWillNotLeaveDoesNotHoldARemovedServerForEver(t *testing.T) {
	f := newJoinedFixture(t, true, true, true, nil)
	f.step(t)
	require.Equal(t, nodeRemovalPoll, f.step(t))
	require.NotNil(t, f.node(t))

	f.now = f.now.Add(nodeRemovalDrainTimeout)
	require.Zero(t, f.step(t))
	require.Nil(t, f.node(t))
}

func TestAServerThatDoesNotAnswerIsRemovedAtOnce(t *testing.T) {
	f := newJoinedFixture(t, false, true, true, nil)
	require.Zero(t, f.step(t))
	require.Nil(t, f.node(t))
}

func TestANodeNobodyAskedToRemoveIsLeftAlone(t *testing.T) {
	f := newJoinedFixture(t, true, false, false, nil)
	require.Zero(t, f.step(t))
	require.False(t, f.node(t).Spec.Unschedulable)

	f = newJoinedFixture(t, true, true, false, map[string]string{"node-role.kubernetes.io/control-plane": "true"})
	require.Zero(t, f.step(t))
	require.False(t, f.node(t).Spec.Unschedulable, "the control plane is never removed this way")
}
