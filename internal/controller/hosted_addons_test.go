package controller

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	helmv1 "github.com/degoke/geass/pkg/helmchart/v1"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

func hostedAddonsReconciler(t *testing.T, objs ...client.Object) (*GeassClusterReconciler, client.Client) {
	t.Helper()
	scheme := longhornTestScheme(t)
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
	return &GeassClusterReconciler{Client: c, Scheme: scheme, APIReader: c}, c
}

func certManagerChartExists(t *testing.T, c client.Client) bool {
	t.Helper()
	err := c.Get(context.Background(), client.ObjectKey{Name: platform.CertManagerChartName, Namespace: platform.HelmChartNamespace}, &helmv1.HelmChart{})
	if apierrors.IsNotFound(err) {
		return false
	}
	require.NoError(t, err)
	return true
}

func TestAHostedClusterInstallsCertManagerWhenAnIngressFirstAsksForACertificate(t *testing.T) {
	cluster := &geassv1alpha1.GeassCluster{ObjectMeta: metav1.ObjectMeta{Name: "geass", Namespace: platform.SystemNamespace}}
	r, c := hostedAddonsReconciler(t, cluster)
	ctx := context.Background()

	_, _, err := r.reconcileAddons(ctx, cluster)
	require.NoError(t, err)
	require.False(t, certManagerChartExists(t, c), "nothing asks for a certificate yet")

	require.NoError(t, c.Create(ctx, &networkingv1.Ingress{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "apps",
		Annotations: map[string]string{certManagerIssuerAnnotation: platform.ClusterIssuerName}}}))
	_, _, err = r.reconcileAddons(ctx, cluster)
	require.NoError(t, err)
	require.True(t, certManagerChartExists(t, c))
}

func TestAClusterWithItsOwnControlPlaneInstallsCertManagerAtOnce(t *testing.T) {
	cluster := &geassv1alpha1.GeassCluster{ObjectMeta: metav1.ObjectMeta{Name: "geass", Namespace: platform.SystemNamespace}}
	r, c := hostedAddonsReconciler(t, cluster, controlPlaneNode("server", true))
	_, _, err := r.reconcileAddons(context.Background(), cluster)
	require.NoError(t, err)
	require.True(t, certManagerChartExists(t, c))
}

func TestAHostedClusterInstallsScaleToZeroForTheFirstAppThatAsks(t *testing.T) {
	cluster := &geassv1alpha1.GeassCluster{ObjectMeta: metav1.ObjectMeta{Name: "geass", Namespace: platform.SystemNamespace}}
	app := &geassv1alpha1.GeassApp{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "apps"}}
	r, c := hostedAddonsReconciler(t, cluster, app)
	ctx := context.Background()

	wanted, err := r.serverlessWanted(ctx, cluster)
	require.NoError(t, err)
	require.False(t, wanted)

	app.Spec.ScaleToZero = &geassv1alpha1.GeassAppScaleToZeroSpec{Enabled: true}
	require.NoError(t, c.Update(ctx, app))
	wanted, err = r.serverlessWanted(ctx, cluster)
	require.NoError(t, err)
	require.True(t, wanted)

	r, _ = hostedAddonsReconciler(t, cluster, app, controlPlaneNode("server", true))
	wanted, err = r.serverlessWanted(ctx, cluster)
	require.NoError(t, err)
	require.False(t, wanted, "a cluster with its own control plane installs it only when the setting asks")
}

func TestAHostedClusterShrinksTheTraefikHubCRDsAndKeepsThem(t *testing.T) {
	crd := func(name string) *unstructured.Unstructured {
		obj := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"versions": []any{map[string]any{
			"name": "v1alpha1", "served": true, "storage": true,
			"schema":                   map[string]any{"openAPIV3Schema": map[string]any{"type": "object", "properties": map[string]any{"spec": map[string]any{"type": "object"}}}},
			"subresources":             map[string]any{"status": map[string]any{}},
			"additionalPrinterColumns": []any{map[string]any{"name": "Age", "type": "date", "jsonPath": ".metadata.creationTimestamp"}},
		}}}}}
		obj.SetGroupVersionKind(crdGVK)
		obj.SetName(name)
		return obj
	}
	r, c := hostedAddonsReconciler(t, crd("apis.hub.traefik.io"), crd("ingressroutes.traefik.io"))
	ctx := context.Background()
	stored := func(name string) map[string]any {
		got := &unstructured.Unstructured{}
		got.SetGroupVersionKind(crdGVK)
		require.NoError(t, c.Get(ctx, client.ObjectKey{Name: name}, got), "%s still exists", name)
		versions, _, _ := unstructured.NestedSlice(got.Object, "spec", "versions")
		return versions[0].(map[string]any)
	}

	require.Equal(t, traefikHubCheckEvery, r.shrinkTraefikHubCRDs(ctx))

	hub := stored("apis.hub.traefik.io")
	require.Equal(t, map[string]any{"openAPIV3Schema": map[string]any{"type": "object", "x-kubernetes-preserve-unknown-fields": true}}, hub["schema"])
	require.NotContains(t, hub, "subresources")
	require.NotContains(t, hub, "additionalPrinterColumns")
	require.Equal(t, true, hub["served"], "the Traefik chart checks that the API is served")
	require.Contains(t, stored("ingressroutes.traefik.io"), "subresources", "Traefik's own CRDs are left alone")

	r, c = hostedAddonsReconciler(t, crd("apis.hub.traefik.io"), controlPlaneNode("server", true))
	require.Zero(t, r.shrinkTraefikHubCRDs(ctx))
	require.Contains(t, stored("apis.hub.traefik.io"), "subresources", "a cluster with its own control plane keeps them whole")
}
