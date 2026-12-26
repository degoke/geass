package cli

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func auditStub(queries *[]string) *computeStub {
	stub := newComputeStub()
	stub.on("GET /audit-records", func(w http.ResponseWriter, req sentRequest) {
		*queries = append(*queries, req.query)
		reply(w, 200, map[string]any{"cursor": "more", "items": []map[string]any{
			{"id": "1", "time": "2026-12-01T10:00:00Z", "actor": "ada@acme.dev", "channel": "dashboard", "action": "apps.deploy", "targetKind": "apps", "target": "web", "result": "succeeded"},
		}})
	})
	stub.on("GET /audit-records/export", func(w http.ResponseWriter, req sentRequest) {
		*queries = append(*queries, req.query)
		_, _ = w.Write([]byte("time,actor\n"))
	})
	return stub
}

func TestTheAuditLogIsShown(t *testing.T) {
	var queries []string
	h := newHarness(t, auditStub(&queries).handler(t))
	h.signedIn(t, "payments", "")

	code, stdout, stderr := h.run("audit-log", "--action", "apps", "--result", "succeeded")
	require.Equal(t, ExitOK, code, stderr)
	require.Regexp(t, `ada@acme.dev\s+dashboard\s+apps.deploy\s+apps web\s+succeeded`, stdout)
	require.Contains(t, stderr, "older records")
	require.Equal(t, "action=apps&limit=50&result=succeeded", queries[0], "the saved project does not hide the rest")

	code, _, _ = h.run("audit-log", "--result", "maybe")
	require.Equal(t, ExitUsage, code)
	code, stdout, _ = h.run("audit-log", "--export", "csv", "--project", "p1")
	require.Equal(t, ExitOK, code)
	require.Equal(t, "time,actor\n", stdout)
	require.Equal(t, "format=csv&project=p1", queries[1])
}
