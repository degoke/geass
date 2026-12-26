package apicompat

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const description = `{
  "paths": {"/apps/{name}": {
    "get": {
      "x-scope": "apps:read",
      "parameters": [{"name": "name", "in": "path", "required": true, "schema": {"type": "string"}}, {"name": "window", "in": "query", "schema": {"type": "string"}}],
      "responses": {"200": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/App"}}}}}
    },
    "patch": {
      "requestBody": {"content": {"application/json": {"schema": {"type": "object", "required": ["name"], "properties": {
        "name": {"type": "string"}, "port": {"type": "integer"}, "size": {"type": "string", "enum": ["small", "large"]}}}}}},
      "responses": {"200": {"content": {"application/json": {"schema": {"type": "object"}}}}}
    }
  }},
  "components": {"schemas": {"App": {"type": "object", "required": ["name", "parts"], "properties": {
    "name": {"type": "string"}, "note": {"type": "string"}, "parts": {"type": "array", "items": {"$ref": "#/components/schemas/App"}}}}}}
}`

func compare(t *testing.T, replacements ...string) []Violation {
	t.Helper()
	base, err := Parse([]byte(description))
	require.NoError(t, err)
	changed := strings.NewReplacer(replacements...).Replace(description)
	if len(replacements) > 0 {
		require.NotEqual(t, description, changed)
	}
	current, err := Parse([]byte(changed))
	require.NoError(t, err)
	return Compare(base, current)
}

func TestWhatBreaksAProgram(t *testing.T) {
	for name, c := range map[string]struct {
		change []string
		want   Violation
	}{
		"an operation is removed":  {[]string{`"get":`, `"head":`}, Violation{"GET /apps/{name}", "", RuleOperationRemoved, ""}},
		"a scope is changed":       {[]string{"apps:read", "logs:read"}, Violation{"GET /apps/{name}", "", RuleScopeChanged, ""}},
		"a query is removed":       {[]string{`"window", "in": "query"`, `"period", "in": "query"`}, Violation{"GET /apps/{name}", "?window", RuleRequestRemoved, ""}},
		"a query is required":      {[]string{`"in": "query"`, `"in": "query", "required": true`}, Violation{"GET /apps/{name}", "?window", RuleRequestRequired, ""}},
		"a field is removed":       {[]string{`"port": {"type": "integer"}, `, ``}, Violation{"PATCH /apps/{name}", "port", RuleRequestRemoved, ""}},
		"a field changes its type": {[]string{`"port": {"type": "integer"}`, `"port": {"type": "string"}`}, Violation{"PATCH /apps/{name}", "port", RuleRequestType, ""}},
		"a field becomes required": {[]string{`"required": ["name"]`, `"required": ["name", "port"]`}, Violation{"PATCH /apps/{name}", "port", RuleRequestRequired, ""}},
		"a value is not taken":     {[]string{`["small", "large"]`, `["small"]`}, Violation{"PATCH /apps/{name}", "size", RuleRequestEnumSmaller, ""}},
		"a reply loses a field":    {[]string{`"note": {"type": "string"}, `, ``}, Violation{"GET /apps/{name}", "note", RuleReplyRemoved, ""}},
		"a reply changes a type":   {[]string{`"note": {"type": "string"}`, `"note": {"type": "integer"}`}, Violation{"GET /apps/{name}", "note", RuleReplyType, ""}},
		"a reply can lack a field": {[]string{`["name", "parts"]`, `["parts"]`}, Violation{"GET /apps/{name}", "name", RuleReplyOptional, ""}},
		"a reply changes its state": {[]string{`"/schemas/App"}}}}}
    },`, `x`, `"200": {"content": {"application/json": {"schema": {"$ref"`, `"201": {"content": {"application/json": {"schema": {"$ref"`}, Violation{"GET /apps/{name}", "", RuleReplyStatus, ""}},
	} {
		t.Run(name, func(t *testing.T) {
			found := compare(t, c.change...)
			require.NotEmpty(t, found)
			found[0].Detail = ""
			require.Equal(t, c.want, found[0])
			require.Len(t, found, 1, "each break is said once, though the type holds itself")
		})
	}
}

func TestWhatBreaksNobody(t *testing.T) {
	require.Empty(t, compare(t))
	require.Empty(t, compare(t, `"note": {"type": "string"}, `, `"note": {"type": "string"}, "extra": {"type": "string"}, `), "a new field of an answer")
	require.Empty(t, compare(t, `"port": {"type": "integer"}, `, `"port": {"type": "integer"}, "cpu": {"type": "string"}, `), "a new optional field")
	require.Empty(t, compare(t, `["small", "large"]`, `["small", "large", "huge"]`))
	require.Empty(t, compare(t, `["name", "parts"]`, `["name", "note", "parts"]`), "a field that is always sent now")
	require.Empty(t, compare(t, `"required": ["name"], "properties": {
        "name"`, `"properties": {
        "name"`), "a field that need not be said any more")
}

func TestExceptions(t *testing.T) {
	violations := []Violation{{Operation: "GET /apps", Path: "x", Rule: RuleReplyRemoved}, {Operation: "GET /apps", Path: "y", Rule: RuleReplyRemoved}}
	remaining, unused := Apply([]Exception{{Operation: "GET /apps", Path: "x", Rule: RuleReplyRemoved}, {Operation: "GET /gone", Rule: RuleReplyRemoved}}, violations)
	require.Equal(t, violations[1:], remaining)
	require.Len(t, unused, 1)

	path := filepath.Join(t.TempDir(), "exceptions.yaml")
	require.NoError(t, os.WriteFile(path, []byte("exceptions:\n- operation: GET /apps\n  rule: reply-field-removed\n"), 0o600))
	_, err := LoadExceptions(path)
	require.ErrorContains(t, err, "reason")
}
