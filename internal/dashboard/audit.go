package dashboard

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrllog "sigs.k8s.io/controller-runtime/pkg/log"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/apitokens"
	"github.com/degoke/geass/pkg/audit"
)

// The audit log says who changed what. Every request goes through withAudit, and every one that is not a plain read is
// recorded, so a route that is added later is recorded without a call in its handler: audit_routes.go only gives it a name.
// A record is made of names (the person, the route, the resource, the fields that were sent) and never of a value.
//
// Hosted Geass keeps the records in geass-auth's database, where neither a customer nor a dashboard user can change them.
// A cluster without geass-auth writes them to the operator's log.

// auditEntry is what is known so far about the request that is being handled.
type auditEntry struct {
	record audit.Record
	// method and path are the request as the dashboard's routes see it, after the v1 API's was turned into one.
	method, path string
	query        url.Values
	form         *formNames
	// route says what the request does; nil is a request that is recorded only when it is refused.
	route *auditAction
	// opened is set when the request became a terminal.
	opened time.Time
}

type auditEntryKey struct{}

func auditEntryOf(ctx context.Context) *auditEntry {
	entry, _ := ctx.Value(auditEntryKey{}).(*auditEntry)
	return entry
}

// auditRecorder sends the records of this dashboard to where they are kept.
func (s *Server) auditRecorder() *audit.Recorder {
	s.auditOnce.Do(func() {
		if s.Audit == nil {
			s.Audit = &audit.Recorder{Log: ctrllog.Log.WithName("audit")}
			if remote := s.remote(); remote != nil {
				s.Audit.Store = remote
			}
		}
	})
	return s.Audit
}

// auditResponseWriter tells when a request becomes a terminal, which stays open long after it started.
type auditResponseWriter struct {
	dashboardResponseWriter
	hijacked func()
}

func (w *auditResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := w.dashboardResponseWriter.Hijack()
	if err == nil {
		w.hijacked()
	}
	return conn, rw, err
}

// withAudit records what a request did once it is done. It is in front of the v1 API and of authentication, which tell it
// what the request is and who made it (auditRequest, auditSession, auditToken).
func (s *Server) withAudit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entry := &auditEntry{record: audit.Record{Time: time.Now(), SourceIP: clientIP(r)}}
		out := &auditResponseWriter{dashboardResponseWriter: dashboardResponseWriter{ResponseWriter: w}}
		out.hijacked = func() { s.auditOpened(entry) }
		finished := false
		defer func() {
			status := out.statusCode()
			if !finished {
				status = http.StatusInternalServerError
			}
			s.auditDone(entry, status, out.Header().Get("Location"))
		}()
		next.ServeHTTP(out, r.WithContext(context.WithValue(r.Context(), auditEntryKey{}, entry)))
		finished = true
	})
}

// auditRequest notes the request as the dashboard's routes see it. The names of its form fields are read as the handler
// reads the body; the values are not kept.
func auditRequest(r *http.Request) {
	entry := auditEntryOf(r.Context())
	if entry == nil {
		return
	}
	entry.method, entry.path, entry.query = r.Method, r.URL.Path, r.URL.Query()
	entry.route = auditActionOf(entry.method, entry.path, entry.query)
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if entry.route != nil && r.Body != nil && mediaType == "application/x-www-form-urlencoded" {
		entry.form = &formNames{body: r.Body, keep: entry.route.keep}
		r.Body = entry.form
	}
}

// auditSession notes the person who makes a request. A token's session is the token, which auditToken noted.
func auditSession(r *http.Request, session *dashboardSessionInfo) {
	entry := auditEntryOf(r.Context())
	if entry == nil || session == nil || entry.record.ActorType != "" {
		return
	}
	entry.record.ActorType, entry.record.Actor = audit.ActorUser, session.Username
	entry.record.ActorID = strings.TrimPrefix(session.Identity, geassAuthIdentity)
	entry.record.Channel = audit.ChannelDashboard
	if session.viaToken || oidcBearerFromRequest(r) != nil {
		entry.record.Channel = programChannel(r)
	}
}

// auditToken notes the API token that makes a request, by its ID and name.
func auditToken(ctx context.Context, record *apitokens.Record, channel string) {
	entry := auditEntryOf(ctx)
	if entry == nil || record == nil {
		return
	}
	entry.record.ActorType, entry.record.ActorID, entry.record.Actor = audit.ActorToken, record.ID, record.Name
	entry.record.Channel = channel
	entry.record.Project, entry.record.Environment = record.Project, record.Environment
}

// programChannel is how a request with a token was made. The command line and the MCP server say who they are in the
// User-Agent, which any other program could copy: it says which tool was used, and proves nothing.
func programChannel(r *http.Request) string {
	agent := r.UserAgent()
	switch {
	case strings.HasPrefix(agent, "geass-mcp/"):
		return audit.ChannelMCP
	case strings.HasPrefix(agent, "geass-cli/"):
		return audit.ChannelCLI
	}
	return audit.ChannelAPI
}

// auditTarget names what a request made or changed, for a handler that learns the name itself.
func auditTarget(ctx context.Context, kind, name string) {
	if entry := auditEntryOf(ctx); entry != nil {
		entry.record.TargetKind, entry.record.Target = kind, audit.Name(name)
	}
}

// auditSignIn notes the user that someone signed in as, or tried to. A name that is no user's is not noted: people type
// their password in the wrong field.
func auditSignIn(ctx context.Context, username string) {
	if entry := auditEntryOf(ctx); entry != nil {
		entry.record.ActorType, entry.record.Actor, entry.record.Channel = audit.ActorUser, username, audit.ChannelDashboard
	}
}

// auditResource finds the project of the resource a request is about, before the request may delete it. It reads as the
// caller, so a record never says more about a resource than its caller may see.
func (s *Server) auditResource(r *http.Request) {
	entry := auditEntryOf(r.Context())
	if entry == nil || entry.route == nil || s.Client == nil {
		return
	}
	kind, name := entry.route.targetOf(entry)
	if name == "" {
		return
	}
	key := client.ObjectKey{Name: name, Namespace: systemNamespace}
	switch kind {
	case kindApps:
		var app geassv1alpha1.GeassApp
		if s.Client.Get(r.Context(), key, &app) == nil {
			entry.record.Project, entry.record.Environment = app.Spec.Project, string(app.Spec.Environment)
		}
	case kindDatabases:
		var db geassv1alpha1.GeassDatabase
		if s.Client.Get(r.Context(), key, &db) == nil {
			entry.record.Project, entry.record.Environment = db.Spec.Project, string(db.Spec.Environment)
		}
	case kindLogicalDatabases:
		var db geassv1alpha1.GeassLogicalDatabase
		if s.Client.Get(r.Context(), key, &db) == nil {
			entry.record.Project, entry.record.Environment = db.Spec.Project, string(db.Spec.Environment)
		}
	case kindObjectStores:
		var store geassv1alpha1.GeassObjectStore
		if s.Client.Get(r.Context(), key, &store) == nil {
			entry.record.Project, entry.record.Environment = store.Spec.Project, string(store.Spec.Environment)
		}
	}
}

// auditOpened records a terminal as it opens, not when it closes.
func (s *Server) auditOpened(entry *auditEntry) {
	entry.opened = time.Now()
	if entry.route != nil && entry.record.ActorType != "" {
		s.addAudit(entry.complete(http.StatusSwitchingProtocols, ""))
	}
}

func (s *Server) auditDone(entry *auditEntry, status int, location string) {
	// A request of someone who is not known is refused with 401 and changes nothing. Recording it would let anyone on the
	// internet write in the log.
	if entry.record.ActorType == "" {
		return
	}
	if entry.route == nil {
		if status != http.StatusForbidden {
			return
		}
		entry.route = refusedRead(entry.path)
	}
	record := entry.complete(status, location)
	if !entry.opened.IsZero() {
		record.Time, record.Action = time.Now(), actionTerminalClose
		record.Detail = "Open for " + time.Since(entry.opened).Round(time.Second).String()
	}
	s.addAudit(record)
}

func (s *Server) addAudit(record audit.Record) {
	if s.remote() != nil {
		record.Organization = s.remote().organization
	}
	s.auditRecorder().Add(record)
}

// complete is the record of a request that is done.
func (e *auditEntry) complete(status int, location string) audit.Record {
	record := e.record
	record.Action, record.Status, record.Result = e.route.name, status, audit.ResultOf(status)
	// A page's form is answered with a redirect, which carries the error when there was one.
	if status >= 300 && status < 400 {
		if to, err := url.Parse(location); err == nil && (to.Query().Has(dashboardLiteralError) || to.Query().Get("probe") == dashboardLiteralError) {
			record.Result = audit.Failed
		}
	}
	if record.TargetKind == "" {
		record.TargetKind, record.Target = e.route.targetOf(e)
	}
	if record.Project == "" {
		record.Project = e.value(formProject)
		if record.TargetKind == kindProjects {
			record.Project = record.Target
		}
	}
	if record.Environment == "" {
		record.Environment = e.value(formEnvironment)
	}
	if e.form != nil {
		record.Fields = e.form.known()
	}
	return record
}

// value is a name that was sent in a form or an address, for the few fields that hold one.
func (e *auditEntry) value(field string) string {
	if e.form != nil {
		if value := audit.Name(e.form.kept[field]); value != "" {
			return value
		}
	}
	return audit.Name(e.query.Get(field))
}

// auditGitHubBuild records a build that a push to GitHub started. No person of Geass's asked for it.
func (s *Server) auditGitHubBuild(ctx context.Context, app *geassv1alpha1.GeassApp) {
	entry := auditEntryOf(ctx)
	if entry == nil {
		return
	}
	s.addAudit(audit.Record{
		Time: time.Now(), ActorType: audit.ActorSystem, Actor: "GitHub", Channel: audit.ChannelGitHub, Action: "apps.build", SourceIP: entry.record.SourceIP,
		TargetKind: kindApps, Target: app.Name, Project: app.Spec.Project, Environment: string(app.Spec.Environment),
		Result: audit.Succeeded, Status: http.StatusOK,
	})
}

// formNames reads a form as its handler does, and keeps the names of the fields. A value goes past and is dropped, but
// for those of the fields in keep, which name a resource.
type formNames struct {
	body  io.ReadCloser
	keep  map[string]bool
	names []string
	seen  map[string]bool
	kept  map[string]string

	name, value []byte
	inValue     bool
	long        bool
}

const (
	maxFieldName  = 64
	maxKeptValue  = 600
	maxFieldNames = 100
)

func (f *formNames) Read(p []byte) (int, error) {
	n, err := f.body.Read(p)
	for _, c := range p[:n] {
		switch {
		case c == '&':
			f.end()
		case c == '=' && !f.inValue:
			f.inValue = true
		case f.inValue:
			if f.keep[string(f.name)] && len(f.value) <= maxKeptValue {
				f.value = append(f.value, c)
			}
		case len(f.name) < maxFieldName:
			f.name = append(f.name, c)
		default:
			f.long = true
		}
	}
	if err != nil {
		f.end()
	}
	return n, err
}

func (f *formNames) Close() error { return f.body.Close() }

func (f *formNames) end() {
	name := string(f.name)
	if f.long {
		name = otherField
	}
	if name != "" && !f.seen[name] && len(f.names) < maxFieldNames {
		if f.seen == nil {
			f.seen = map[string]bool{}
		}
		f.seen[name] = true
		f.names = append(f.names, name)
	}
	if f.keep[name] && len(f.value) <= maxKeptValue {
		if value, err := url.QueryUnescape(string(f.value)); err == nil {
			if f.kept == nil {
				f.kept = map[string]string{}
			}
			f.kept[name] = value
		}
	}
	f.name, f.value, f.inValue, f.long = f.name[:0], f.value[:0], false, false
}

// known is the fields that were sent, of those Geass has. Anyone can send a field of any name, even one that is a
// password, so one that Geass does not know is only said to be there.
func (f *formNames) known() []string {
	var out []string
	other := false
	for _, name := range f.names {
		switch {
		case auditFieldNames[name]:
			out = append(out, name)
		case !auditFieldsLeftOut[name]:
			other = true
		}
	}
	if other {
		out = append(out, otherField)
	}
	return out
}

// ---- the store ----

// Append stores records in the organization's log in geass-auth.
func (t *remoteTokens) Append(ctx context.Context, _ string, records []audit.Record) error {
	status, err := t.callPath(ctx, "/internal/audit/append", map[string]any{"records": records}, nil)
	if status == http.StatusBadRequest {
		return fmt.Errorf("%w: %w", audit.ErrRefused, err)
	}
	return err
}

// auditQuery is which records to read, newest first.
type auditQuery struct {
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	Actor   string `json:"actor,omitempty"`
	Action  string `json:"action,omitempty"`
	Project string `json:"project,omitempty"`
	Result  string `json:"result,omitempty"`
	Cursor  string `json:"cursor,omitempty"`
	Limit   int    `json:"limit,omitempty"`
}

type auditPage struct {
	Records []audit.Record `json:"records"`
	Cursor  string         `json:"cursor"`
}

func (t *remoteTokens) auditPage(ctx context.Context, query auditQuery) (page auditPage, status int, err error) {
	status, err = t.callPath(ctx, "/internal/audit/list", query, &page)
	return page, status, err
}

// auditShutdown is how long a dashboard that ends waits for its last records to be stored. What is left then is written to
// the log. The pod has 10 seconds to end (config/manager/manager.yaml).
const auditShutdown = 5 * time.Second
