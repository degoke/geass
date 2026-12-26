package controller

import (
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

func TestAFailedResourceResumesAfterItsSpecChanges(t *testing.T) {
	failed := platform.SetCondition(nil, platform.ConditionReady, metav1.ConditionFalse, platform.ConditionReasonProvisionFailed, platform.ProvisionFailedUserMessage)
	started := metav1.Now()
	retry := &geassv1alpha1.GeassReconcileRetryStatus{ReconcileFailures: 5, ReconcileFailureStarted: &started, ReconcileFailureGeneration: 2}

	if _, paused := beginProvisionReconcile(failed, 2, retry); !paused {
		t.Fatal("a failed resource was retried without a change")
	}
	if _, paused := beginProvisionReconcile(failed, 3, retry); paused {
		t.Fatal("a failed resource stayed paused after its spec changed")
	}
	if retry.ReconcileFailures != 0 || retry.ReconcileFailureGeneration != 0 {
		t.Fatalf("the retry record was not cleared for the new generation: %+v", retry)
	}
}
