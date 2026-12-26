package dashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/apitokens"
	"github.com/degoke/geass/pkg/platform"
)

// newScopedFixture is newTokenFixture with the client a real server has, which is what limits a token to projects.
func newScopedFixture(t *testing.T) tokenFixture {
	t.Helper()
	f := newTokenFixture(t)
	require.NoError(t, f.srv.Client.Create(t.Context(), &geassv1alpha1.GeassProject{
		ObjectMeta: metav1.ObjectMeta{Name: "other-project", Namespace: platform.SystemNamespace},
		Spec:       geassv1alpha1.GeassProjectSpec{DisplayName: "Other", Environments: []string{"production"}},
	}))
	require.NoError(t, f.srv.Client.Create(t.Context(), &geassv1alpha1.GeassCluster{
		ObjectMeta: metav1.ObjectMeta{Name: "main", Namespace: platform.SystemNamespace},
	}))
	f.srv.Client = ScopeClient(f.srv.Client)
	return f
}

func (f tokenFixture) scopedToken(t *testing.T, form url.Values) string {
	t.Helper()
	form.Set("name", "app")
	form.Set("scope", "workspace")
	return f.create(t, form)
}

func (f tokenFixture) call(t *testing.T, token, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	return f.do(jsonRequest(token, method, "/api/v1"+path, body))
}

func names(t *testing.T, rec *httptest.ResponseRecorder) []string {
	t.Helper()
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var list struct {
		Items []struct {
			Name string `json:"name"`
		} `json:"items"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &list))
	out := make([]string, 0, len(list.Items))
	for _, item := range list.Items {
		out = append(out, item.Name)
	}
	return out
}

// Each operation is asked for by a token that holds every scope but its own. If one answers, its scope does nothing.
func TestAnOperationIsRefusedWithoutItsScope(t *testing.T) {
	f := newScopedFixture(t)
	tokens := map[string]string{}
	for _, without := range apitokens.Scopes {
		form := url.Values{}
		for _, scope := range apitokens.Scopes {
			if scope.Name != without.Name {
				form.Add("scopes", scope.Name)
			}
		}
		tokens[without.Name] = f.scopedToken(t, form)
	}
	for _, operation := range v1Operations {
		contract := operation.contract()
		if operation.Access == accessPublic || contract.Scope == anyToken {
			continue
		}
		token, code := tokens[contract.Scope], codeMissingScope
		if contract.Scope == noScopedToken {
			token, code = tokens[apitokens.UsersRead], "forbidden"
		}
		rec := f.do(jsonRequest(token, operation.Method, probePath(operation.Path), map[string]any{}))
		require.Equal(t, http.StatusForbidden, rec.Code, "%s %s", operation.Method, operation.Path)
		require.Contains(t, rec.Body.String(), `"code":"`+code+`"`, "%s %s", operation.Method, operation.Path)
	}
}

func TestAScopedTokenReachesOnlyTheAPI(t *testing.T) {
	f := newScopedFixture(t)
	form := url.Values{}
	for _, scope := range apitokens.Scopes {
		form.Add("scopes", scope.Name)
	}
	token := f.scopedToken(t, form)
	for _, path := range []string{"/api/bootstrap", "/api/apps/api-prod/variables", "/api/projects/payments/logs", "/api/settings/auth", "/api/v1/apps/api-prod/terminal", "/api/v1/settings/auth"} {
		rec := f.do(bearer(token, http.MethodGet, path, nil))
		require.Equal(t, http.StatusForbidden, rec.Code, path)
	}
	rec := f.do(bearer(token, http.MethodPost, "/api/apps/api-prod/delete", url.Values{"confirmName": {"api-prod"}}))
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Equal(t, http.StatusForbidden, f.call(t, token, http.MethodPost, "/tokens", map[string]any{"name": "x", "scope": "workspace"}).Code, "no token makes a token")
}

func TestATokenLimitedToAProject(t *testing.T) {
	f := newScopedFixture(t)
	token := f.scopedToken(t, url.Values{"scopes": {"projects:read", "projects:write", "apps:read", "apps:write", "databases:write", "events:read"}, "projects": {testProjectName}})

	require.Equal(t, []string{testProjectName}, names(t, f.call(t, token, http.MethodGet, "/projects", nil)))
	require.ElementsMatch(t, []string{"api-prod", "api-staging", "draft-prod", "draft-staging"}, names(t, f.call(t, token, http.MethodGet, "/apps", nil)))
	require.Equal(t, http.StatusOK, f.call(t, token, http.MethodGet, "/apps/api-prod", nil).Code)
	require.Equal(t, http.StatusNotFound, f.call(t, token, http.MethodGet, "/apps/other-app", nil).Code)
	require.Equal(t, http.StatusNotFound, f.call(t, token, http.MethodGet, "/projects/other-project", nil).Code)
	require.Equal(t, http.StatusNotFound, f.call(t, token, http.MethodDelete, "/apps/other-app", map[string]any{"confirmName": "other-app"}).Code)
	require.Equal(t, http.StatusForbidden, f.call(t, token, http.MethodPost, "/projects", map[string]any{}).Code)

	made := f.call(t, token, http.MethodPost, "/databases", map[string]any{"project": testProjectName, "environment": "staging", "name": "main", "engine": "postgres"})
	require.Equal(t, http.StatusOK, made.Code, made.Body.String())
	refused := f.call(t, token, http.MethodPost, "/databases", map[string]any{"project": "other-project", "environment": "production", "name": "theirs", "engine": "postgres"})
	require.GreaterOrEqual(t, refused.Code, http.StatusBadRequest)
	var db geassv1alpha1.GeassDatabase
	require.Error(t, f.srv.Client.Get(asSystem(t.Context()), client.ObjectKey{Name: "theirs", Namespace: platform.SystemNamespace}, &db))
}

func TestATokenLimitedToAnEnvironment(t *testing.T) {
	f := newScopedFixture(t)
	var project geassv1alpha1.GeassProject
	key := client.ObjectKey{Name: testProjectName, Namespace: platform.SystemNamespace}
	require.NoError(t, f.srv.Client.Get(asSystem(t.Context()), key, &project))
	project.Spec.SharedVariables = []geassv1alpha1.GeassSharedVariable{
		{Name: "URL", Environment: "production", Value: "prod-only"}, {Name: "URL", Environment: "staging", Value: "staging-value"},
	}
	require.NoError(t, f.srv.Client.Update(asSystem(t.Context()), &project))
	token := f.scopedToken(t, url.Values{
		"scopes":   {"projects:read", "projects:write", "projects:deploy", "apps:read", "apps:write", "apps:deploy", "variables:read", "variables:write", "logs:read"},
		"projects": {testProjectName + "/staging"},
	})

	require.ElementsMatch(t, []string{"api-staging", "draft-staging"}, names(t, f.call(t, token, http.MethodGet, "/apps", nil)))
	require.Equal(t, http.StatusNotFound, f.call(t, token, http.MethodPost, "/apps/api-prod/scale", map[string]any{"replicas": 3}).Code)

	seen := f.call(t, token, http.MethodGet, "/projects/"+testProjectName, nil)
	require.Equal(t, http.StatusOK, seen.Code)
	require.Contains(t, seen.Body.String(), "staging-value")
	require.NotContains(t, seen.Body.String(), "prod-only")

	at := "/projects/" + testProjectName
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, at + "/logs", nil}, {http.MethodGet, at + "/logs?environment=production", nil}, {http.MethodGet, at + "/metrics", nil},
		{http.MethodGet, at + "/logs?environment=staging&environment=production", nil},
		{http.MethodPost, at + "/deploy", map[string]any{}}, {http.MethodPost, at + "/deploy", map[string]any{"environment": "production"}},
		{http.MethodPost, at + "/variables/save", map[string]any{"environment": "production", "name": "URL", "value": "x"}},
		{http.MethodPatch, at, map[string]any{"displayName": "Mine", "environments": []string{"staging"}}},
		{http.MethodDelete, at, map[string]any{"confirmName": testProjectName}},
		{http.MethodPost, at + "/export", nil},
	} {
		require.Equal(t, http.StatusForbidden, f.call(t, token, c.method, c.path, c.body).Code, "%s %s", c.method, c.path)
	}
	saved := f.call(t, token, http.MethodPost, at+"/variables/save", map[string]any{"environment": "staging", "name": "URL", "value": "new"})
	require.Equal(t, http.StatusOK, saved.Code, saved.Body.String())
	deployed := f.call(t, token, http.MethodPost, at+"/deploy", map[string]any{"environment": "staging"})
	require.Equal(t, http.StatusOK, deployed.Code, deployed.Body.String())
}

func TestATokenThatReachesOnlyWhatItCreated(t *testing.T) {
	f := newScopedFixture(t)
	scopes := url.Values{"scopes": {"projects:read", "projects:write", "apps:read", "apps:write", "templates:read", "templates:deploy"}, "onlyCreated": {"on"}}
	token, another := f.scopedToken(t, scopes), f.scopedToken(t, scopes)

	require.Empty(t, names(t, f.call(t, token, http.MethodGet, "/projects", nil)))
	made := f.call(t, token, http.MethodPost, "/projects", map[string]any{"displayName": "Customer 42"})
	require.Equal(t, http.StatusCreated, made.Code, made.Body.String())
	var created v1ProjectCreated
	require.NoError(t, json.Unmarshal(made.Body.Bytes(), &created))

	require.Equal(t, []string{created.Project}, names(t, f.call(t, token, http.MethodGet, "/projects", nil)))
	require.Empty(t, names(t, f.call(t, another, http.MethodGet, "/projects", nil)), "another token's projects are not its own")
	require.Equal(t, http.StatusNotFound, f.call(t, token, http.MethodGet, "/projects/"+testProjectName, nil).Code)
	require.Contains(t, f.call(t, token, http.MethodGet, "/projects/"+created.Project, nil).Body.String(), "customer-42")

	app := f.call(t, token, http.MethodPost, "/apps", map[string]any{"project": created.Project, "environment": "production", "source": "image", "image": "nginx:1", "name": "web"})
	require.Equal(t, http.StatusOK, app.Code, app.Body.String())
	require.Equal(t, http.StatusNotFound, f.call(t, another, http.MethodGet, "/apps/web", nil).Code)

	template := f.call(t, token, http.MethodGet, "/templates", nil)
	require.Equal(t, http.StatusOK, template.Code)
	var catalog struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	require.NoError(t, json.Unmarshal(template.Body.Bytes(), &catalog))
	refused := f.call(t, token, http.MethodPost, "/templates/"+catalog.Items[0].ID+"/deploy", map[string]any{"project": testProjectName, "environment": "staging"})
	require.GreaterOrEqual(t, refused.Code, http.StatusBadRequest, "not into someone else's project")
	deployed := f.call(t, token, http.MethodPost, "/templates/"+catalog.Items[0].ID+"/deploy", map[string]any{"project": created.Project, "environment": "production"})
	require.Equal(t, http.StatusOK, deployed.Code, deployed.Body.String())
}

func TestAFieldCanNeedItsOwnScope(t *testing.T) {
	f := newScopedFixture(t)
	token := f.scopedToken(t, url.Values{"scopes": {"apps:read", "apps:write"}})
	path := "/apps/api-prod"

	require.Equal(t, http.StatusOK, f.call(t, token, http.MethodPatch, path, map[string]any{"port": 9000}).Code)
	rec := f.call(t, token, http.MethodPatch, path, map[string]any{"port": 9000, "deploy": true})
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Contains(t, rec.Body.String(), "apps:deploy")
	unknown := f.call(t, token, http.MethodPatch, path, map[string]any{"project": "other-project"})
	require.Equal(t, http.StatusBadRequest, unknown.Code, "what is not documented is refused, not ignored")

	reader := f.scopedToken(t, url.Values{"scopes": {"apps:read"}})
	require.Equal(t, http.StatusOK, f.call(t, reader, http.MethodGet, path, nil).Code)
	require.Equal(t, http.StatusForbidden, f.call(t, reader, http.MethodGet, path+"/logs", nil).Code)
	me := f.call(t, reader, http.MethodGet, "/me", nil)
	require.Contains(t, me.Body.String(), `"scopes":["apps:read"]`)
	require.Contains(t, me.Body.String(), `"canMutate":false`)
}

func TestVariablesNeedTheirScopeInASettingsRead(t *testing.T) {
	f := newScopedFixture(t)
	app, err := f.srv.getApp(bearer("", http.MethodGet, "/", nil).WithContext(asSystem(t.Context())), "api-prod")
	require.NoError(t, err)
	app.Spec.ConfigData = map[string]string{"MODE": "plain-value"}
	require.NoError(t, f.srv.Client.Update(asSystem(t.Context()), app))

	without := f.scopedToken(t, url.Values{"scopes": {"apps:read"}})
	with := f.scopedToken(t, url.Values{"scopes": {"apps:read", "variables:read"}})
	require.NotContains(t, f.call(t, without, http.MethodGet, "/apps/api-prod", nil).Body.String(), "plain-value")
	require.Contains(t, f.call(t, with, http.MethodGet, "/apps/api-prod", nil).Body.String(), "plain-value")
}

func TestEventsReachOnlyTheProjectsOfAToken(t *testing.T) {
	part := Tenant{Everyone: true, limit: limitOfToken(&apitokens.Record{Projects: []string{"shop/staging"}})}
	whole := Tenant{Everyone: true, limit: limitOfToken(&apitokens.Record{Projects: []string{"shop"}})}
	made := Tenant{Everyone: true, limit: limitOfToken(&apitokens.Record{ID: "t1", OnlyCreated: true})}
	staging := eventAudience{project: "shop", environment: "staging"}
	require.True(t, staging.reaches(part))
	require.False(t, eventAudience{project: "shop", environment: "production"}.reaches(part))
	require.False(t, eventAudience{project: "shop"}.reaches(part), "where it happened is not known")
	require.True(t, eventAudience{project: "shop"}.reaches(whole))
	require.False(t, eventAudience{project: "blog"}.reaches(whole))
	require.False(t, staging.reaches(made))
	require.True(t, eventAudience{project: "x", createdBy: "t1"}.reaches(made))
	require.False(t, eventAudience{platformOnly: true}.reaches(whole))
	require.False(t, eventAudience{org: "acme", orgLevel: true}.reaches(whole))
	require.False(t, Tenant{Everyone: true}.seesOwner("", "", "shop", ""), "everyone's projects are only for a token with a limit")
}

func TestALimitedTokenStaysInItsOrganization(t *testing.T) {
	tenant := Tenant{Org: "acme", limit: limitOfToken(&apitokens.Record{Projects: []string{"shop"}})}
	require.True(t, tenant.seesOwner("acme", "", "shop", ""))
	require.False(t, tenant.seesOwner("globex", "", "shop", ""))
	require.False(t, tenant.seesOrgOwned("acme"))
}

func TestARequestForAScopedTokenIsChecked(t *testing.T) {
	f := newScopedFixture(t)
	for name, form := range map[string]url.Values{
		"an unknown scope":        {"scopes": {"apps:fly"}},
		"a role as well":          {"scopes": {"apps:read"}, "role": {"admin"}},
		"projects without scopes": {"projects": {testProjectName}},
		"a platform scope":        {"scopes": {"users:read"}, "projects": {testProjectName}},
		"a missing project":       {"scopes": {"apps:read"}, "projects": {"nowhere"}},
		"a missing environment":   {"scopes": {"apps:read"}, "projects": {testProjectName + "/moon"}},
		"both limits":             {"scopes": {"projects:write"}, "projects": {testProjectName}, "onlyCreated": {"on"}},
		"nothing to create with":  {"scopes": {"apps:read"}, "onlyCreated": {"on"}},
	} {
		form.Set("name", "x")
		form.Set("scope", "workspace")
		rec := f.asAdmin(t, postForm("/api/tokens/create", form))
		require.Equal(t, http.StatusBadRequest, rec.Code, name)
	}
}

// A key whose scopes got lost on the way must not turn into a key for everything.
func TestAHostedKeyWithoutItsScopesIsRefused(t *testing.T) {
	key := remoteKey{ID: "1", ConfigID: "workspace", Metadata: map[string]string{"role": "admin", metadataScoped: "true"}}
	require.Empty(t, key.record().Scope)
	key.Permissions = map[string][]string{"apps": {"read", "deploy"}}
	key.Metadata[metadataProjects] = "shop/production,blog"
	record := key.record()
	require.Equal(t, apitokens.ScopeWorkspace, record.Scope)
	require.Equal(t, []string{"apps:read", "apps:deploy"}, record.Scopes)
	require.Equal(t, []string{"shop/production", "blog"}, record.Projects)
	require.Equal(t, "apps", strings.Split(record.Scopes[0], ":")[0])
}
