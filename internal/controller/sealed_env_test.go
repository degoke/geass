package controller

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
	"github.com/degoke/geass/pkg/secretsnode"
)

func sealedEnvReconciler(t *testing.T, start ImageStartReader) *GeassAppReconciler {
	scheme := runtime.NewScheme()
	require.NoError(t, geassv1alpha1.AddToScheme(scheme))
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, appsv1.AddToScheme(scheme))
	agent := &appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Name: secretsNodeName, Namespace: platform.SystemNamespace},
		Spec: appsv1.DaemonSetSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{
			Containers: []corev1.Container{{Name: "agent", Image: "ghcr.io/degoke/geass-secrets:v1"}}}}}}
	pull := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "web-registry-pull", Namespace: "shop-production"},
		Data: map[string][]byte{corev1.DockerConfigJsonKey: []byte(`{"auths":{"registry.example.com":{"username":"bot","password":"pw"}}}`)}}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(agent, pull).Build()
	return &GeassAppReconciler{Client: c, Scheme: scheme, ImageStart: start}
}

func TestSealedSecretsAreSetAsVariablesBeforeTheImageStarts(t *testing.T) {
	var gotConfig []byte
	r := sealedEnvReconciler(t, func(_ context.Context, image string, dockerConfig []byte) (ImageStart, error) {
		require.Equal(t, "registry.example.com/web:1", image)
		gotConfig = dockerConfig
		return ImageStart{Entrypoint: []string{"/docker-entrypoint.sh"}, Cmd: []string{"nginx", "-g", "daemon off;"}}, nil
	})
	spec := corev1.PodSpec{
		Containers:       []corev1.Container{{Name: appContainerName, Image: "registry.example.com/web:1"}},
		ImagePullSecrets: []corev1.LocalObjectReference{{Name: "web-registry-pull"}},
	}
	app := &geassv1alpha1.GeassApp{ObjectMeta: metav1.ObjectMeta{Name: "web"}}

	require.NoError(t, r.loadSealedSecretsIntoEnv(context.Background(), app, "shop-production", &spec))

	require.Contains(t, string(gotConfig), "registry.example.com", "the image is read with the service's own login")
	container := spec.Containers[0]
	require.Equal(t, []string{secretsnode.ExecBinary, "exec", "--", "/docker-entrypoint.sh"}, container.Command)
	require.Equal(t, []string{"nginx", "-g", "daemon off;"}, container.Args)
	require.Len(t, spec.InitContainers, 1)
	require.Equal(t, "ghcr.io/degoke/geass-secrets:v1", spec.InitContainers[0].Image)
	require.Equal(t, []string{"/geass-secrets", "install-exec", secretsnode.ExecDir}, spec.InitContainers[0].Command)
}

func TestASetCommandIsKeptAndTheImageIsNotRead(t *testing.T) {
	r := sealedEnvReconciler(t, func(context.Context, string, []byte) (ImageStart, error) {
		return ImageStart{}, errors.New("must not be called")
	})
	spec := corev1.PodSpec{Containers: []corev1.Container{{Name: appContainerName, Image: "web:1",
		Command: []string{"node"}, Args: []string{"server.js"}}}}

	require.NoError(t, r.loadSealedSecretsIntoEnv(context.Background(), &geassv1alpha1.GeassApp{}, "shop-production", &spec))

	require.Equal(t, []string{secretsnode.ExecBinary, "exec", "--", "node"}, spec.Containers[0].Command)
	require.Equal(t, []string{"server.js"}, spec.Containers[0].Args)
}

func TestAnUnreadableImageSaysHowToSkipTheRead(t *testing.T) {
	r := sealedEnvReconciler(t, func(context.Context, string, []byte) (ImageStart, error) {
		return ImageStart{}, errors.New("unauthorized")
	})
	spec := corev1.PodSpec{Containers: []corev1.Container{{Name: appContainerName, Image: "web:1"}}}

	err := r.loadSealedSecretsIntoEnv(context.Background(), &geassv1alpha1.GeassApp{}, "shop-production", &spec)

	require.ErrorContains(t, err, "set Command under Settings")
	require.Empty(t, spec.InitContainers)
}

func TestRegistryAuthMatchesDockerHub(t *testing.T) {
	auth, err := registryAuth([]byte(`{"auths":{"https://index.docker.io/v1/":{"username":"u","password":"p"}}}`), "index.docker.io")
	require.NoError(t, err)
	config, err := auth.Authorization()
	require.NoError(t, err)
	require.Equal(t, "u", config.Username)
}
