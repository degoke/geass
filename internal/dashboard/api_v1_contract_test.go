package dashboard

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"

	"github.com/degoke/geass/pkg/apitokens"
)

// Every test that calls the v1 API also checks that what it answers is what it promises.
func TestMain(m *testing.M) {
	var mu sync.Mutex
	problems := map[string]bool{}
	v1ReplyProblem = func(operation string, err error) {
		mu.Lock()
		defer mu.Unlock()
		problems[operation+" is not what the API promises: "+err.Error()] = true
	}
	code := m.Run()
	for problem := range problems {
		fmt.Println("FAIL: the answer of", problem)
		code = 1
	}
	os.Exit(code)
}

func TestEveryOperationHasAContract(t *testing.T) {
	documented := map[string]bool{}
	for _, operation := range v1Operations {
		key := v1OperationKey(operation.Method, operation.Path)
		documented[key] = true
		contract, ok := v1Contracts[key]
		require.True(t, ok, "%s has no scope and no reply", key)
		require.NotNil(t, contract.Reply, "%s does not say what it answers", key)
		if contract.Scope != anyToken && contract.Scope != noScopedToken {
			_, known := apitokens.FindScope(contract.Scope)
			require.True(t, known, "%s needs %q, which is not a scope", key, contract.Scope)
		}
		for field, scope := range contract.FieldScopes {
			_, known := apitokens.FindScope(scope)
			require.True(t, known, "%s needs %q for %s, which is not a scope", key, scope, field)
		}
	}
	for key := range v1Contracts {
		require.True(t, documented[key], "%s has a contract and is no operation", key)
	}
}

// A scope no operation asks for would be a permission that does nothing.
func TestEveryScopeIsUsed(t *testing.T) {
	used := map[string]bool{}
	for _, contract := range v1Contracts {
		used[contract.Scope] = true
	}
	for _, scope := range apitokens.Scopes {
		require.True(t, used[scope.Name], scope.Name)
	}
}

func TestMatchV1Operation(t *testing.T) {
	for _, c := range []struct {
		method, path, want string
		params             map[string]string
	}{
		{http.MethodGet, "/api/v1/apps", "/apps", map[string]string{}},
		{http.MethodGet, "/api/v1/apps/web/logs/stream", "/apps/{name}/logs/stream", map[string]string{"name": "web"}},
		{http.MethodPut, "/api/v1/apps/web", "/apps/{name}", map[string]string{"name": "web"}},
		{http.MethodPost, "/api/v1/databases/restore", "/databases/restore", map[string]string{}},
		{http.MethodGet, "/api/v1/apps/web/runs/r1/logs", "/apps/{name}/runs/{run}/logs", map[string]string{"name": "web", "run": "r1"}},
	} {
		call := matchV1Operation(c.method, c.path)
		require.NotNil(t, call, c.path)
		require.Equal(t, c.want, call.operation.Path)
		require.Equal(t, c.params, call.params)
	}
	for _, path := range []string{"/api/v1/apps/web/terminal", "/api/v1/apps//logs", "/api/v1/"} {
		require.Nil(t, matchV1Operation(http.MethodGet, path), path)
	}
}

func TestAnUndeclaredFieldIsNeverSent(t *testing.T) {
	operation := matchV1Operation(http.MethodGet, "/api/v1/version").operation
	saved := v1ReplyProblem
	v1ReplyProblem = nil
	defer func() { v1ReplyProblem = saved }()

	out, err := v1ProjectReply(operation, []byte(`{"api":"v1","name":"geass","release":"v1","internal":"namespace"}`))
	require.NoError(t, err)
	require.JSONEq(t, `{"api":"v1","name":"geass","release":"v1"}`, string(out))

	list := matchV1Operation(http.MethodGet, "/api/v1/apps").operation
	out, err = v1ProjectReply(list, []byte(`{"items":null}`))
	require.NoError(t, err)
	require.JSONEq(t, `{"items":[]}`, string(out), "a list is never null")
}

func TestAServicesSettingsHaveNoClusterDetails(t *testing.T) {
	f := newTokenFixture(t)
	app, err := f.srv.getApp(bearer("", http.MethodGet, "/", nil), "api-prod")
	require.NoError(t, err)
	app.Spec.SecretData = map[string]string{"API_KEY": "hunter2"}
	app.Spec.SecretRef = &corev1.LocalObjectReference{Name: "internal-secret"}
	require.NoError(t, f.srv.Client.Update(t.Context(), app))

	rec, body := f.get(t, f.workspaceToken(t, "admin"), "/api/v1/apps/api-prod")

	require.Equal(t, http.StatusOK, rec.Code)
	spec := body["spec"].(map[string]any)
	require.Equal(t, []any{"API_KEY"}, spec["secretKeys"])
	require.NotContains(t, rec.Body.String(), "hunter2")
	require.NotContains(t, rec.Body.String(), "internal-secret")
}

// The document is what the SDKs are made from, so every type in it has to be there.
func TestEveryReferenceInTheDescriptionResolves(t *testing.T) {
	raw, err := json.Marshal(v1OpenAPI())
	require.NoError(t, err)
	var document struct {
		Components struct {
			Schemas map[string]any `json:"schemas"`
		} `json:"components"`
	}
	require.NoError(t, json.Unmarshal(raw, &document))
	var walk func(value any)
	walk = func(value any) {
		switch typed := value.(type) {
		case map[string]any:
			if ref, ok := typed["$ref"].(string); ok {
				require.Contains(t, document.Components.Schemas, ref[len("#/components/schemas/"):])
			}
			for _, child := range typed {
				walk(child)
			}
		case []any:
			for _, child := range typed {
				walk(child)
			}
		}
	}
	var whole any
	require.NoError(t, json.Unmarshal(raw, &whole))
	walk(whole)
	require.Greater(t, len(document.Components.Schemas), 80)
}

func TestTheKeptDescriptionIsCurrent(t *testing.T) {
	want, err := APIDescription()
	require.NoError(t, err)
	kept, err := os.ReadFile("../../api/openapi/v1.json")
	require.NoError(t, err)
	require.True(t, string(want) == string(kept), "the API changed: run `make api-docs`, and read docs/api-stability.md")
}
