package controller

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
)

// A customer's operator reads its geass-auth settings at start, so a change to them restarts it.
func TestChangedAuthSettingsRestartTheCustomersOperator(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, geassv1alpha1.AddToScheme(scheme))
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, appsv1.AddToScheme(scheme))
	cp := testControlPlane()
	cp.Namespace = CustomersNamespace
	settings := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: CustomerAuthSecretName(cp.Name), Namespace: cp.Namespace},
		Data: map[string][]byte{"GEASS_AUTH_URL": []byte("http://geass-auth.geass-production.svc:3000")}}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(cp, settings).Build()
	r := &GeassControlPlaneReconciler{Client: c, Scheme: scheme, OperatorImage: testOperatorImage}
	ctx := context.Background()

	annotation := func() string {
		deploy, err := r.ensureCustomerOperator(ctx, cp)
		require.NoError(t, err)
		return deploy.Spec.Template.Annotations[authSettingsAnnotation]
	}
	before := annotation()
	require.NotEmpty(t, before)
	require.Equal(t, before, annotation(), "nothing changed, nothing restarts")

	settings.Data["GEASS_AUTH_URL"] = []byte("https://geass-auth.geass-production.svc:3000")
	require.NoError(t, c.Update(ctx, settings))
	require.NotEqual(t, before, annotation())

	requests := controlPlaneOfAuthSecret(ctx, settings)
	require.Len(t, requests, 1)
	require.Equal(t, client.ObjectKeyFromObject(cp), requests[0].NamespacedName)
	require.Empty(t, controlPlaneOfAuthSecret(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: cp.Name + "-kubeconfig", Namespace: cp.Namespace}}))
}
