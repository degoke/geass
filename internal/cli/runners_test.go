package cli

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func depotRunner(state, message string) map[string]any {
	return map[string]any{"name": "depot", "type": "Depot", "depotProject": "abc", "state": state, "message": message, "maxConcurrent": 5, "timeoutMinutes": 60}
}

func TestARunnerIsAddedWithItsTokenFromAFile(t *testing.T) {
	stub := newComputeStub()
	stub.reply("POST /build-runners", 200, map[string]any{"ok": true, "name": "depot"})
	states := []string{"Testing", "Ready"}
	stub.on("GET /build-runners/depot", func(w http.ResponseWriter, _ sentRequest) {
		reply(w, 200, depotRunner(states[0], ""))
		if len(states) > 1 {
			states = states[1:]
		}
	})
	h := newHarness(t, stub.handler(t))
	h.signedIn(t, "", "")
	file := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(file, []byte("very-secret\n"), 0o600))

	code, stdout, stderr := h.run("runners", "add", "Depot", "--type", "depot", "--depot-project", "abc", "--credential-file", "token="+file, "--project", "shop")

	require.Zero(t, code, stderr)
	require.Contains(t, stdout, "The runner is ready.")
	secretsNeverShown(t, stdout, stderr, "very-secret")
	require.Equal(t, map[string]any{"name": "depot", "type": "Depot", "depotProject": "abc", "token": "very-secret", "project": "shop"}, stub.sent(http.MethodPost, "/build-runners")[0].body)
}

func TestARunnerThatIsNotCompleteIsNotSent(t *testing.T) {
	stub := newComputeStub()
	h := newHarness(t, stub.handler(t))
	h.signedIn(t, "", "")
	for _, args := range [][]string{
		{"runners", "add", "x"},
		{"runners", "add", "x", "--type", "jenkins"},
		{"runners", "add", "x", "--type", "depot", "--depot-project", "abc"},
		{"runners", "add", "x", "--type", "github-actions", "--credential", "token=abc"},
	} {
		code, _, _ := h.run(args...)
		require.Equal(t, 2, code, args)
	}
	require.Empty(t, stub.writes())
}

func TestARunnerThatFailsItsTestSaysWhy(t *testing.T) {
	stub := newComputeStub()
	stub.reply("POST /build-runners/depot/test", 200, map[string]any{"ok": true})
	stub.reply("GET /build-runners/depot", 200, depotRunner("Failed", "the token is not valid"))
	h := newHarness(t, stub.handler(t))
	h.signedIn(t, "", "")
	code, _, stderr := h.run("runners", "test", "depot")
	require.NotZero(t, code)
	require.Contains(t, stderr, "the token is not valid")
}

func TestARunnerIsUpdatedWithOnlyWhatChanges(t *testing.T) {
	stub := newComputeStub()
	stub.reply("GET /build-runners/depot", 200, depotRunner("Ready", ""))
	stub.reply("PATCH /build-runners/depot", 200, map[string]any{"ok": true})
	h := newHarness(t, stub.handler(t))
	h.signedIn(t, "", "")
	code, _, _ := h.run("runners", "update", "depot")
	require.Equal(t, 2, code)
	code, _, stderr := h.run("runners", "update", "depot", "--timeout-minutes", "20")
	require.Zero(t, code, stderr)
	require.Equal(t, map[string]any{"timeoutMinutes": float64(20)}, stub.sent(http.MethodPatch, "/build-runners/depot")[0].body)
}

func TestARunnerIsSelectedForAServiceAProjectOrEverything(t *testing.T) {
	stub := newComputeStub()
	stub.reply("POST /build-runners/default", 200, map[string]any{"ok": true})
	stub.reply("PATCH /apps/web", 200, map[string]any{"ok": true, "applied": "live"})
	h := newHarness(t, stub.handler(t))
	h.signedIn(t, "saved", "")
	for _, args := range [][]string{{"depot"}, {"geass", "--project", "shop"}, {"inherit", "--app", "web"}} {
		code, _, stderr := h.run(append([]string{"runners", "use"}, args...)...)
		require.Zero(t, code, stderr)
	}
	selected := stub.sent(http.MethodPost, "/build-runners/default")
	require.Equal(t, map[string]any{"runner": "depot"}, selected[0].body, "the project that a login saved does not narrow it without a word")
	require.Equal(t, map[string]any{"runner": "geass", "project": "shop"}, selected[1].body)
	require.Equal(t, map[string]any{"buildRunner": ""}, stub.sent(http.MethodPatch, "/apps/web")[0].body)
}

func TestTheRunnersAreListedWithTheOneThatIsUsed(t *testing.T) {
	stub := newComputeStub()
	stub.reply("GET /build-runners", 200, map[string]any{"items": []any{depotRunner("Ready", "")}, "selected": "", "inherited": "depot"})
	h := newHarness(t, stub.handler(t))
	h.signedIn(t, "", "")
	code, stdout, _ := h.run("runners", "list")
	require.Zero(t, code)
	require.Regexp(t, `geass +built-in +platform +Ready +-`, stdout)
	require.Regexp(t, `depot +Depot +platform +Ready +yes`, stdout)
}

func TestRemovingARunnerNeedsAYes(t *testing.T) {
	stub := newComputeStub()
	stub.reply("DELETE /build-runners/depot", 200, map[string]any{"ok": true})
	h := newHarness(t, stub.handler(t))
	h.signedIn(t, "", "")
	code, _, _ := h.run("runners", "remove", "depot")
	require.NotZero(t, code)
	require.Empty(t, stub.writes())
	code, _, _ = h.run("runners", "remove", "depot", "--yes")
	require.Zero(t, code)
	require.Contains(t, stub.writes()[0].query, "confirmName=depot")
}
