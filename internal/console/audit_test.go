package console

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/stretchr/testify/require"

	"github.com/degoke/geass/pkg/audit"
)

// recordingAuth is geass-auth's audit route, in front of the rest of the fake.
func recordingAuth(t *testing.T, f *fixture) (records func() []audit.Record) {
	t.Helper()
	var mu sync.Mutex
	var got []audit.Record
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/audit/append" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+KeyCredential("internal-token", testOrg) || r.Header.Get("X-Geass-Organization") != testOrg || r.Header.Get("X-Geass-Internal") != "1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var body struct{ Records []audit.Record }
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		got = append(got, body.Records...)
		mu.Unlock()
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(server.Close)
	store := &auditStore{}
	store.console.Store(&Console{Config: Config{AuthURL: server.URL, AuthToken: "internal-token"}, HTTP: server.Client()})
	f.console.Audit = &audit.Recorder{Store: store, Log: logr.Discard()}
	return func() []audit.Record {
		f.console.Audit.Close(5 * time.Second)
		mu.Lock()
		defer mu.Unlock()
		return got
	}
}

func TestTheConsoleRecordsWhatItChangesItself(t *testing.T) {
	f := newFixture(t)
	records := recordingAuth(t, f)
	require.Equal(t, http.StatusOK, f.do(http.MethodPost, "/console/join-tokens", "owner", true).Code)
	require.Equal(t, http.StatusForbidden, f.do(http.MethodPost, "/console/cluster", "member", true).Code)
	require.Equal(t, http.StatusUnauthorized, f.do(http.MethodPost, "/console/cluster", "", true).Code)

	got := records()
	require.Len(t, got, 2, "nothing for a caller without a session")
	require.Equal(t, []string{"servers.join-command.create", "succeeded"}, []string{got[0].Action, got[0].Result})
	require.NotEmpty(t, got[0].Actor)
	require.Equal(t, []any{"organization.cluster.create", "refused", 403}, []any{got[1].Action, got[1].Result, got[1].Status})
	raw, err := json.Marshal(got)
	require.NoError(t, err)
	require.NotContains(t, string(raw), tokenPrefix, "the join command is a secret")
}

func TestEveryChangeOfTheConsoleIsOnItsList(t *testing.T) {
	f := newFixture(t)
	source, err := os.ReadFile("console.go")
	require.NoError(t, err)
	for _, route := range regexp.MustCompile(`mux\.Handle(?:Func)?\("(?:POST|PUT|PATCH|DELETE) ([^"]+)"`).FindAllStringSubmatch(string(source), -1) {
		// Tells the command line where to sign in, and changes nothing.
		require.Equal(t, "/api/v1/auth/device", route[1], "add %s to changes, so that it is recorded", route[1])
	}
	require.NotEmpty(t, f.console.changes())
	for _, change := range f.console.changes() {
		require.NotEmpty(t, change.action)
		require.True(t, strings.HasPrefix(change.path, "/console/"))
	}
}
