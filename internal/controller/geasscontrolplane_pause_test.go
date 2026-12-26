package controller

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

func setPaused(t *testing.T, r *GeassControlPlaneReconciler, paused bool, version string) *geassv1alpha1.GeassControlPlane {
	t.Helper()
	cp := testControlPlane()
	require.NoError(t, r.Get(context.Background(), client.ObjectKeyFromObject(cp), cp))
	cp.Spec.Paused, cp.Spec.Version = paused, version
	require.NoError(t, r.Update(context.Background(), cp))
	return reconcileControlPlane(t, r, cp)
}

func TestAPausedControlPlaneStopsItsPodsKeepsItsDataAndStartsAgain(t *testing.T) {
	r := controlPlaneReconciler(t, testControlPlane())
	r.OperatorImage = testOperatorImage
	withCustomerCluster(r, newCustomerCluster(t, r.Scheme, nil))
	reconcileControlPlane(t, r, testControlPlane())
	rollOutControlPlane(t, r)
	running := reconcileControlPlane(t, r, testControlPlane())
	require.EqualValues(t, 1, *customerOperator(t, r).Spec.Replicas)
	version := running.Spec.Version
	pki, token := controlPlaneSecret(t, r, "cp-pki").Data, controlPlaneSecret(t, r, "cp-token").Data

	paused := setPaused(t, r, true, version)
	require.EqualValues(t, 0, *controlPlaneStatefulSet(t, r).Spec.Replicas)
	require.EqualValues(t, 0, *customerOperator(t, r).Spec.Replicas)
	ready := meta.FindStatusCondition(paused.Status.Conditions, controlPlaneReady)
	require.Equal(t, metav1.ConditionFalse, ready.Status)
	require.Equal(t, platform.ControlPlaneReasonPaused, ready.Reason)
	require.WithinDuration(t, time.Now(), ready.LastTransitionTime.Time, time.Minute)

	// An upgrade during the pause does not count as run.
	paused = setPaused(t, r, true, "v1.37.0+k3s1")
	require.Equal(t, version, paused.Status.Version)

	stopped := controlPlaneStatefulSet(t, r)
	stopped.Status = appsv1.StatefulSetStatus{ObservedGeneration: stopped.Generation, CurrentRevision: "r1", UpdateRevision: "r1"}
	require.NoError(t, r.Status().Update(context.Background(), stopped))
	resumed := setPaused(t, r, false, version)
	require.EqualValues(t, 1, *controlPlaneStatefulSet(t, r).Spec.Replicas)
	require.Equal(t, "Starting", meta.FindStatusCondition(resumed.Status.Conditions, controlPlaneReady).Reason)
	rollOutControlPlane(t, r)
	reconcileControlPlane(t, r, testControlPlane())
	require.EqualValues(t, 1, *customerOperator(t, r).Spec.Replicas)
	require.Equal(t, pki, controlPlaneSecret(t, r, "cp-pki").Data, "the customer's servers trust the same authorities")
	require.Equal(t, token, controlPlaneSecret(t, r, "cp-token").Data)
}

func TestThePauseAndItsEndEachStartANewTimeOnTheReadyCondition(t *testing.T) {
	r := controlPlaneReconciler(t)
	cp := testControlPlane()
	old := metav1.NewTime(time.Now().Add(-time.Hour))
	set := func(reason string) *metav1.Condition {
		r.setReady(cp, metav1.ConditionFalse, reason, "")
		return meta.FindStatusCondition(cp.Status.Conditions, controlPlaneReady)
	}
	set(controlPlaneReasonStarting).LastTransitionTime = old
	require.Equal(t, old, set(controlPlaneReasonFailed).LastTransitionTime)
	paused := set(platform.ControlPlaneReasonPaused)
	require.NotEqual(t, old, paused.LastTransitionTime)
	paused.LastTransitionTime = old
	require.Equal(t, old, set(platform.ControlPlaneReasonPaused).LastTransitionTime)
	require.NotEqual(t, old, set(controlPlaneReasonStarting).LastTransitionTime)
}
