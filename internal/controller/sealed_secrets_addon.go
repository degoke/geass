package controller

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/helmchart"
	helmv1 "github.com/degoke/geass/pkg/helmchart/v1"
	"github.com/degoke/geass/pkg/platform"
	"github.com/degoke/geass/pkg/sealed"
	"github.com/degoke/geass/pkg/secretsnode"
)

// +kubebuilder:rbac:groups=secrets-store.csi.x-k8s.io,resources=secretproviderclasses,verbs=get;list;watch;create;update;patch;delete

const sealedSecretsRetry = 30 * time.Second

// reconcileSealedSecrets installs the Secrets Store CSI Driver once a hosted customer's first app has a sealed secret.
func (r *GeassClusterReconciler) reconcileSealedSecrets(ctx context.Context, cluster *geassv1alpha1.GeassCluster) time.Duration {
	if !cluster.DeletionTimestamp.IsZero() {
		return 0
	}
	wanted, err := r.sealedSecretsWanted(ctx)
	if err != nil {
		logf.FromContext(ctx).Error(err, "Failed to check whether sealed secrets are used")
		return sealedSecretsRetry
	}
	if !wanted {
		return 0
	}
	chart := helmv1.HelmChartSpec{
		Chart:           platform.SecretsStoreReleaseChart,
		Repo:            platform.SecretsStoreChartRepo,
		Version:         platform.SecretsStoreChartVersion,
		TargetNamespace: platform.SecretsStoreTargetNS,
		ValuesContent:   "enableSecretRotation: true\nrotationPollInterval: 2m\nsyncSecret:\n  enabled: false\n",
	}
	if err := helmchart.Ensure(ctx, r.Client, platform.SecretsStoreChartName, chart); err != nil {
		logf.FromContext(ctx).Error(err, "Failed to install the Secrets Store CSI Driver")
		return sealedSecretsRetry
	}
	return 0
}

func (r *GeassClusterReconciler) sealedSecretsWanted(ctx context.Context) (bool, error) {
	if hosted, err := hostedControlPlane(ctx, r.Client); err != nil || !hosted {
		return false, err
	}
	var apps geassv1alpha1.GeassAppList
	if err := r.List(ctx, &apps); err != nil {
		return false, err
	}
	for i := range apps.Items {
		if hasSealedSecrets(&apps.Items[i]) {
			return true, nil
		}
	}
	return false, nil
}

func hasSealedSecrets(obj client.Object) bool {
	return obj.GetAnnotations()[platform.SealedSecretsAnnotation] == "true"
}

var secretProviderClassGVK = schema.GroupVersionKind{Group: "secrets-store.csi.x-k8s.io", Version: "v1", Kind: "SecretProviderClass"}

func splitSealed(data map[string]string) (plain, sealedValues map[string]string) {
	plain, sealedValues = map[string]string{}, map[string]string{}
	for key, value := range data {
		if sealed.IsSealed(value) {
			sealedValues[key] = value
		} else {
			plain[key] = value
		}
	}
	return plain, sealedValues
}

// reconcileSecretProviderClass hands the app's sealed values to the CSI driver, which has the server open them.
func (r *GeassAppReconciler) reconcileSecretProviderClass(ctx context.Context, app *geassv1alpha1.GeassApp, wsNS string, values map[string]string) error {
	spc := &unstructured.Unstructured{}
	spc.SetGroupVersionKind(secretProviderClassGVK)
	spc.SetName(app.Name + "-sealed")
	spc.SetNamespace(wsNS)
	if len(values) == 0 {
		err := r.Delete(ctx, spc)
		if meta.IsNoMatchError(err) {
			return nil
		}
		return client.IgnoreNotFound(err)
	}
	objects, err := json.Marshal(values)
	if err != nil {
		return err
	}
	_, err = controllerutil.CreateOrUpdate(ctx, r.Client, spc, func() error {
		applyGeassLabels(spc, app, "GeassApp")
		spc.Object["spec"] = map[string]any{
			"provider":   secretsnode.ProviderName,
			"parameters": map[string]any{secretsnode.ObjectsParameter: string(objects)},
		}
		return nil
	})
	if meta.IsNoMatchError(err) {
		return errSecretsDriverPending
	}
	return err
}

// errSecretsDriverPending is not a failure: the app is deployed, and its pods wait for their secrets.
var errSecretsDriverPending = errors.New("waiting for the Secrets Store CSI Driver to be installed")

func sealedSecretsVolume(app *geassv1alpha1.GeassApp) corev1.Volume {
	return corev1.Volume{Name: "secret", VolumeSource: corev1.VolumeSource{CSI: &corev1.CSIVolumeSource{
		Driver:           "secrets-store.csi.k8s.io",
		ReadOnly:         new(true),
		VolumeAttributes: map[string]string{"secretProviderClass": app.Name + "-sealed"},
	}}}
}
