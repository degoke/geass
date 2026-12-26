package githubapp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func actionsServer(t *testing.T, handle http.HandlerFunc) *Actions {
	t.Helper()
	server := httptest.NewServer(handle)
	t.Cleanup(server.Close)
	return &Actions{BaseURL: server.URL, Token: "token", Repository: "acme/api"}
}

func TestStartSendsTheInputsAndReturnsTheRun(t *testing.T) {
	var body map[string]any
	actions := actionsServer(t, func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/repos/acme/api/actions/workflows/geass-build.yml/dispatches", r.URL.Path)
		require.Equal(t, "Bearer token", r.Header.Get("Authorization"))
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		_, _ = io.WriteString(w, `{"workflow_run_id": 7, "html_url": "https://github.com/acme/api/actions/runs/7"}`)
	})

	run, err := actions.Start(context.Background(), "geass-build.yml", "main", map[string]string{"request": "abc"})

	require.NoError(t, err)
	require.Equal(t, int64(7), run.ID)
	require.Equal(t, "main", body["ref"])
	require.Equal(t, map[string]any{"request": "abc"}, body["inputs"])
}

func TestStartWithoutRunDetailsHasNoID(t *testing.T) {
	actions := actionsServer(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	run, err := actions.Start(context.Background(), "geass-build.yml", "main", nil)
	require.NoError(t, err)
	require.Zero(t, run.ID)
}

func TestFindRunMatchesTheRequestInTheTitle(t *testing.T) {
	actions := actionsServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"workflow_runs":[{"id":1,"display_title":"Geass build aaa"},{"id":2,"display_title":"Geass build bbb"}]}`)
	})
	run, err := actions.FindRun(context.Background(), "geass-build.yml", "bbb")
	require.NoError(t, err)
	require.Equal(t, int64(2), run.ID)
	run, err = actions.FindRun(context.Background(), "geass-build.yml", "ccc")
	require.NoError(t, err)
	require.Nil(t, run)
}

func TestMayStart(t *testing.T) {
	for name, tt := range map[string]struct {
		code    int
		message string
		may     bool
	}{
		"allowed: only the branch is missing": {http.StatusUnprocessableEntity, "No ref found for: geass-permission-test/does-not-exist", true},
		"no workflow_dispatch in the file":    {http.StatusUnprocessableEntity, "Workflow does not have 'workflow_dispatch' trigger", false},
		"no permission":                       {http.StatusForbidden, "Resource not accessible by integration", false},
		"no file":                             {http.StatusNotFound, "Not Found", false},
	} {
		t.Run(name, func(t *testing.T) {
			actions := actionsServer(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.code)
				_ = json.NewEncoder(w).Encode(map[string]string{"message": tt.message})
			})
			err := actions.MayStart(context.Background(), "geass-build.yml")
			if tt.may {
				require.NoError(t, err)
				return
			}
			require.True(t, ActionsRefused(err, tt.code))
		})
	}
}

func TestCancelOfARunThatEndedIsNotAnError(t *testing.T) {
	actions := actionsServer(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusConflict) })
	require.NoError(t, actions.Cancel(context.Background(), "7"))
}

func TestLogIsOfTheBuildJob(t *testing.T) {
	actions := actionsServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/acme/api/actions/runs/7/jobs" {
			_, _ = io.WriteString(w, `{"jobs":[{"id":1,"name":"lint"},{"id":2,"name":"geass-build"}]}`)
			return
		}
		require.Equal(t, "/repos/acme/api/actions/jobs/2/logs", r.URL.Path)
		_, _ = io.WriteString(w, "built")
	})
	log, err := actions.Log(context.Background(), "7", "geass-build")
	require.NoError(t, err)
	require.Equal(t, "built", string(log))
}

func TestARepositoryThatIsNotOneIsNeverAsked(t *testing.T) {
	actions := actionsServer(t, func(http.ResponseWriter, *http.Request) { t.Fatal("no request") })
	actions.Repository = "acme/api/../../orgs"
	_, err := actions.DefaultBranch(context.Background())
	require.Error(t, err)
}
