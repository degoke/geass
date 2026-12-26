package mcpserver

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAnAgentSelectsABuildRunnerAndCannotAddOne(t *testing.T) {
	var sent []string
	api := &stub{me: admin(), handler: func(w http.ResponseWriter, r *http.Request) bool {
		body, _ := io.ReadAll(r.Body)
		sent = append(sent, r.Method+" "+r.URL.Path+" "+string(body))
		respond(w, 200, map[string]any{"ok": true, "items": nil, "selected": "depot"})
		return true
	}}
	_, session := connect(t, Options{Client: api.serve(t), AllowDelete: true})
	for _, name := range toolNames(t, session) {
		require.NotContains(t, []string{"add_build_runner", "create_build_runner", "update_build_runner", "delete_build_runner"}, name)
	}

	text, failed := call(t, session, "build_runners", map[string]any{"project": "shop"})
	require.False(t, failed, text)
	var listed map[string]any
	require.NoError(t, json.Unmarshal([]byte(text), &listed))
	require.Equal(t, []any{}, listed["items"])

	_, failed = call(t, session, "select_build_runner", map[string]any{"runner": "depot"})
	require.True(t, failed, "for what?")
	sent = nil
	_, failed = call(t, session, "select_build_runner", map[string]any{"runner": "depot", "project": "shop"})
	require.False(t, failed)
	_, failed = call(t, session, "select_build_runner", map[string]any{"runner": "geass", "app": "web"})
	require.False(t, failed)
	_, failed = call(t, session, "test_build_runner", map[string]any{"name": "depot"})
	require.False(t, failed)
	require.Equal(t, []string{
		`POST /api/v1/build-runners/default {"project":"shop","runner":"depot"}`,
		`PATCH /api/v1/apps/web {"buildRunner":"geass"}`,
		`POST /api/v1/build-runners/depot/test {}`,
	}, sent)
}

func TestWhoSeesTheRunnerTools(t *testing.T) {
	for name, tt := range map[string]struct {
		me   map[string]any
		want []bool
	}{"an admin": {admin(), []bool{true, true, true}}, "a viewer": {viewer(), []bool{true, false, false}}, "a project token": {projectToken(), []bool{false, false, false}}} {
		_, session := connect(t, Options{Client: (&stub{me: tt.me}).serve(t)})
		names := toolNames(t, session)
		for i, tool := range []string{"build_runners", "select_build_runner", "test_build_runner"} {
			if tt.want[i] {
				require.Contains(t, names, tool, name)
			} else {
				require.NotContains(t, names, tool, name)
			}
		}
	}
}
