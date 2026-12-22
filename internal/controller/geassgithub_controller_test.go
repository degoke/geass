package controller

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

// Against a real API server, which enforces the CRD's schema: status.ready is required, and a merge patch of a first status
// that is not ready leaves it out.
var _ = Describe("GeassGitHubConnection status", func() {
	ctx := context.Background()
	reconcile := func(name string) geassv1alpha1.GeassGitHubConnection {
		r := &GeassGitHubConnectionReconciler{Client: k8sClient, Scheme: k8sClient.Scheme()}
		_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKey{Name: name, Namespace: platform.SystemNamespace}})
		Expect(err).NotTo(HaveOccurred())
		var stored geassv1alpha1.GeassGitHubConnection
		Expect(k8sClient.Get(ctx, client.ObjectKey{Name: name, Namespace: platform.SystemNamespace}, &stored)).To(Succeed())
		return stored
	}

	It("records a connection that is not ready the first time it is looked at", func() {
		connection := &geassv1alpha1.GeassGitHubConnection{
			ObjectMeta: metav1.ObjectMeta{Name: "envtest-unready-github", Namespace: platform.SystemNamespace},
			Spec:       geassv1alpha1.GeassGitHubConnectionSpec{SecretRef: corev1.LocalObjectReference{Name: "envtest-missing-token"}},
		}
		Expect(k8sClient.Create(ctx, connection)).To(Succeed())

		stored := reconcile(connection.Name)

		Expect(stored.Status.Ready).To(BeFalse())
		ready := apimeta.FindStatusCondition(stored.Status.Conditions, platform.ConditionReady)
		Expect(ready).NotTo(BeNil())
		Expect(ready.Reason).To(Equal("SecretUnavailable"))
	})
})
