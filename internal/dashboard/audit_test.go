package dashboard

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/go-logr/logr/funcr"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	ctrllog "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/degoke/geass/pkg/audit"
	"github.com/degoke/geass/pkg/frontdoor"
)

type auditMemory struct {
	mu      sync.Mutex
	records []audit.Record
	err     error
}

func (m *auditMemory) Append(_ context.Context, _ string, records []audit.Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	m.records = append(m.records, records...)
	return nil
}

func (m *auditMemory) all() []audit.Record {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.records)
}

// auditLog collects the records of a dashboard, whose store is in memory.
func auditLog(srv *Server) *auditMemory {
	store := &auditMemory{}
	srv.Audit = &audit.Recorder{Store: store, Log: logr.Discard()}
	return store
}

// next is the only record with an action, which is stored after the answer.
func (m *auditMemory) next(t *testing.T, action string) audit.Record {
	t.Helper()
	var found []audit.Record
	require.Eventually(t, func() bool {
		found = nil
		for _, record := range m.all() {
			if record.Action == action {
				found = append(found, record)
			}
		}
		return len(found) > 0
	}, 5*time.Second, 5*time.Millisecond, "no record of %s", action)
	require.Len(t, found, 1)
	return found[0]
}

func TestAChangeIsRecordedWithWhoWhatAndWhere(t *testing.T) {
	f := newTokenFixture(t)
	log := auditLog(f.srv)
	req := postForm("/api/apps/api-prod/scale", url.Values{"replicas": {"3"}})
	req.RemoteAddr = "10.0.0.7:4000"
	req.Header.Set("X-Forwarded-For", "198.51.100.1, 203.0.113.5")

	require.Less(t, f.asAdmin(t, req).Code, 400)

	record := log.next(t, "apps.scale")
	require.NotEmpty(t, record.ID)
	require.WithinDuration(t, time.Now(), record.Time, time.Minute)
	require.Equal(t, audit.Record{
		ID: record.ID, Time: record.Time, ActorType: "user", Actor: "admin", Channel: "dashboard", Action: "apps.scale", TargetKind: "apps", Target: "api-prod",
		Project: testProjectName, Environment: "production", Result: "succeeded", Status: record.Status, SourceIP: "203.0.113.5", Fields: []string{"replicas"},
	}, record)
}

func TestTheAddressOfAPublicCallerIsNotTheOneItClaims(t *testing.T) {
	f := newTokenFixture(t)
	log := auditLog(f.srv)
	req := postForm("/api/apps/api-prod/scale", url.Values{"replicas": {"3"}})
	req.RemoteAddr = "198.51.100.77:4000"
	req.Header.Set("X-Forwarded-For", "203.0.113.5")
	f.asAdmin(t, req)
	require.Equal(t, "198.51.100.77", log.next(t, "apps.scale").SourceIP)
}

func TestProgramsAreRecordedByTheirToken(t *testing.T) {
	f := newTokenFixture(t)
	token := f.workspaceToken(t, "admin")
	for agent, channel := range map[string]string{"": "api", "curl/8": "api", "geass-cli/v1": "cli", "geass-mcp/v1": "mcp"} {
		log := auditLog(f.srv)
		req := jsonRequest(token, http.MethodPatch, "/api/v1/apps/api-prod", map[string]any{"displayName": "API"})
		req.Header.Set("User-Agent", agent)
		f.do(req)
		record := log.next(t, "apps.update")
		require.Equal(t, []string{"token", "ci", channel}, []string{record.ActorType, record.Actor, record.Channel})
		require.NotEmpty(t, record.ActorID)
		require.NotContains(t, token, record.Actor+record.ActorID)
		require.Contains(t, record.Fields, "displayName")
	}
}

func TestAPersonAtTheConsoleIsRecordedByTheirAccount(t *testing.T) {
	f := newTokenFixture(t)
	f.srv.frontDoorKey, f.srv.frontDoorOrg = frontdoor.Key("internal", "org-a"), "org-a"
	for via, channel := range map[string]string{"": "dashboard", frontdoor.ViaToken: "cli"} {
		log := auditLog(f.srv)
		token, err := frontdoor.Sign(f.srv.frontDoorKey, frontdoor.Claims{UserID: "u1", Email: "ada@acme.dev", Organization: "org-a", Role: "admin", Via: via}, time.Now())
		require.NoError(t, err)
		req := postForm("/api/projects/create", url.Values{})
		req.Header.Set(frontdoor.Header, token)
		req.Header.Set("User-Agent", "geass-cli/v1")
		rec := f.do(req)
		record := log.next(t, "projects.create")
		require.Equal(t, []string{"user", "u1", "ada@acme.dev", channel}, []string{record.ActorType, record.ActorID, record.Actor, record.Channel})
		if rec.Code == http.StatusCreated {
			require.Contains(t, rec.Body.String(), record.Target, "the name that Geass gave the project")
			require.Equal(t, record.Target, record.Project)
		}
	}
}

func TestRefusedAttemptsAreRecordedAndPlainReadsAreNot(t *testing.T) {
	f := newTokenFixture(t)
	viewer, project := f.workspaceToken(t, "viewer"), f.projectToken(t, "production")
	log := auditLog(f.srv)

	require.Equal(t, http.StatusForbidden, f.do(bearer(viewer, http.MethodPost, "/api/apps/api-prod/deploy", url.Values{})).Code)
	record := log.next(t, "apps.deploy")
	require.Equal(t, []any{"refused", 403, "api-prod"}, []any{record.Result, record.Status, record.Target})

	require.Equal(t, http.StatusForbidden, f.do(bearer(project, http.MethodGet, "/api/v1/databases/main/connection?reveal=true", nil)).Code)
	require.Equal(t, "refused", log.next(t, "databases.connection.reveal").Result)

	require.Equal(t, http.StatusForbidden, f.do(bearer(viewer, http.MethodGet, "/api/v1/audit-records", nil)).Code)
	require.Equal(t, "refused", log.next(t, "audit-records.read").Result)

	before := len(log.all())
	require.Equal(t, http.StatusOK, f.do(bearer(viewer, http.MethodGet, "/api/v1/apps", nil)).Code)
	require.Equal(t, http.StatusUnauthorized, f.do(bearer("gsw_00000000_nothing", http.MethodPost, "/api/apps/api-prod/deploy", url.Values{})).Code)
	require.Equal(t, http.StatusUnauthorized, f.do(postForm("/api/apps/api-prod/deploy", url.Values{})).Code)
	time.Sleep(20 * time.Millisecond)
	require.Len(t, log.all(), before, "a read, and a caller nobody knows")
}

func TestARouteThatNobodyNamedIsRecorded(t *testing.T) {
	f := newTokenFixture(t)
	log := auditLog(f.srv)
	f.asAdmin(t, postForm("/api/something/new", url.Values{"unheardOf": {"x"}}))
	record := log.next(t, "unlisted")
	require.Equal(t, "failed", record.Result)
}

func TestAPanicIsAFailedRequest(t *testing.T) {
	srv := &Server{Client: newFakeClient()}
	log := auditLog(srv)
	handler := srv.withAudit(srv.withAuth(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		panic(http.ErrAbortHandler)
	})))
	require.Panics(t, func() {
		handler.ServeHTTP(httptest.NewRecorder(), withAdminSession(t, srv, postForm("/api/apps/web/deploy", url.Values{})))
	})
	require.Equal(t, "failed", log.next(t, "apps.deploy").Result)
}

func TestAFormThatIsAnsweredWithAnErrorPageFailed(t *testing.T) {
	entry := &auditEntry{route: &auditAction{name: "apps.update"}}
	require.Equal(t, "failed", entry.complete(http.StatusSeeOther, "/apps/web?error=no").Result)
	require.Equal(t, "succeeded", entry.complete(http.StatusSeeOther, "/apps/web").Result)
	require.Equal(t, "failed", entry.complete(http.StatusConflict, "").Result)
}

// planted is in every place of a request that can hold a secret. No record and no line of the log may have it.
const planted = "Pl4nted-S3cret"

func TestNoSecretReachesARecordOrTheLog(t *testing.T) {
	var mu sync.Mutex
	var lines strings.Builder
	logger := funcr.New(func(_, args string) {
		mu.Lock()
		defer mu.Unlock()
		lines.WriteString(args + "\n")
	}, funcr.Options{Verbosity: 5})

	f := newTokenFixture(t)
	token := f.workspaceToken(t, "admin")
	store := &auditMemory{}
	f.srv.Audit = &audit.Recorder{Store: store, Log: logger}
	handler := logDashboardRequests(f.handler)
	do := func(req *http.Request) {
		handler.ServeHTTP(httptest.NewRecorder(), req.WithContext(ctrllog.IntoContext(req.Context(), logger)))
	}

	// Every operation, with a secret in each of its fields, in a field that Geass does not have, and as a field's name.
	sent := 0
	for _, operation := range v1Operations {
		if operation.Method == http.MethodGet || operation.Path == "/users/sign-out-all" || strings.HasPrefix(operation.Path, "/tokens") ||
			auditNotRecorded[strings.TrimPrefix(operation.Path, "/")] {
			continue
		}
		body := map[string]any{"unknown": planted, planted: "x", "value": planted, "query": "select '" + planted + "'", "password": planted}
		for _, field := range operation.Fields {
			// These name what is made, and are in a record because they do.
			if !slices.Contains([]string{"name", "project", "environment", "username"}, field.Name) {
				body[field.Name] = planted
			}
		}
		do(jsonRequest(token, operation.Method, probePath(operation.Path), body))
		sent++
	}
	for path, form := range map[string]url.Values{
		"/api/apps/api-prod/config/set":  {"key": {"API_KEY"}, "value": {planted}},
		"/api/apps/api-prod/config/raw":  {"raw": {"API_KEY=" + planted}},
		"/api/apps/api-prod/secrets/set": {"key": {"API_KEY"}, "sealedKey": {planted}, "value": {planted}},
		"/api/databases/main/query":      {"query": {"select '" + planted + "'"}},
		"/api/connections/create":        {"provider": {"aws"}, "accessKeyId": {planted}, "secretAccessKey": {planted}},
	} {
		do(withAdminSession(t, f.srv, postForm(path, form)))
		sent++
	}
	do(postForm("/api/login", url.Values{"username": {"admin"}, "password": {planted}}))
	do(postForm("/api/login", url.Values{"username": {planted}, "password": {"x"}}))
	f.srv.Audit.Close(5 * time.Second)

	records := store.all()
	require.GreaterOrEqual(t, len(records), sent, "each request has a record")
	raw, err := json.Marshal(records)
	require.NoError(t, err)
	require.NotContains(t, string(raw), planted)
	require.NotContains(t, string(raw), token)
	require.NotContains(t, string(raw), "API_KEY", "a variable's name is not recorded")
	mu.Lock()
	defer mu.Unlock()
	require.NotEmpty(t, lines.String())
	require.NotContains(t, lines.String(), planted)
	require.NotContains(t, lines.String(), token)
}

func TestAStoreThatDoesNotAnswerChangesNothingForThePerson(t *testing.T) {
	f := newTokenFixture(t)
	log := auditLog(f.srv)
	log.err = errors.New("down")
	started := time.Now()
	rec := f.asAdmin(t, postForm("/api/apps/api-prod/scale", url.Values{"replicas": {"3"}}))
	require.Less(t, rec.Code, 400, rec.Body.String())
	require.Less(t, time.Since(started), 5*time.Second)
}

func TestSigningInWithAPasswordIsRecorded(t *testing.T) {
	f := newTokenFixture(t)
	log := auditLog(f.srv)
	f.asAdmin(t, postForm("/api/login", url.Values{"username": {"admin"}, "password": {"wrong"}}))
	record := log.next(t, "auth.sign-in")
	require.Equal(t, []string{"admin", "failed"}, []string{record.Actor, record.Result})

	log = auditLog(f.srv)
	f.asAdmin(t, postForm("/api/logout", url.Values{}))
	require.Equal(t, "admin", log.next(t, "auth.sign-out").Actor)
}

func TestADeployHookIsRecordedByItsNameAndNotItsAddress(t *testing.T) {
	f := newHookFixture(t)
	token := f.make(t, "web-git")
	log := auditLog(f.srv)
	require.Equal(t, http.StatusOK, f.call(token).Code)
	record := log.next(t, "apps.deploy-hook")
	require.Equal(t, []string{"token", "hook for web-git", "deploy-hook", "web-git", testProjectName, "203.0.113.20"},
		[]string{record.ActorType, record.Actor, record.Channel, record.Target, record.Project, record.SourceIP})
	require.NotContains(t, fmt.Sprintf("%+v", log.all()), token)
}

func TestATerminalIsRecordedWhenItOpensAndWhenItCloses(t *testing.T) {
	srv, _ := consoleWSServer(t, (&echoShell{}).run, activeConsoleSession("s1"))
	log := auditLog(srv)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { mux.ServeHTTP(w, withAdminSession(t, srv, r)) }))
	defer server.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/api/apps/web/console/ws?session=s1", http.Header{"Origin": {server.URL}})
	require.NoError(t, err)

	record := log.next(t, "apps.console.open")
	require.Equal(t, []any{"web", testProjectName, "succeeded", 101}, []any{record.Target, record.Project, record.Result, record.Status})
	require.Empty(t, record.Fields)
	require.NotContains(t, fmt.Sprintf("%+v", record), "s1")
	require.NoError(t, conn.Close())
	require.Contains(t, log.next(t, "apps.console.close").Detail, "Open for ")
}

// ---- reading the log ----

// newAuditAPIFixture is a hosted dashboard whose geass-auth holds the records of its own organization.
func newAuditAPIFixture(t *testing.T, pages ...auditPage) (f tokenFixture, admin string, asked *[]auditQuery) {
	t.Helper()
	f, keys := newRemoteTokenFixture(t)
	asked = &[]auditQuery{}
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/audit/append" {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		if r.URL.Path != "/internal/audit/list" {
			keys.ServeHTTP(w, r)
			return
		}
		require.Equal(t, "Bearer "+fakeCredential, r.Header.Get("Authorization"))
		require.Equal(t, fakeOrg, r.Header.Get("X-Geass-Organization"))
		var query auditQuery
		require.NoError(t, json.NewDecoder(r.Body).Decode(&query))
		mu.Lock()
		defer mu.Unlock()
		*asked = append(*asked, query)
		if len(*asked) > len(pages) {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(pages[len(*asked)-1])
	}))
	t.Cleanup(server.Close)
	f.srv.remote().url = server.URL
	return f, f.workspaceToken(t, "admin"), asked
}

func TestOnlyAnAdminReadsTheAuditLog(t *testing.T) {
	f, admin, asked := newAuditAPIFixture(t, auditPage{Records: []audit.Record{{ID: "1", Action: "apps.deploy", Result: "succeeded"}}, Cursor: "next"})
	for _, token := range []string{f.workspaceToken(t, "viewer"), f.workspaceToken(t, "observer"), f.projectToken(t, "production")} {
		for _, path := range []string{"/api/v1/audit-records", "/api/v1/audit-records/export"} {
			require.Equal(t, http.StatusForbidden, f.do(bearer(token, http.MethodGet, path, nil)).Code)
		}
	}
	require.Equal(t, http.StatusUnauthorized, f.do(httptest.NewRequest(http.MethodGet, "/api/v1/audit-records", nil)).Code)
	require.Empty(t, *asked)
	require.Equal(t, scopePlatform, routeScopeOf(http.MethodGet, "/api/v1/audit-records"))

	rec := f.do(bearer(admin, http.MethodGet, "/api/v1/audit-records?actor=ada&action=apps&project=p&result=failed&from=2026-01-01T01:00:00%2B01:00&limit=20&cursor=c", nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), `"cursor":"next"`)
	require.Equal(t, []auditQuery{{From: "2026-01-01T00:00:00Z", Actor: "ada", Action: "apps", Project: "p", Result: "failed", Cursor: "c", Limit: 20}}, *asked)

	for _, query := range []string{"result=x", "from=yesterday", "limit=0", "limit=100000", "actor=" + strings.Repeat("a", 400)} {
		require.Equal(t, http.StatusBadRequest, f.do(bearer(admin, http.MethodGet, "/api/v1/audit-records?"+query, nil)).Code, query)
	}
}

func TestAClusterWithoutAStoreSaysWhereItsRecordsAre(t *testing.T) {
	f := newTokenFixture(t)
	rec := f.do(bearer(f.workspaceToken(t, "admin"), http.MethodGet, "/api/v1/audit-records", nil))
	require.Equal(t, http.StatusConflict, rec.Code)
	require.Contains(t, rec.Body.String(), "operator's log")
}

func TestTheExportHasEveryPageAndNoFormula(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	pages := []auditPage{
		{Records: []audit.Record{{ID: "2", Time: at, Actor: `=HYPERLINK("http://x")`, Action: "apps.deploy", Status: 200, Fields: []string{"a", "b"}}}, Cursor: "c1"},
		{Records: []audit.Record{{ID: "1", Time: at, Actor: "@SUM(1)", Action: "apps.update", Target: "-1+2", Detail: "+1"}}},
	}
	f, admin, asked := newAuditAPIFixture(t, pages...)
	rec := f.do(bearer(admin, http.MethodGet, "/api/v1/audit-records/export?project=p", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "text/csv; charset=utf-8", rec.Header().Get("Content-Type"))
	require.Contains(t, rec.Header().Get("Content-Disposition"), ".csv")
	rows, err := csv.NewReader(rec.Body).ReadAll()
	require.NoError(t, err)
	require.Len(t, rows, 3)
	require.Equal(t, auditColumns, rows[0])
	require.Equal(t, `'=HYPERLINK("http://x")`, rows[1][1])
	require.Equal(t, []string{"'@SUM(1)", "'-1+2", "'+1"}, []string{rows[2][1], rows[2][7], rows[2][14]})
	require.Equal(t, []string{"", "c1"}, []string{(*asked)[0].Cursor, (*asked)[1].Cursor})
	require.Equal(t, "p", (*asked)[1].Project)

	f, admin, _ = newAuditAPIFixture(t, pages...)
	rec = f.do(bearer(admin, http.MethodGet, "/api/v1/audit-records/export?format=jsonl", nil))
	require.Len(t, strings.Split(strings.TrimSpace(rec.Body.String()), "\n"), 2)

	f, admin, _ = newAuditAPIFixture(t, pages[0])
	require.PanicsWithValue(t, http.ErrAbortHandler, func() { f.do(bearer(admin, http.MethodGet, "/api/v1/audit-records/export", nil)) },
		"a part of the log is not taken for all of it")
}
