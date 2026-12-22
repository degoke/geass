package controller

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func TestACustomersSecretsAreEncryptedWithAKeyOutsideTheirDatastore(t *testing.T) {
	r := controlPlaneReconciler(t, testControlPlane())
	reconcileControlPlane(t, r, testControlPlane())

	key := controlPlaneSecret(t, r, "cp-encryption")
	config := string(key.Data[controlPlaneEncryptionKey])
	require.Contains(t, config, "secretbox:")
	require.Contains(t, config, "identity: {}", "Secrets written before the key can still be read")

	pod := controlPlaneStatefulSet(t, r).Spec.Template.Spec
	require.Contains(t, pod.Containers[0].Args, controlPlaneEncryptionArg())
	for _, volume := range pod.Volumes {
		if volume.Name == "encryption" {
			require.Equal(t, "cp-encryption", volume.Secret.SecretName, "the key comes from the management cluster, not the data volume")
		}
	}

	reconcileControlPlane(t, r, testControlPlane())
	require.Equal(t, config, string(controlPlaneSecret(t, r, "cp-encryption").Data[controlPlaneEncryptionKey]), "the key never changes")
}

func TestEverySecretOfTheCustomerIsWrittenAgainOnce(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	old := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "db-app", Namespace: "web-dev"}, Data: map[string][]byte{"password": []byte("pw")}}
	updated := 0
	cc := newCustomerCluster(t, scheme, nil, old)
	c := interceptor.NewClient(cc.WithWatch, interceptor.Funcs{
		Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			updated++
			return c.Update(ctx, obj, opts...)
		},
	})
	cp := testControlPlane()

	require.NoError(t, encryptExistingSecrets(context.Background(), c, cp))
	require.Equal(t, 1, updated)
	require.True(t, meta.IsStatusConditionTrue(cp.Status.Conditions, controlPlaneSecretsEncrypted))

	require.NoError(t, encryptExistingSecrets(context.Background(), c, cp))
	require.Equal(t, 1, updated, "done once")
}
