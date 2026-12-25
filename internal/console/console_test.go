package console

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/internal/controller"
	"github.com/degoke/geass/pkg/frontdoor"
)

const (
	testHost = "console.app.example.com"
	testOrg  = "OrgAcme123"
	ns       = "geass-customers"
)

// fakeAuth is geass-auth: the cookie "session=<role>" is a signed-in person of testOrg with that role, "session=none" a
// person with no organization.
type fakeAuth struct {
	clients int
	proxied string
	// proxiedHeaders are the headers of the last request the proxy forwarded.
	proxiedHeaders http.Header
	// sessionIP is the X-Forwarded-For of the last session lookup.
	sessionIP string
	// deletedOrganization is the body of the last organization delete.
	deletedOrganization map[string]string
}

func (f *fakeAuth) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	role := ""
	if c, err := r.Cookie("session"); err == nil {
		role = c.Value
	}
	switch r.URL.Path {
	case "/auth/api/get-session":
		f.sessionIP = r.Header.Get("X-Forwarded-For")
		if role == "" {
			_, _ = io.WriteString(w, "null")
			return
		}
		org := testOrg
		if role == "none" || f.deletedOrganization != nil {
			org = ""
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"user": map[string]string{"id": "u-ada", "email": "ada@acme.dev"},
			"session": map[string]any{"activeOrganizationId": org}})
	case "/auth/api/organization/get-full-organization":
		_ = json.NewEncoder(w).Encode(map[string]string{"id": testOrg, "name": "Acme"})
	case "/internal/organizations/delete":
		if r.Header.Get("Authorization") != "Bearer internal-token" || r.Header.Get("X-Session-Cookie") != "session=owner" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&f.deletedOrganization)
		_, _ = io.WriteString(w, `{"deleted":true}`)
	case "/auth/api/organization/get-active-member":
		if role == "removed" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"role": role})
	case "/auth/api/oauth2/userinfo":
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !strings.HasPrefix(token, "at-") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"sub": "u-" + token, "email": "bob@acme.dev"})
	case "/internal/members/role":
		if !f.internal(r) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		role := strings.TrimPrefix(body["userId"], "u-at-")
		if body["organizationId"] != testOrg && body["organizationId"] != "" || role == "none" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"organizationId": testOrg, "role": role})
	case "/internal/api-keys/organization":
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if !f.internal(r) || body["key"] != "gsw_good" && body["key"] != "gsh_hook" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"organizationId": testOrg})
	case "/internal/organizations/slug":
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if !f.internal(r) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"slug": map[string]string{testOrg: "Acme Labs!"}[body["organizationId"]]})
	case "/internal/cli-client":
		if !f.internal(r) || (f.clients == 0 && r.Header.Get("X-Session-Cookie") == "") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		f.clients++
		_ = json.NewEncoder(w).Encode(map[string]string{"clientId": "cli-1"})
	default:
		f.proxied = r.URL.Path
		f.proxiedHeaders = r.Header.Clone()
		_, _ = io.WriteString(w, "auth page")
	}
}

func (f *fakeAuth) internal(r *http.Request) bool {
	return r.Header.Get("Authorization") == "Bearer internal-token" && r.Header.Get("X-Geass-Internal") == "1"
}

// fakeDashboard is a customer's dashboard: it keeps the last request it got.
type fakeDashboard struct {
	controlPlane string
	path         string
	headers      http.Header
}

type fixture struct {
	t         *testing.T
	console   *Console
	auth      *fakeAuth
	handler   http.Handler
	now       time.Time
	dashboard *fakeDashboard
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, geassv1alpha1.AddToScheme(scheme))
	auth := &fakeAuth{}
	server := httptest.NewTLSServer(auth)
	t.Cleanup(server.Close)
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}))
	f := &fixture{t: t, auth: auth, now: time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC), dashboard: &fakeDashboard{}}
	dash := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.dashboard.path, f.dashboard.headers = r.URL.Path, r.Header.Clone()
		_, _ = io.WriteString(w, "dashboard")
	}))
	t.Cleanup(dash.Close)
	f.console = &Console{
		Client: fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&geassv1alpha1.GeassControlPlane{}).Build(),
		Config: Config{Host: testHost, Domain: "app.example.com", Address: "203.0.113.9", Namespace: ns,
			AuthURL: server.URL, AuthCA: ca, AuthToken: "internal-token"},
		Now: func() time.Time { return f.now },
		DashboardURL: func(cp string) string {
			f.dashboard.controlPlane = cp
			return dash.URL
		},
		UI: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "the app") }),
	}
	h, err := f.console.Handler()
	require.NoError(t, err)
	f.handler = h
	return f
}

func (f *fixture) do(method, target, role string, origin bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	if role != "" {
		req.AddCookie(&http.Cookie{Name: "session", Value: role})
	}
	if origin {
		req.Header.Set("Origin", "https://"+testHost)
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

var commandToken = regexp.MustCompile(`/join/(gjt_[A-Za-z0-9]+)`)

func (f *fixture) joinToken() string {
	rec := f.do(http.MethodPost, "/console/join-tokens", "owner", true)
	require.Equal(f.t, http.StatusOK, rec.Code)
	m := commandToken.FindStringSubmatch(rec.Body.String())
	require.NotNil(f.t, m, "the answer has the command")
	return m[1]
}

func (f *fixture) request(method, target string, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

func (f *fixture) markReady() {
	ctx := context.Background()
	cp := &geassv1alpha1.GeassControlPlane{}
	require.NoError(f.t, f.console.Client.Get(ctx, client.ObjectKey{Namespace: ns, Name: ControlPlaneName(testOrg)}, cp))
	cp.Status.Version = "v1.36.5+k3s1"
	cp.Status.Conditions = []metav1.Condition{{Type: "Ready", Status: metav1.ConditionTrue, Reason: "Running", LastTransitionTime: metav1.Now()}}
	require.NoError(f.t, f.console.Client.Status().Update(ctx, cp))
	require.NoError(f.t, f.console.Client.Create(ctx, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: cp.Name + "-token", Namespace: ns},
		Data:       map[string][]byte{"token": []byte("K10abc::node:pw"), "url": []byte("https://" + cp.Spec.APIHost + ":443")},
	}))
}

func TestAPersonWhoIsNotSignedInIsSentToSignIn(t *testing.T) {
	f := newFixture(t)
	rec := f.do(http.MethodGet, "/projects", "", false)
	require.Equal(t, http.StatusSeeOther, rec.Code)
	require.Equal(t, "/auth/sign-in?next=%2Fprojects", rec.Header().Get("Location"))
	require.Equal(t, "the app", f.do(http.MethodGet, "/projects", "member", false).Body.String())
	require.Equal(t, http.StatusUnauthorized, f.do(http.MethodGet, "/api/bootstrap", "", false).Code)
}

func TestMeSaysWhereThePersonIs(t *testing.T) {
	f := newFixture(t)
	var me map[string]any
	require.NoError(t, json.Unmarshal(f.do(http.MethodGet, "/console/me", "owner", false).Body.Bytes(), &me))
	require.Equal(t, map[string]any{"email": "ada@acme.dev", "organization": testOrg, "role": "owner", "cluster": "none", "canConnect": true}, me)
	require.NoError(t, json.Unmarshal(f.do(http.MethodGet, "/console/me", "none", false).Body.Bytes(), &me))
	require.Equal(t, "", me["organization"])
	require.Equal(t, 1, f.auth.clients, "the first person signed in makes the command line's client")
}

func TestOnlyOwnersAndAdminsGetAJoinCommand(t *testing.T) {
	f := newFixture(t)
	f.joinToken()
	require.Equal(t, http.StatusForbidden, f.do(http.MethodPost, "/console/join-tokens", "member", true).Code)
	require.Equal(t, http.StatusForbidden, f.do(http.MethodPost, "/console/join-tokens", "owner", false).Code, "a post from another site is refused")
}

func TestAnOwnerStartsTheClusterBeforeAnyServerSoGeassCanCreateOne(t *testing.T) {
	f := newFixture(t)
	require.Equal(t, http.StatusForbidden, f.do(http.MethodPost, "/console/cluster", "member", true).Code)
	require.Equal(t, http.StatusForbidden, f.do(http.MethodPost, "/console/cluster", "owner", false).Code, "a post from another site is refused")

	rec := f.do(http.MethodPost, "/console/cluster", "owner", true)
	require.Equal(t, http.StatusOK, rec.Code)
	require.JSONEq(t, `{"cluster":"starting"}`, rec.Body.String())
	cp, err := f.console.controlPlane(context.Background(), testOrg)
	require.NoError(t, err)
	require.NotNil(t, cp)
	auth := &corev1.Secret{}
	require.NoError(t, f.console.Client.Get(context.Background(), client.ObjectKey{Namespace: ns, Name: controller.CustomerAuthSecretName(cp.Name)}, auth), "the operator can reach geass-auth to assume the AWS role")

	f.markReady()
	require.JSONEq(t, `{"cluster":"ready"}`, f.do(http.MethodPost, "/console/cluster", "owner", true).Body.String(), "a second call changes nothing")
}

func TestTheFirstJoinMakesTheControlPlaneAndWaitsForIt(t *testing.T) {
	f := newFixture(t)
	token := f.joinToken()

	waiting := f.do(http.MethodGet, "/join/"+token, "", false).Body.String()
	require.Contains(t, waiting, "the cluster is starting")
	require.Contains(t, waiting, "https://"+testHost+"/join/"+token+"?try=1")

	cp := &geassv1alpha1.GeassControlPlane{}
	require.NoError(t, f.console.Client.Get(context.Background(), client.ObjectKey{Namespace: ns, Name: ControlPlaneName(testOrg)}, cp))
	require.Equal(t, testOrg, cp.Labels[LabelOrganization])
	require.Equal(t, cp.Name+"-api.app.example.com", cp.Spec.APIHost)
	require.Equal(t, "203.0.113.9", cp.Spec.Address)
	require.Equal(t, geassv1alpha1.ServerNetworkWireGuard, cp.Spec.ServerNetwork)
	require.Equal(t, testHost, cp.Spec.Dashboard.Host, "the dashboard is behind the console")
}

func TestTheJoinScriptIsServedOnceTheClusterRuns(t *testing.T) {
	f := newFixture(t)
	token := f.joinToken()
	f.do(http.MethodGet, "/join/"+token, "", false)
	f.markReady()

	script := f.do(http.MethodGet, "/join/"+token, "", false).Body.String()
	require.Contains(t, script, "INSTALL_K3S_VERSION='v1.36.5+k3s1'")
	require.Contains(t, script, "exec='agent --disable-apiserver-lb --node-external-ip=192.0.2.1'")
	require.Contains(t, script, "ufw allow 51820/udp")
	require.Contains(t, script, "K3S_TOKEN='K10abc::node:pw'")
	require.Contains(t, script, "-api.app.example.com:443'")

	again := f.do(http.MethodGet, "/join/"+token, "", false).Body.String()
	require.Contains(t, again, "expired or was used")
	require.Contains(t, again, "exit 1")

	require.Contains(t, f.do(http.MethodGet, "/console/me", "member", false).Body.String(), `"cluster":"ready"`)
}

func TestTheJoinScriptAdvertisesTheAddressTheRequestCameFrom(t *testing.T) {
	require.Contains(t, joinScript("v1", "u", "t", true, "198.51.100.4"), "exec='agent --disable-apiserver-lb --node-external-ip=198.51.100.4'")
	for _, address := range []string{"10.0.0.4", "2001:db8::1", "", "x'; reboot"} {
		require.Contains(t, joinScript("v1", "u", "t", true, address), "exec='agent --disable-apiserver-lb'", address)
	}
	old := joinScript("v1", "u", "t", false, "198.51.100.4")
	require.NotContains(t, old, "external-ip")
	require.NotContains(t, old, "51820", "a control plane without the network keeps the old command")
	require.NoError(t, exec.Command("sh", "-n", "-c", joinScript("v1", "u", "t", true, "198.51.100.4")).Run(), "the script parses")
}

func TestAPausedOrganizationIsToldSoAndAddsNoServers(t *testing.T) {
	f := newFixture(t)
	token := f.joinToken()
	f.do(http.MethodPost, "/console/cluster", "owner", true)
	f.markReady()
	cp, err := f.console.controlPlane(context.Background(), testOrg)
	require.NoError(t, err)
	cp.Spec.Paused = true
	require.NoError(t, f.console.Client.Update(context.Background(), cp))

	require.Contains(t, f.do(http.MethodGet, "/console/me", "owner", false).Body.String(), `"cluster":"paused"`)
	for _, call := range []struct{ method, path string }{{http.MethodGet, "/api/bootstrap"}, {http.MethodPost, "/console/join-tokens"}} {
		rec := f.do(call.method, call.path, "owner", true)
		require.Equal(t, http.StatusConflict, rec.Code, call.path)
		require.Contains(t, rec.Body.String(), "the organization is paused")
	}
	script := f.do(http.MethodGet, "/join/"+token, "", false).Body.String()
	require.Contains(t, script, "the organization is paused")
	require.Contains(t, script, "exit 1", "it does not wait for a cluster that does not start")
}

func TestAnExpiredOrUnknownTokenGetsAScriptThatFails(t *testing.T) {
	f := newFixture(t)
	token := f.joinToken()
	f.now = f.now.Add(tokenTTL + time.Minute)
	require.Contains(t, f.do(http.MethodGet, "/join/"+token, "", false).Body.String(), "expired")
	require.Contains(t, f.do(http.MethodGet, "/join/gjt_nope", "", false).Body.String(), "not valid")
	require.Contains(t, f.do(http.MethodGet, "/join/nope", "", false).Body.String(), "not valid")

	cp := &geassv1alpha1.GeassControlPlane{}
	err := f.console.Client.Get(context.Background(), client.ObjectKey{Namespace: ns, Name: ControlPlaneName(testOrg)}, cp)
	require.True(t, apierrors.IsNotFound(err), "no control plane for a token that does not work")
}

func TestAuthPagesGoToGeassAuthButItsInternalAPIDoesNot(t *testing.T) {
	f := newFixture(t)
	require.Equal(t, "auth page", f.do(http.MethodGet, "/auth/sign-up", "", false).Body.String())
	require.Equal(t, "/auth/sign-up", f.auth.proxied)
	require.Equal(t, http.StatusNotFound, f.do(http.MethodPost, "/internal/cli-client", "", false).Code)
}

func TestTheControlPlaneNameIsAHostLabel(t *testing.T) {
	name := ControlPlaneName("AbC_xyz-ORG")
	require.Regexp(t, `^c-[0-9a-f]{20}$`, name)
	require.Equal(t, name, ControlPlaneName("AbC_xyz-ORG"))
	require.NotEqual(t, name, ControlPlaneName("abc_xyz-org"))
	_, err := url.Parse("https://" + name + ".app.example.com")
	require.NoError(t, err)
	require.False(t, strings.ContainsAny(name, "ABCDEFGHIJKLMNOPQRSTUVWXYZ_"))
}

func TestUsedAndLongExpiredTokensAreDeleted(t *testing.T) {
	f := newFixture(t)
	used := f.joinToken()
	f.do(http.MethodGet, "/join/"+used, "", false)
	f.markReady()
	f.do(http.MethodGet, "/join/"+used, "", false)
	fresh := f.joinToken()

	exists := func(token string) bool {
		err := f.console.Client.Get(context.Background(), client.ObjectKey{Namespace: ns, Name: tokenSecretName(token)}, &corev1.Secret{})
		return err == nil
	}
	require.NoError(t, deleteOldTokens(context.Background(), f.console.Client, ns, f.now))
	require.False(t, exists(used), "a used token goes")
	require.True(t, exists(fresh), "an unused token stays while it can work")

	require.NoError(t, deleteOldTokens(context.Background(), f.console.Client, ns, f.now.Add(tokenTTL+24*time.Hour+time.Minute)))
	require.False(t, exists(fresh), "and a day after it expired")
}

func TestTheProxyPassesTheVisitorsAddressAndDropsInternalHeaders(t *testing.T) {
	f := newFixture(t)
	req := httptest.NewRequest(http.MethodGet, "/auth/sign-in", nil)
	req.Header.Set("X-Forwarded-For", "198.51.100.7")
	req.Header.Set("X-Geass-Internal", "1")
	req.Header.Set("X-Session-Cookie", "session=owner")
	f.handler.ServeHTTP(httptest.NewRecorder(), req)
	require.Equal(t, "198.51.100.7", f.auth.proxiedHeaders.Get("X-Forwarded-For"), "one address, which geass-auth trusts")
	require.Empty(t, f.auth.proxiedHeaders.Get("X-Geass-Internal"))
	require.Empty(t, f.auth.proxiedHeaders.Get("X-Session-Cookie"))

	page := httptest.NewRequest(http.MethodGet, "/", nil)
	page.AddCookie(&http.Cookie{Name: "session", Value: "owner"})
	page.Header.Set("X-Forwarded-For", "198.51.100.8")
	f.handler.ServeHTTP(httptest.NewRecorder(), page)
	require.Equal(t, "198.51.100.8", f.auth.sessionIP, "the console's own lookups count against the visitor")
}

func TestEncodedPathsAreNotForwarded(t *testing.T) {
	f := newFixture(t)
	for _, path := range []string{"/auth/%2e%2e/internal/clients", "/auth/.%2E/internal/clients", "/auth/..%5cinternal/clients", "/auth/a%2Fb"} {
		rec := f.do(http.MethodPost, path, "", false)
		require.Equal(t, http.StatusBadRequest, rec.Code, path)
	}
	require.Empty(t, f.auth.proxied, "none reached geass-auth")
}

func TestAControlPlaneOfAnotherOrganizationIsNotUsed(t *testing.T) {
	f := newFixture(t)
	require.NoError(t, f.console.Client.Create(context.Background(), &geassv1alpha1.GeassControlPlane{
		ObjectMeta: metav1.ObjectMeta{Name: ControlPlaneName(testOrg), Namespace: ns, Labels: map[string]string{LabelOrganization: "SomeoneElse"}},
	}))
	_, err := f.console.controlPlane(context.Background(), testOrg)
	require.ErrorContains(t, err, "another organization")
}

func TestNewClustersStopAtTheLimits(t *testing.T) {
	f := newFixture(t)
	f.console.Config.MaxNewPerHour = 1
	for i := range 1 {
		require.NoError(t, f.console.Client.Create(context.Background(), &geassv1alpha1.GeassControlPlane{
			ObjectMeta: metav1.ObjectMeta{Name: "c-other" + string(rune('a'+i)), Namespace: ns, CreationTimestamp: metav1.NewTime(f.now)},
		}))
	}
	token := f.joinToken()
	script := f.do(http.MethodGet, "/join/"+token, "", false).Body.String()
	require.Contains(t, script, "takes no new clusters")
	require.Contains(t, script, "exit 1")
	cp, err := f.console.controlPlane(context.Background(), testOrg)
	require.NoError(t, err)
	require.Nil(t, cp)

	f.now = f.now.Add(2 * time.Hour)
	f.console.Config.MaxControlPlanes = 1
	again := f.joinToken()
	require.Contains(t, f.do(http.MethodGet, "/join/"+again, "", false).Body.String(), "takes no new clusters", "the total limit too")
}

func TestAnOrganizationHasAtMostTenUnusedJoinCommands(t *testing.T) {
	f := newFixture(t)
	for range maxOpenTokens {
		f.joinToken()
	}
	require.Equal(t, http.StatusTooManyRequests, f.do(http.MethodPost, "/console/join-tokens", "owner", true).Code)
}

func TestTheOrganizationsOperatorGetsItsKeys(t *testing.T) {
	f := newFixture(t)
	f.do(http.MethodGet, "/join/"+f.joinToken(), "", false)
	secret := &corev1.Secret{}
	require.NoError(t, f.console.Client.Get(context.Background(), client.ObjectKey{Namespace: ns, Name: ControlPlaneName(testOrg) + "-geass-auth"}, secret))
	require.Equal(t, testOrg, string(secret.Data[EnvAuthOrganization]))
	require.Equal(t, f.console.Config.AuthURL, string(secret.Data[EnvAuthURL]))
	require.Equal(t, f.console.Config.AuthCA, string(secret.Data[EnvAuthCA]))
	require.Equal(t, KeyCredential("internal-token", testOrg), string(secret.Data[EnvAuthCredential]))
	require.Equal(t, frontdoor.Key("internal-token", testOrg), string(secret.Data[frontdoor.EnvKey]))
	require.NotEqual(t, KeyCredential("internal-token", testOrg), KeyCredential("internal-token", "OtherOrg"))
}

func (f *fixture) runningCluster() {
	f.do(http.MethodGet, "/join/"+f.joinToken(), "", false)
	f.markReady()
}

func TestAPIRequestsGoToTheOrganizationsDashboardWithASignedToken(t *testing.T) {
	f := newFixture(t)
	require.Equal(t, http.StatusConflict, f.do(http.MethodGet, "/api/bootstrap", "member", false).Code, "no cluster yet")
	f.runningCluster()

	req := httptest.NewRequest(http.MethodGet, "/api/bootstrap", nil)
	req.AddCookie(&http.Cookie{Name: "session", Value: "member"})
	req.Header.Set(frontdoor.Header, "forged")
	req.Header.Set(OrganizationHeader, "OtherOrg")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "dashboard", rec.Body.String())
	require.Equal(t, ControlPlaneName(testOrg), f.dashboard.controlPlane, "the session's organization, whatever a header says")
	require.Empty(t, f.dashboard.headers.Get("Cookie"), "the session cookie stays with the console")
	require.Empty(t, f.dashboard.headers.Get(OrganizationHeader))
	claims, err := frontdoor.Verify(frontdoor.Key("internal-token", testOrg), testOrg, f.dashboard.headers.Get(frontdoor.Header), f.now)
	require.NoError(t, err)
	require.Equal(t, "member", claims.Role)
	require.Equal(t, "ada@acme.dev", claims.Email)

	require.Equal(t, http.StatusForbidden, f.do(http.MethodGet, "/api/bootstrap", "removed", false).Code, "a person removed from the organization")
	require.Equal(t, http.StatusForbidden, f.do(http.MethodGet, "/api/bootstrap", "none", false).Code)
}

func TestTheCommandLineAndAPIKeysReachTheirOrganization(t *testing.T) {
	f := newFixture(t)
	f.runningCluster()

	rec := f.request(http.MethodGet, "/api/v1/projects", map[string]string{"Authorization": "Bearer at-admin", OrganizationHeader: testOrg})
	require.Equal(t, http.StatusOK, rec.Code)
	require.Empty(t, f.dashboard.headers.Get("Authorization"), "the access token stays with the console")
	claims, err := frontdoor.Verify(frontdoor.Key("internal-token", testOrg), testOrg, f.dashboard.headers.Get(frontdoor.Header), f.now)
	require.NoError(t, err)
	require.Equal(t, "admin", claims.Role)
	require.Equal(t, "u-at-admin", claims.UserID)
	require.Equal(t, frontdoor.ViaToken, claims.Via, "the audit log tells the command line from a browser")

	require.Equal(t, http.StatusForbidden, f.request(http.MethodGet, "/api/v1/projects", map[string]string{"Authorization": "Bearer at-none", OrganizationHeader: testOrg}).Code, "not a member")
	require.Equal(t, http.StatusForbidden, f.request(http.MethodGet, "/api/v1/projects", map[string]string{"Authorization": "Bearer at-admin", OrganizationHeader: "OtherOrg"}).Code)
	require.Equal(t, http.StatusUnauthorized, f.request(http.MethodGet, "/api/v1/projects", map[string]string{"Authorization": "Bearer nonsense"}).Code)
	require.Equal(t, http.StatusOK, f.request(http.MethodGet, "/api/v1/me", map[string]string{"Authorization": "Bearer at-member"}).Code, "no organization named: the first one")

	rec = f.request(http.MethodGet, "/api/v1/projects", map[string]string{"Authorization": "Bearer gsw_good"})
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "Bearer gsw_good", f.dashboard.headers.Get("Authorization"), "the dashboard checks a key itself")
	require.Empty(t, f.dashboard.headers.Get(frontdoor.Header))
	require.Equal(t, http.StatusUnauthorized, f.request(http.MethodGet, "/api/v1/projects", map[string]string{"Authorization": "Bearer gsw_bad"}).Code)

	require.Equal(t, http.StatusOK, f.request(http.MethodPost, "/hooks/deploy/gsh_hook", nil).Code)
	require.Equal(t, "/hooks/deploy/gsh_hook", f.dashboard.path)
}

func TestTheCommandLineAsksTheConsoleWhereToSignIn(t *testing.T) {
	f := newFixture(t)
	require.Equal(t, http.StatusServiceUnavailable, f.request(http.MethodPost, "/api/v1/auth/device", nil).Code, "no client before anyone signs in")
	f.do(http.MethodGet, "/console/me", "owner", false)
	rec := f.request(http.MethodPost, "/api/v1/auth/device", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var answer struct {
		Provider map[string]string `json:"provider"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &answer))
	require.Equal(t, "cli-1", answer.Provider["clientId"])
	require.Equal(t, "https://"+testHost, answer.Provider["resource"])
	require.Equal(t, "https://"+testHost+"/auth/api/device/code", answer.Provider["deviceAuthorizationEndpoint"])
}

func TestAnOrganizationGetsAHostFromItsSlug(t *testing.T) {
	f := newFixture(t)
	f.runningCluster()
	ctx := context.Background()
	cp := &geassv1alpha1.GeassControlPlane{}
	require.NoError(t, f.console.Client.Get(ctx, client.ObjectKey{Namespace: ns, Name: ControlPlaneName(testOrg)}, cp))
	require.Equal(t, "acme-labs.app.example.com", cp.Annotations[AnnotationHost])
	secret := &corev1.Secret{}
	require.NoError(t, f.console.Client.Get(ctx, client.ObjectKey{Namespace: ns, Name: cp.Name + "-geass-auth"}, secret))
	require.Equal(t, "https://acme-labs.app.example.com", string(secret.Data[EnvWebhookURL]))

	other, err := f.console.newOrganizationHost(ctx, testOrg, "c-0123456789")
	require.NoError(t, err)
	require.Equal(t, "acme-labs-012345.app.example.com", other, "a taken host gets the control plane's hash")
}

func TestHostLabels(t *testing.T) {
	require.Equal(t, "acme-labs", hostLabel("Acme  Labs!"))
	require.Equal(t, "", hostLabel("!!!"))
	require.Len(t, hostLabel(strings.Repeat("a", 80)), 40)
}

func TestOnlyGitHubWebhooksAreServedOnAnOrganizationsHost(t *testing.T) {
	f := newFixture(t)
	f.runningCluster()
	send := func(method, path, host string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader("{}"))
		req.Host = host
		req.AddCookie(&http.Cookie{Name: "session", Value: "owner"})
		req.Header.Set("Authorization", "Bearer gsw_good")
		rec := httptest.NewRecorder()
		f.handler.ServeHTTP(rec, req)
		return rec
	}
	rec := send(http.MethodPost, "/webhooks/github", "acme-labs.app.example.com")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, ControlPlaneName(testOrg), f.dashboard.controlPlane)
	require.Equal(t, "/webhooks/github", f.dashboard.path)
	require.Empty(t, f.dashboard.headers.Get("Cookie"))
	require.Empty(t, f.dashboard.headers.Get("Authorization"))
	require.Empty(t, f.dashboard.headers.Get(frontdoor.Header))

	require.Equal(t, http.StatusNotFound, send(http.MethodGet, "/api/bootstrap", "acme-labs.app.example.com").Code)
	require.Equal(t, http.StatusNotFound, send(http.MethodGet, "/", "acme-labs.app.example.com").Code)
	require.Equal(t, http.StatusServiceUnavailable, send(http.MethodPost, "/webhooks/github", "nobody.app.example.com").Code)
}

func TestTheConsoleGivesEachOrganizationAWebhookIngress(t *testing.T) {
	f := newFixture(t)
	f.runningCluster()
	ctx := context.Background()
	s := &Server{Client: f.console.Client, Namespace: ns}
	cp := &geassv1alpha1.GeassControlPlane{}
	require.NoError(t, f.console.Client.Get(ctx, client.ObjectKey{Namespace: ns, Name: ControlPlaneName(testOrg)}, cp))
	require.NoError(t, s.ensureOrganizationIngress(ctx, cp))
	ing := &networkingv1.Ingress{}
	require.NoError(t, f.console.Client.Get(ctx, client.ObjectKey{Namespace: ns, Name: "org-" + cp.Name}, ing))
	require.Equal(t, "acme-labs.app.example.com", ing.Spec.Rules[0].Host)
	require.Equal(t, "/webhooks/github", ing.Spec.Rules[0].HTTP.Paths[0].Path)
	require.Equal(t, networkingv1.PathTypeExact, *ing.Spec.Rules[0].HTTP.Paths[0].PathType)

	tls := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "org-" + cp.Name + "-tls", Namespace: ns}}
	require.NoError(t, f.console.Client.Create(ctx, tls))
	require.NoError(t, s.deleteOrganizationIngresses(ctx, map[string]bool{}))
	require.True(t, apierrors.IsNotFound(f.console.Client.Get(ctx, client.ObjectKeyFromObject(ing), &networkingv1.Ingress{})))
	require.True(t, apierrors.IsNotFound(f.console.Client.Get(ctx, client.ObjectKeyFromObject(tls), &corev1.Secret{})))
}

// The credential must match auth/src/server.js keyCredential: HMAC-SHA256 of "api-keys:<organization>" with the internal
// token, in hex.
func TestTheKeyCredentialMatchesGeassAuth(t *testing.T) {
	require.Equal(t, "b77e3b464081966b7bfef3ad82b076905d862de00e619941df46531fda441dd5", KeyCredential("internal", "org1"))
}

func (f *fixture) deleteOrganization(role, name string, origin bool) *httptest.ResponseRecorder {
	body := strings.NewReader(`{"organizationId":"` + testOrg + `","confirmName":"` + name + `"}`)
	req := httptest.NewRequest(http.MethodPost, "/console/delete-organization", body)
	req.AddCookie(&http.Cookie{Name: "session", Value: role})
	if origin {
		req.Header.Set("Origin", "https://"+testHost)
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

func TestAnOwnerDeletesTheOrganizationAndItsCluster(t *testing.T) {
	f := newFixture(t)
	f.do(http.MethodGet, "/join/"+f.joinToken(), "", false)
	ctx := context.Background()
	exists := func() bool {
		return f.console.Client.Get(ctx, client.ObjectKey{Namespace: ns, Name: ControlPlaneName(testOrg)}, &geassv1alpha1.GeassControlPlane{}) == nil
	}
	require.True(t, exists())
	for _, name := range []string{ControlPlaneName(testOrg) + "-dashboard-tls", ControlPlaneName("OtherOrg") + "-dashboard-tls"} {
		require.NoError(t, f.console.Client.Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}}))
	}

	require.Equal(t, http.StatusForbidden, f.deleteOrganization("admin", "Acme", true).Code, "only an owner")
	require.Equal(t, http.StatusForbidden, f.deleteOrganization("owner", "Acme", false).Code, "not from another site")
	require.Equal(t, http.StatusBadRequest, f.deleteOrganization("owner", "Acme Inc", true).Code, "the name must match")
	require.True(t, exists(), "nothing is deleted before the checks pass")
	require.Nil(t, f.auth.deletedOrganization)

	rec := f.deleteOrganization("owner", "Acme", true)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "k3s-agent-uninstall.sh")
	require.False(t, exists(), "the control plane is gone")
	var left corev1.SecretList
	require.NoError(t, f.console.Client.List(ctx, &left, client.InNamespace(ns), client.MatchingLabels{LabelOrganization: testOrg}))
	require.Empty(t, left.Items, "and the console's Secrets for it")
	require.NoError(t, f.console.Client.List(ctx, &left, client.InNamespace(ns)))
	names := make([]string, 0, len(left.Items))
	for _, s := range left.Items {
		names = append(names, s.Name)
	}
	require.NotContains(t, names, ControlPlaneName(testOrg)+"-dashboard-tls", "and the dashboard certificate")
	require.Contains(t, names, ControlPlaneName("OtherOrg")+"-dashboard-tls", "but not another organization's")
	require.Equal(t, map[string]string{"organizationId": testOrg, "confirmName": "Acme"}, f.auth.deletedOrganization)
	me := f.do(http.MethodGet, "/console/me", "owner", false)
	require.Contains(t, me.Body.String(), `"organization":""`, "the console does not answer from its cache after the delete")
}

func TestTheConsoleTrustsOnlyGeassAuthsCertificate(t *testing.T) {
	f := newFixture(t)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	template := &x509.Certificate{SerialNumber: big.NewInt(7), DNSNames: []string{"127.0.0.1"}, NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)
	f.console.Config.AuthCA = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	h, err := f.console.Handler()
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodGet, "/auth/sign-in", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusBadGateway, rec.Code, "a server with another certificate is refused")

	f.console.Config.AuthCA = "not a certificate"
	_, err = f.console.Handler()
	require.Error(t, err)
}

func TestTheConsoleUpdatesCustomersAuthSettings(t *testing.T) {
	f := newFixture(t)
	f.do(http.MethodGet, "/join/"+f.joinToken(), "", false)
	ctx := context.Background()
	settings := map[string][]byte{
		KeyHost: []byte(testHost), KeyDomain: []byte("app.example.com"), KeyAddress: []byte("203.0.113.9"),
		KeyAuthURL: []byte("https://geass-auth.new.svc:3000"), KeyAuthCA: []byte(f.console.Config.AuthCA),
		KeyAuthToken: []byte("internal-token"), KeyNamespace: []byte(ns),
	}
	require.NoError(t, f.console.Client.Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: SecretName, Namespace: "host"}, Data: settings}))
	s := &Server{Client: f.console.Client, Namespace: "host"}
	require.NoError(t, s.tend(ctx))
	secret := &corev1.Secret{}
	require.NoError(t, f.console.Client.Get(ctx, client.ObjectKey{Namespace: ns, Name: ControlPlaneName(testOrg) + "-geass-auth"}, secret))
	require.Equal(t, "https://geass-auth.new.svc:3000", string(secret.Data[EnvAuthURL]))
}

func TestAServerJoinsUnderItsOwnName(t *testing.T) {
	long := strings.Repeat("a", 53) + "-" + strings.Repeat("b", 9)
	for name, tc := range map[string]struct {
		files          []string
		hostname, want string
	}{
		"new":               {nil, "ubuntu", "agent --with-node-id|"},
		"joined with an ID": {[]string{"id", "password"}, "ubuntu", "agent --with-node-id|"},
		"joined before IDs": {[]string{"password"}, "ubuntu", "agent|"},
		"a long host name":  {nil, long, "agent --with-node-id|" + long[:53]},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for _, file := range tc.files {
				require.NoError(t, os.WriteFile(filepath.Join(dir, file), nil, 0o600))
			}
			script := "set -e\nhostname() { echo " + tc.hostname + "; }\nexec=agent\n" +
				strings.ReplaceAll(ownNameCommand, "/etc/rancher/node", dir) + `printf '%s|%s' "$exec" "$K3S_NODE_NAME"`
			out, err := exec.Command("sh", "-c", script).Output()
			require.NoError(t, err)
			require.Equal(t, tc.want, string(out))
		})
	}
}
