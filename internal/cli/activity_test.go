/*
Copyright 2026 Adegoke Adewoye. All rights reserved.
*/

package cli

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAppsUpdateSendsOnlyWhatIsNamed(t *testing.T) {
	stub := newComputeStub()
	stub.reply("PATCH /apps/web", 200, map[string]any{"ok": true})
	h := newHarness(t, stub.handler(t))
	h.signedIn(t, "", "")

	code, stdout, stderr := h.run("apps", "update", "web", "--route", "www.example.com", "--route", "example.com/docs", "--args", `--name "hello world"`)

	require.Equal(t, ExitOK, code, stderr)
	patches := stub.sent(http.MethodPatch, "/apps/web")
	require.Len(t, patches, 1)
	require.Equal(t, map[string]any{"routes": "www.example.com\nexample.com/docs", "args": `--name "hello world"`}, patches[0].body)
	require.Contains(t, stdout, "Updated web.")
}

func TestAppsUpdateReadsTheRegistryPasswordFromStandardInput(t *testing.T) {
	stub := newComputeStub()
	stub.reply("PATCH /apps/web", 200, map[string]any{"ok": true})
	h := newHarness(t, stub.handler(t))
	h.signedIn(t, "", "")
	h.app.In = strings.NewReader("ghp_secret\n")

	code, stdout, stderr := h.run("apps", "update", "web", "--registry-username", "bot", "--registry-password-stdin")

	require.Equal(t, ExitOK, code, stderr)
	require.Equal(t, map[string]any{"registryUsername": "bot", "registryPassword": "ghp_secret"}, stub.sent(http.MethodPatch, "/apps/web")[0].body)
	secretsNeverShown(t, stdout, stderr, "ghp_secret")

	code, _, _ = h.run("apps", "update", "web", "--registry-username", "bot")
	require.Equal(t, ExitUsage, code, "a username needs a password")
}

func TestRunsListsTheRunsAndShowsTheOutputOfOne(t *testing.T) {
	started := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	stub := newComputeStub()
	stub.reply("GET /databases/orders/runs", 200, map[string]any{"items": []map[string]any{
		{"name": "orders-backup-1", "what": "Backup", "status": "Failed", "message": "backoff limit", "startedAt": started},
	}})
	stub.reply("GET /databases/orders/runs/orders-backup-1/logs", 200, map[string]any{"lines": []map[string]any{
		{"t": started, "line": "pg_dump: connection refused"},
	}})
	stub.reply("GET /apps/web/events", 200, map[string]any{"items": []map[string]any{
		{"time": started, "type": "Warning", "reason": "FailedScheduling", "object": "Pod web-1", "message": "Insufficient memory"},
	}})
	h := newHarness(t, stub.handler(t))
	h.signedIn(t, "", "")

	code, stdout, stderr := h.run("databases", "runs", "orders")
	require.Equal(t, ExitOK, code, stderr)
	require.Contains(t, stdout, "orders-backup-1")
	require.Contains(t, stdout, "Failed")

	code, stdout, stderr = h.run("databases", "runs", "orders", "orders-backup-1")
	require.Equal(t, ExitOK, code, stderr)
	require.Contains(t, stdout, "pg_dump: connection refused")

	code, stdout, stderr = h.run("apps", "events", "web")
	require.Equal(t, ExitOK, code, stderr)
	require.Contains(t, stdout, "FailedScheduling")
	require.Contains(t, stdout, "Insufficient memory")
}
