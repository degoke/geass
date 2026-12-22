package controller

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	helmv1 "github.com/degoke/geass/pkg/helmchart/v1"
	"github.com/degoke/geass/pkg/platform"
	"github.com/degoke/geass/pkg/sealed"
)

func sealedApp(t *testing.T) (*geassv1alpha1.GeassApp, *corev1.Secret) {
	key, err := sealed.NewKey()
	require.NoError(t, err)
	value, err := sealed.Seal(key.PublicKey(), []byte("s3cret"))
	require.NoError(t, err)
	app := &geassv1alpha1.GeassApp{
		ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: platform.SystemNamespace,
			Annotations: map[string]string{platform.SealedSecretsAnnotation: "true"}},
		Spec: geassv1alpha1.GeassAppSpec{Project: "shop", Environment: "production", Port: 8080,
			Source:    geassv1alpha1.GeassAppSource{Image: &geassv1alpha1.GeassAppImageSource{Image: "nginx:1.27-alpine"}},
			SecretRef: &corev1.LocalObjectReference{Name: "web-secrets"}},
	}
	values := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "web-secrets", Namespace: platform.SystemNamespace},
		Data: map[string][]byte{"API_KEY": []byte(value)}}
	return app, values
}

func TestSealedValuesGoToTheCSIDriverAndNeverIntoASecret(t *testing.T) {
	ctx := context.Background()
	app, values := sealedApp(t)
	scheme := runtime.NewScheme()
	require.NoError(t, geassv1alpha1.AddToScheme(scheme))
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, appsv1.AddToScheme(scheme))
	mapper := meta.NewDefaultRESTMapper(nil)
	mapper.Add(secretProviderClassGVK, meta.RESTScopeNamespace)
	c := fake.NewClientBuilder().WithScheme(scheme).WithRESTMapper(mapper).WithObjects(app, values).Build()
	r := &GeassAppReconciler{Client: c, Scheme: scheme}

	require.NoError(t, r.reconcileSecret(ctx, app, "shop-production"))

	require.Error(t, c.Get(ctx, client.ObjectKey{Namespace: "shop-production", Name: "web-secret"}, &corev1.Secret{}), "no Secret holds the value")
	spc := &unstructured.Unstructured{}
	spc.SetGroupVersionKind(secretProviderClassGVK)
	require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: "shop-production", Name: "web-sealed"}, spc))
	parameters, _, _ := unstructured.NestedStringMap(spc.Object, "spec", "parameters")
	require.Contains(t, parameters["objects"], `"API_KEY":"gsenc1:`)
	provider, _, _ := unstructured.NestedString(spc.Object, "spec", "provider")
	require.Equal(t, "geass", provider)

	volume := sealedSecretsVolume(app)
	require.Equal(t, "secrets-store.csi.k8s.io", volume.CSI.Driver)
	require.Equal(t, "web-sealed", volume.CSI.VolumeAttributes["secretProviderClass"])
}

func TestTheCSIDriverIsInstalledForTheFirstAppWithASealedSecret(t *testing.T) {
	ctx := context.Background()
	app, _ := sealedApp(t)
	cluster := &geassv1alpha1.GeassCluster{ObjectMeta: metav1.ObjectMeta{Name: "default", Namespace: platform.SystemNamespace}}
	r, c := hostedAddonsReconciler(t, cluster)
	chart := client.ObjectKey{Name: platform.SecretsStoreChartName, Namespace: platform.HelmChartNamespace}

	require.Zero(t, r.reconcileSealedSecrets(ctx, cluster))
	require.Error(t, c.Get(ctx, chart, &helmv1.HelmChart{}), "nothing asks for it yet")

	require.NoError(t, c.Create(ctx, app))
	require.Zero(t, r.reconcileSealedSecrets(ctx, cluster))
	require.NoError(t, c.Get(ctx, chart, &helmv1.HelmChart{}))
}

func TestAnAppWaitsForTheCSIDriverWithoutFailing(t *testing.T) {
	ctx := context.Background()
	app, values := sealedApp(t)
	values.Data["PLAIN"] = []byte("x")
	scheme := runtime.NewScheme()
	require.NoError(t, geassv1alpha1.AddToScheme(scheme))
	require.NoError(t, corev1.AddToScheme(scheme))
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(app, values).WithInterceptorFuncs(interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if _, ok := obj.(*unstructured.Unstructured); ok {
				return &meta.NoKindMatchError{GroupKind: secretProviderClassGVK.GroupKind()}
			}
			return c.Get(ctx, key, obj, opts...)
		},
	}).Build()
	r := &GeassAppReconciler{Client: c, Scheme: scheme}

	require.ErrorIs(t, r.reconcileSecret(ctx, app, "shop-production"), errSecretsDriverPending)
	plain := &corev1.Secret{}
	require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: "shop-production", Name: "web-secret"}, plain), "plain values are stored before the wait")
	require.Len(t, plain.Data, 1)
	require.Contains(t, plain.Data, "PLAIN")
}
