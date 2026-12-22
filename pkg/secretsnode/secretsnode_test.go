package secretsnode

import (
	"context"
	"crypto/ecdh"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/degoke/geass/pkg/sealed"
	provider "github.com/degoke/geass/pkg/secretsnode/csiprovider"
)

func TestTheKeyIsMadeOnTheFirstServerAndPassedToTheNextOnly(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "srv-1"}},
		&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "srv-2"}},
	).Build()
	first := &Agent{Client: c, Node: "srv-1", Dir: t.TempDir()}
	second := &Agent{Client: c, Node: "srv-2", Dir: t.TempDir()}

	require.NoError(t, first.ObtainKey(ctx))
	published := &corev1.ConfigMap{}
	require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: PublicKeyName}, published))
	require.Equal(t, sealed.PublicKeyString(first.Key().PublicKey()), published.Data[KeyPublicKey])
	require.NotContains(t, published.Data, "privateKey")

	require.NoError(t, second.ObtainKey(ctx))
	require.Nil(t, second.Key(), "it asks, and waits")
	require.Error(t, second.ObtainKey(ctx), "no answer yet")
	request := &corev1.ConfigMap{}
	require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: "geass-secrets-request-srv-2"}, request))
	require.NotContains(t, request.Data[KeySealedKey], first.Key().Bytes(), "only sealed")

	require.NoError(t, first.AnswerRequests(ctx))
	require.NoError(t, second.ObtainKey(ctx))
	require.Equal(t, first.Key().Bytes(), second.Key().Bytes())
	require.True(t, apierrors.IsNotFound(c.Get(ctx, client.ObjectKeyFromObject(request), &corev1.ConfigMap{})), "the request is removed")

	// A request for a server that is not in the cluster gets no answer.
	require.NoError(t, c.Create(ctx, &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Namespace: Namespace, Name: "geass-secrets-request-intruder", Labels: map[string]string{RequestLabel: RequestNode}},
		Data:       map[string]string{KeyNode: "intruder", KeyPublicKey: published.Data[KeyPublicKey]},
	}))
	require.NoError(t, first.AnswerRequests(ctx))
	intruder := &corev1.ConfigMap{}
	require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: "geass-secrets-request-intruder"}, intruder))
	require.Empty(t, intruder.Data[KeySealedKey])

	// The recovery key is given once.
	browser, err := sealed.NewKey()
	require.NoError(t, err)
	for _, name := range []string{"recovery-1", "recovery-2"} {
		require.NoError(t, c.Create(ctx, &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Namespace: Namespace, Name: name, Labels: map[string]string{RequestLabel: RequestRecover}},
			Data:       map[string]string{KeyPublicKey: sealed.PublicKeyString(browser.PublicKey())},
		}))
		require.NoError(t, first.AnswerRequests(ctx))
		require.NoError(t, second.AnswerRequests(ctx))
	}
	answered := 0
	for _, name := range []string{"recovery-1", "recovery-2"} {
		cm := &corev1.ConfigMap{}
		require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: name}, cm))
		if cm.Data[KeySealedKey] != "" {
			answered++
			raw, err := sealed.Open(browser, cm.Data[KeySealedKey])
			require.NoError(t, err)
			require.Equal(t, first.Key().Bytes(), raw)
		}
	}
	require.Equal(t, 1, answered)

	// Every server keeps that it was given, even if the control plane's record of it is cleared.
	require.FileExists(t, filepath.Join(first.Dir, recoveryFile))
	require.FileExists(t, filepath.Join(second.Dir, recoveryFile))
	require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: PublicKeyName}, published))
	delete(published.Data, KeyRecovery)
	require.NoError(t, c.Update(ctx, published))
	require.NoError(t, c.Create(ctx, &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Namespace: Namespace, Name: "recovery-3", Labels: map[string]string{RequestLabel: RequestRecover}},
		Data:       map[string]string{KeyPublicKey: sealed.PublicKeyString(browser.PublicKey())},
	}))
	require.NoError(t, first.AnswerRequests(ctx))
	require.NoError(t, second.AnswerRequests(ctx))
	third := &corev1.ConfigMap{}
	require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: "recovery-3"}, third))
	require.Empty(t, third.Data[KeySealedKey])
}

func TestAPodGetsItsSecretsAsFilesOpenedOnTheServer(t *testing.T) {
	key, err := sealed.NewKey()
	require.NoError(t, err)
	value, err := sealed.Seal(key.PublicKey(), []byte("postgres://u:p@db/app"))
	require.NoError(t, err)
	objects, _ := json.Marshal(map[string]string{"DATABASE_URL": value})
	attributes, _ := json.Marshal(map[string]string{ObjectsParameter: string(objects), "csi.storage.k8s.io/pod.name": "web-1"})

	p := &Provider{Key: func() *ecdh.PrivateKey { return key }}
	got, err := p.Mount(context.Background(), &provider.MountRequest{Attributes: string(attributes), Permission: "420"})
	require.NoError(t, err)
	require.Len(t, got.Files, 1)
	require.Equal(t, "DATABASE_URL", got.Files[0].Path)
	require.Equal(t, "postgres://u:p@db/app", string(got.Files[0].Contents))
	require.Equal(t, int32(420), got.Files[0].Mode)

	bad, _ := json.Marshal(map[string]string{"../etc/passwd": value})
	attributes, _ = json.Marshal(map[string]string{ObjectsParameter: string(bad)})
	_, err = p.Mount(context.Background(), &provider.MountRequest{Attributes: string(attributes)})
	require.Error(t, err)

	_, err = (&Provider{Key: func() *ecdh.PrivateKey { return nil }}).Mount(context.Background(), &provider.MountRequest{Attributes: "{}"})
	require.ErrorContains(t, err, "does not have the secrets key yet")
}
