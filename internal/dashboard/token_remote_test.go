package dashboard

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/degoke/geass/pkg/platform"
)

// fakeGeassAuth is geass-auth's key routes for one organization, with its keys in memory.
type fakeGeassAuth struct {
	mu       sync.Mutex
	keys     map[string]remoteKey // the key -> what it is
	verifies int
	creates  []map[string]any
	deleted  []string
}

const (
	fakeOrg        = "OrgAcme"
	fakeCredential = "credential-of-acme"
)

func (f *fakeGeassAuth) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+fakeCredential || r.Header.Get("X-Geass-Organization") != fakeOrg ||
		r.Header.Get("X-Geass-Internal") != "1" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	switch r.URL.Path {
	case "/internal/api-keys/verify":
		f.verifies++
		key, ok := f.keys[body["key"].(string)]
		_ = json.NewEncoder(w).Encode(map[string]any{"valid": ok, "key": key})
	case "/internal/api-keys/list":
		list := []remoteKey{}
		for _, key := range f.keys {
			list = append(list, key)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": list})
	case "/internal/api-keys/create":
		f.creates = append(f.creates, body)
		prefix := map[string]string{"workspace": "gsw_", "project": "gsp_", "deploy-hook": "gsh_"}[body["configId"].(string)]
		raw := make([]byte, 16)
		_, _ = rand.Read(raw)
		secret := prefix + hex.EncodeToString(raw)
		metadata := map[string]string{}
		for k, v := range body["metadata"].(map[string]any) {
			metadata[k] = v.(string)
		}
		now := time.Now()
		key := remoteKey{ID: hex.EncodeToString(raw[:4]), Name: body[pathNameParam].(string), ConfigID: body["configId"].(string), Metadata: metadata, CreatedAt: &now}
		f.keys[secret] = key
		_ = json.NewEncoder(w).Encode(map[string]any{"key": secret, "record": key})
	case "/internal/api-keys/delete":
		for _, id := range body["ids"].([]any) {
			f.deleted = append(f.deleted, id.(string))
			for secret, key := range f.keys {
				if key.ID == id {
					delete(f.keys, secret)
				}
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"deleted": len(body["ids"].([]any))})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func newRemoteTokenFixture(t *testing.T) (tokenFixture, *fakeGeassAuth) {
	t.Helper()
	f := newTokenFixture(t)
	auth := &fakeGeassAuth{keys: map[string]remoteKey{}}
	server := httptest.NewServer(auth)
	t.Cleanup(server.Close)
	f.srv.remoteTokens = &remoteTokens{url: server.URL, organization: fakeOrg, credential: fakeCredential, http: server.Client(), now: time.Now}
	return f, auth
}

func TestAHostedClusterMakesItsKeysInGeassAuth(t *testing.T) {
	f, auth := newRemoteTokenFixture(t)
	token := f.workspaceToken(t, "viewer")
	require.Regexp(t, `^gsw_`, token)
	require.Len(t, auth.creates, 1)
	require.Equal(t, "workspace", auth.creates[0]["configId"])
	require.Equal(t, "admin", auth.creates[0]["actorEmail"], "geass-auth checks the person's role")
	err := f.srv.Client.Get(context.Background(), client.ObjectKey{Name: apiTokensSecretName, Namespace: platform.SystemNamespace}, &corev1.Secret{})
	require.True(t, apierrors.IsNotFound(err), "nothing is kept in the cluster")

	rec := f.asAdmin(t, httptest.NewRequest(http.MethodGet, "/api/tokens", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"name":"ci"`)
	require.NotContains(t, rec.Body.String(), token)
}

func TestAHostedKeyFollowsItsRoleAndIsCheckedOnceInThirtySeconds(t *testing.T) {
	f, auth := newRemoteTokenFixture(t)
	viewer := f.workspaceToken(t, "viewer")
	require.Equal(t, http.StatusOK, f.do(bearer(viewer, http.MethodGet, "/api/bootstrap", nil)).Code)
	require.Equal(t, http.StatusForbidden, f.do(bearer(viewer, http.MethodPost, "/api/apps/api-prod/scale", url.Values{"replicas": {"2"}})).Code)
	require.Equal(t, 1, auth.verifies, "the second request is answered from what geass-auth said")

	require.Equal(t, http.StatusUnauthorized, f.do(bearer("gsw_not-a-key-of-this-organization", http.MethodGet, "/api/bootstrap", nil)).Code)
}

func TestAHostedProjectKeyStaysInItsEnvironment(t *testing.T) {
	f, _ := newRemoteTokenFixture(t)
	token := f.projectToken(t, "production")
	require.Equal(t, http.StatusOK, f.do(bearer(token, http.MethodGet, "/api/apps/api-prod/logs", nil)).Code)
	require.Equal(t, http.StatusNotFound, f.do(bearer(token, http.MethodGet, "/api/apps/api-staging/logs", nil)).Code)
}

func TestARevokedHostedKeyStopsAtOnceOnThisDashboard(t *testing.T) {
	f, auth := newRemoteTokenFixture(t)
	token := f.workspaceToken(t, "admin")
	require.Equal(t, http.StatusOK, f.do(bearer(token, http.MethodGet, "/api/bootstrap", nil)).Code)
	var id string
	for _, key := range auth.keys {
		id = key.ID
	}
	rec := f.asAdmin(t, postForm("/api/tokens/revoke", url.Values{"id": {id}}))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, []string{id}, auth.deleted)
	require.Equal(t, http.StatusUnauthorized, f.do(bearer(token, http.MethodGet, "/api/bootstrap", nil)).Code)
}

func TestAHostedDeployHookWorksOnlyOnItsURL(t *testing.T) {
	f, auth := newRemoteTokenFixture(t)
	hook := f.create(t, url.Values{pathNameParam: {"hook"}, "scope": {"service"}, "project": {testProjectName}, "environment": {"production"}, "app": {"api-prod"}})
	require.Regexp(t, `^gsh_`, hook)
	require.Equal(t, "deploy-hook", auth.creates[0]["configId"])
	record, err := f.srv.authenticateHookToken(context.Background(), hook)
	require.NoError(t, err)
	require.Equal(t, "api-prod", record.App)
	require.Equal(t, http.StatusUnauthorized, f.do(bearer(hook, http.MethodGet, "/api/bootstrap", nil)).Code, "a hook is no API credential")

	rec := f.asAdmin(t, postForm("/api/tokens/create", url.Values{pathNameParam: {"hook2"}, "scope": {"service"}, "project": {testProjectName}, "environment": {"production"}, "app": {"api-prod"}}))
	require.Equal(t, http.StatusBadRequest, rec.Code, "one hook for each service")
}

func TestASignOutDoesNotRevokeAHostedClustersKeys(t *testing.T) {
	f, auth := newRemoteTokenFixture(t)
	f.workspaceToken(t, "admin")
	count, err := f.srv.revokeAPITokensCreatedByID(context.Background(), "sso:anyone")
	require.NoError(t, err)
	require.Zero(t, count)
	require.Empty(t, auth.deleted, "geass-auth deletes a person's keys when they leave the organization")
}

func TestGeassAuthIsDialedDirectly(t *testing.T) {
	t.Setenv(envAuthURL, "http://geass-auth.geass-production.svc:3000")
	t.Setenv(envAuthOrganization, fakeOrg)
	t.Setenv(envAuthCredential, fakeCredential)
	remote := remoteTokensFromEnv()
	require.NotNil(t, remote)
	require.NotSame(t, http.DefaultTransport, remote.http.Transport, "a customer's operator routes the default transport's *.svc names through the customer's cluster")
}

func TestGeassAuthIsReachedOverTLSWithItsCertificate(t *testing.T) {
	auth := &fakeGeassAuth{keys: map[string]remoteKey{}}
	server := httptest.NewTLSServer(auth)
	t.Cleanup(server.Close)
	t.Setenv(envAuthURL, server.URL)
	t.Setenv(envAuthOrganization, fakeOrg)
	t.Setenv(envAuthCredential, fakeCredential)
	list := func() error {
		resp, err := remoteTokensFromEnv().http.Get(server.URL + "/internal/api-keys/list")
		if err == nil {
			_ = resp.Body.Close()
		}
		return err
	}
	t.Setenv(envAuthCA, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})))
	require.NoError(t, list())
	t.Setenv(envAuthCA, "not a certificate")
	require.NotNil(t, remoteTokensFromEnv(), "a bad certificate keeps the cluster on geass-auth")
	require.Error(t, list(), "and every call fails")
}
