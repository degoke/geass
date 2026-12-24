package dashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/degoke/geass/pkg/sealed"
)

// TestTheSDKs runs the live tests of both SDKs against the real handlers, with a token that reaches only what it creates.
// `make sdk-test` runs it: it needs Node, and the TypeScript SDK built.
func TestTheSDKs(t *testing.T) {
	if os.Getenv("GEASS_SDK_TEST") == "" {
		t.Skip("GEASS_SDK_TEST is not set")
	}
	f := newScopedFixture(t)
	dashboard := httptest.NewServer(f.handler)
	t.Cleanup(dashboard.Close)
	token := f.scopedToken(t, url.Values{"onlyCreated": {"on"}, "scopes": {
		"projects:read", "projects:write", "projects:deploy", "apps:read", "apps:write", "apps:deploy", "variables:read", "variables:write",
		"templates:read", "templates:deploy",
	}})

	// A hosted Geass has a key to encrypt secrets to, and refuses one that is not encrypted.
	key, err := sealed.NewKey()
	require.NoError(t, err)
	opened := []string{}
	hosted := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/secrets/key" {
			writeJSON(w, http.StatusOK, map[string]any{"publicKey": sealed.PublicKeyString(key.PublicKey())})
			return
		}
		var body struct{ Value string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		value, err := sealed.Open(key, body.Value)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{dashboardLiteralError: err.Error()})
			return
		}
		opened = append(opened, string(value))
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}))
	t.Cleanup(hosted.Close)

	for dir, command := range map[string][]string{
		"../../sdk/go":         {"go", "test", "-count=1", "-run", "TestLive", "."},
		"../../sdk/typescript": {"node", "--test", "test/live.test.mjs"},
	} {
		cmd := exec.Command(command[0], command[1:]...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GEASS_TEST_URL="+dashboard.URL, "GEASS_TEST_SEALED_URL="+hosted.URL, "GEASS_TEST_TOKEN="+token)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s\n%s", dir, out)
	}
	require.Equal(t, []string{"a sëcret", "a sëcret"}, opened)
}
