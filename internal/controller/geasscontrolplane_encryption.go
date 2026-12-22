package controller

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
)

const (
	controlPlaneEncryptionKey   = "config.yaml"
	controlPlaneEncryptionMount = "/etc/geass/encryption"
	// controlPlaneSecretsEncrypted is the condition that every Secret in the customer's cluster has been written with
	// the key.
	controlPlaneSecretsEncrypted = "SecretsEncrypted"
)

func controlPlaneEncryptionName(cp *geassv1alpha1.GeassControlPlane) string {
	return cp.Name + "-encryption"
}

func controlPlaneEncryptionArg() string {
	return "--kube-apiserver-arg=encryption-provider-config=" + controlPlaneEncryptionMount + "/" + controlPlaneEncryptionKey
}

// encryptionConfig encrypts Secrets with secretbox and still reads the ones written before the key.
func encryptionConfig(key []byte) string {
	return `apiVersion: apiserver.config.k8s.io/v1
kind: EncryptionConfiguration
resources:
  - resources: ["secrets"]
    providers:
      - secretbox:
          keys:
            - name: key1
              secret: ` + base64.StdEncoding.EncodeToString(key) + `
      - identity: {}
`
}

// ensureEncryptionConfig makes the key that encrypts the customer's Secrets in their datastore. The key is a Secret of
// the management cluster: it is not on the datastore's volume and not in the datastore's backups. It is never changed,
// because Secrets written with it could not be read without it.
func (r *GeassControlPlaneReconciler) ensureEncryptionConfig(ctx context.Context, cp *geassv1alpha1.GeassControlPlane) error {
	secret := &corev1.Secret{}
	err := r.Get(ctx, client.ObjectKey{Namespace: cp.Namespace, Name: controlPlaneEncryptionName(cp)}, secret)
	if err == nil {
		if len(secret.Data[controlPlaneEncryptionKey]) == 0 {
			return errors.New("the Secrets encryption key is empty: restore it from a backup of the management cluster")
		}
		return nil
	}
	if !apierrors.IsNotFound(err) {
		return err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	secret = &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: controlPlaneEncryptionName(cp), Namespace: cp.Namespace, Labels: controlPlaneLabels(cp)},
		Data:       map[string][]byte{controlPlaneEncryptionKey: []byte(encryptionConfig(key))},
	}
	if err := controllerutil.SetControllerReference(cp, secret, r.Scheme); err != nil {
		return err
	}
	return r.Create(ctx, secret)
}

func withEncryptionConfig(spec *corev1.PodSpec, cp *geassv1alpha1.GeassControlPlane) {
	spec.Volumes = append(spec.Volumes, corev1.Volume{Name: "encryption", VolumeSource: corev1.VolumeSource{
		Secret: &corev1.SecretVolumeSource{SecretName: controlPlaneEncryptionName(cp)}}})
	k3s := &spec.Containers[0]
	k3s.Args = append(k3s.Args, controlPlaneEncryptionArg())
	k3s.VolumeMounts = append(k3s.VolumeMounts, corev1.VolumeMount{Name: "encryption", MountPath: controlPlaneEncryptionMount, ReadOnly: true})
}

// encryptExistingSecrets writes every Secret of the customer's cluster again, once, so that those written before the
// key are stored encrypted too. The API server writes a Secret it read without the key even when nothing changed.
func encryptExistingSecrets(ctx context.Context, c client.Client, cp *geassv1alpha1.GeassControlPlane) error {
	if meta.IsStatusConditionTrue(cp.Status.Conditions, controlPlaneSecretsEncrypted) {
		return nil
	}
	var secrets corev1.SecretList
	if err := c.List(ctx, &secrets); err != nil {
		return fmt.Errorf("list the customer's Secrets: %w", err)
	}
	var failed []error
	for i := range secrets.Items {
		if err := c.Update(ctx, &secrets.Items[i]); err != nil && !apierrors.IsNotFound(err) {
			failed = append(failed, err)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("encrypt the customer's Secrets: %w", errors.Join(failed...))
	}
	meta.SetStatusCondition(&cp.Status.Conditions, metav1.Condition{
		Type: controlPlaneSecretsEncrypted, Status: metav1.ConditionTrue, Reason: "Rewritten",
		Message: fmt.Sprintf("%d Secrets are stored encrypted", len(secrets.Items)), ObservedGeneration: cp.Generation,
	})
	logf.FromContext(ctx).Info("Encrypted the customer's Secrets", "secrets", len(secrets.Items))
	return nil
}
