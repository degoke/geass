package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
	"github.com/degoke/geass/pkg/sealed"
	"github.com/degoke/geass/pkg/secretsnode"
)

func sealedPost(t *testing.T, path string, form url.Values) *http.Request {
	t.Helper()
	req := withOrigin(httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode())))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	return req
}

func TestAHostedDashboardStoresOnlySealedSecrets(t *testing.T) {
	ctx := context.Background()
	project := &geassv1alpha1.GeassProject{ObjectMeta: metav1.ObjectMeta{Name: testProjectName, Namespace: platform.SystemNamespace},
		Spec: geassv1alpha1.GeassProjectSpec{Environments: []string{"dev"}}}
	c := newFakeClient(project)
	srv := &Server{Client: c, Hosted: true}

	rec := httptest.NewRecorder()
	srv.handleSecretsKey(rec, httptest.NewRequest(http.MethodGet, "/api/secrets/key", nil))
	require.Equal(t, http.StatusNotFound, rec.Code)
	require.Contains(t, rec.Body.String(), "Connect a server first")

	key, err := sealed.NewKey()
	require.NoError(t, err)
	require.NoError(t, c.Create(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: secretsnode.Namespace, Name: secretsnode.PublicKeyName},
		Data: map[string]string{secretsnode.KeyPublicKey: sealed.PublicKeyString(key.PublicKey()), secretsnode.KeyFingerprint: "abc"}}))
	rec = httptest.NewRecorder()
	srv.handleSecretsKey(rec, httptest.NewRequest(http.MethodGet, "/api/secrets/key", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), sealed.PublicKeyString(key.PublicKey()))

	create := url.Values{formFieldName: {testAppName}, "project": {testProjectName}, "environment": {"dev"}, "image": {"nginx:alpine"}}
	rec = httptest.NewRecorder()
	srv.handleAppCreate(rec, sealedPost(t, "/apps/create", create).WithContext(ctx))
	require.Less(t, rec.Code, 400, rec.Body.String())

	rec = httptest.NewRecorder()
	srv.handleAppSecretSet(rec, sealedPost(t, "/apps/demo/secrets/set", url.Values{"key": {"API_TOKEN"}, "value": {"plain"}}).WithContext(ctx), testAppName)
	require.Contains(t, rec.Body.String(), errSealInBrowser)

	value, err := sealed.Seal(key.PublicKey(), []byte("s3cret"))
	require.NoError(t, err)
	rec = httptest.NewRecorder()
	srv.handleAppSecretSet(rec, sealedPost(t, "/apps/demo/secrets/set", url.Values{"key": {"API_TOKEN"}, "value": {value}}).WithContext(ctx), testAppName)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	app := &geassv1alpha1.GeassApp{}
	require.NoError(t, c.Get(ctx, client.ObjectKey{Name: testAppName, Namespace: platform.SystemNamespace}, app))
	require.Equal(t, "true", app.Annotations[platform.SealedSecretsAnnotation])
	stored := &corev1.Secret{}
	require.NoError(t, c.Get(ctx, client.ObjectKey{Name: app.Spec.SecretRef.Name, Namespace: platform.SystemNamespace}, stored))
	require.True(t, sealed.IsSealed(string(stored.Data["API_TOKEN"])))
}

func TestTheRecoveryKeyAndARestoreGoThroughTheServersOnly(t *testing.T) {
	ctx := context.Background()
	c := newFakeClient()
	srv := &Server{Client: c, Hosted: true}
	browser, err := sealed.NewKey()
	require.NoError(t, err)
	published := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Namespace: secretsnode.Namespace, Name: secretsnode.PublicKeyName},
		Data:       map[string]string{secretsnode.KeyPublicKey: sealed.PublicKeyString(browser.PublicKey())},
	}
	require.NoError(t, c.Create(ctx, published))

	rec := httptest.NewRecorder()
	srv.handleSecretsRecoveryStart(rec, sealedPost(t, "/secrets/recovery", url.Values{"publicKey": {sealed.PublicKeyString(browser.PublicKey())}}))
	require.Equal(t, http.StatusAccepted, rec.Code)
	var requests corev1.ConfigMapList
	require.NoError(t, c.List(ctx, &requests, client.MatchingLabels{secretsnode.RequestLabel: secretsnode.RequestRecover}))
	require.Len(t, requests.Items, 1)
	id := requests.Items[0].Name

	rec = httptest.NewRecorder()
	srv.handleSecretsRecovery(rec, withAdminSession(t, srv, httptest.NewRequest(http.MethodGet, "/api/secrets/recovery?id="+id, nil)))
	require.Equal(t, http.StatusAccepted, rec.Code)

	request := requests.Items[0]
	request.Data[secretsnode.KeySealedKey] = "gsenc1:answer"
	require.NoError(t, c.Update(ctx, &request))
	rec = httptest.NewRecorder()
	srv.handleSecretsRecovery(rec, withAdminSession(t, srv, httptest.NewRequest(http.MethodGet, "/api/secrets/recovery?id="+id, nil)))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), "gsenc1:answer")

	published.Data[secretsnode.KeyRecovery] = "2026-12-18T17:00:00Z"
	require.NoError(t, c.Update(ctx, published))
	rec = httptest.NewRecorder()
	srv.handleSecretsRecoveryStart(rec, sealedPost(t, "/secrets/recovery", url.Values{"publicKey": {sealed.PublicKeyString(browser.PublicKey())}}))
	require.Equal(t, http.StatusConflict, rec.Code, "the recovery key is given once")

	rec = httptest.NewRecorder()
	srv.handleSecretsKeyRequests(rec, httptest.NewRequest(http.MethodGet, "/api/secrets/key-requests", nil))
	require.Equal(t, http.StatusForbidden, rec.Code, "only administrators")

	require.NoError(t, c.Create(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: secretsnode.Namespace, Name: "geass-secrets-request-srv-9",
		Labels: map[string]string{secretsnode.RequestLabel: secretsnode.RequestNode}},
		Data: map[string]string{secretsnode.KeyNode: "srv-9", secretsnode.KeyPublicKey: "pub"}}))
	rec = httptest.NewRecorder()
	srv.handleSecretsKeyRequests(rec, withAdminSession(t, srv, httptest.NewRequest(http.MethodGet, "/api/secrets/key-requests", nil)))
	require.Contains(t, rec.Body.String(), `"node":"srv-9"`)

	rec = httptest.NewRecorder()
	srv.handleSecretsKeyRequestAnswer(rec, sealedPost(t, sealedRequestPath, url.Values{"id": {"geass-secrets-request-srv-9"}, "sealedKey": {"gsenc1:fromrecovery"}}))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	answered := &corev1.ConfigMap{}
	require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: secretsnode.Namespace, Name: "geass-secrets-request-srv-9"}, answered))
	require.Equal(t, "gsenc1:fromrecovery", answered.Data[secretsnode.KeySealedKey])
}
