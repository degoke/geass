package dashboard

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrllog "sigs.k8s.io/controller-runtime/pkg/log"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/apitokens"
	"github.com/degoke/geass/pkg/platform"
)

// apiTokensSecretName holds the records of every API token, one key per token id.
const apiTokensSecretName = "geass-api-tokens"

// tokenUseRecordInterval limits how often "last used" is written back for a busy token.
const tokenUseRecordInterval = 10 * time.Minute

var (
	errTokenNotFound = errors.New("token was not found")
	errTooManyTokens = errors.New("too many API tokens; revoke some before creating more")
	errHookExists    = errors.New("this service already has a deploy hook; delete it to make a new one")
	// errTokenScopeWider is what a person is told who asks for a token that acts beyond where they work.
	errTokenScopeWider = errors.New("a token acts where its maker works, or in less; only a platform administrator can make one for another organization")
	errInvalidToken    = errors.New("invalid or expired API token")
	errTokensViewOnly  = errors.New("API tokens can only be managed from the dashboard by an admin")
)

type apiTokenContextKey struct{}

// tokenFromRequest returns the API token that authenticated this request, or nil for browser sessions.
func tokenFromRequest(r *http.Request) *apitokens.Record {
	record, _ := r.Context().Value(apiTokenContextKey{}).(*apitokens.Record)
	return record
}

// tokenSession is how a token appears to code that only knows about dashboard sessions.
func tokenSession(record *apitokens.Record) *dashboardSessionInfo {
	return &dashboardSessionInfo{
		Username:  "token:" + record.Name,
		Role:      record.Role,
		CanMutate: record.Role == apitokens.RoleAdmin,
		// A token made for an organization acts for it. One that names none is install-wide, as every token was before
		// organizations existed, and acts for the platform. A project token takes the organization of its project
		// (see tenantOfSession).
		PlatformAdmin: record.Scope != apitokens.ScopeProject && record.Org == "",
		Org:           record.Org,
		Workspace:     record.Workspace,
		// An observer is shut out of nothing that only reads. Everything it can reach it can only look at:
		// writes are refused for it (it cannot mutate), whatever it asks.
		CanReadSensitive: record.Role == apitokens.RoleAdmin || record.Role == apitokens.RoleObserver,
	}
}

const (
	// websocketProtocol is the subprotocol the terminal speaks. A browser that offers the API token as one (below) must be
	// answered with one of the protocols it offered, or it closes the connection, so this is the one the server picks.
	websocketProtocol = "geass.v1"
	// websocketBearerPrefix marks the subprotocol that carries an API token. A browser cannot set Authorization on a
	// WebSocket, so a page that works with a token (an embedded dashboard does) offers it as
	// `geass.bearer.<token>` next to websocketProtocol.
	websocketBearerPrefix = "geass.bearer."
)

// websocketBearer returns the API token a WebSocket upgrade carries as a subprotocol. It reads nothing from any other
// request, so a token cannot be passed this way to a route that is not a terminal's socket, and the terminal is
// reached under the same rules as with an Authorization header (a viewer's token is refused it, and a revoked one stops
// a socket that is open).
func websocketBearer(r *http.Request) (token string, presented bool) {
	if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/ws") || !websocket.IsWebSocketUpgrade(r) {
		return "", false
	}
	for _, protocol := range websocket.Subprotocols(r) {
		if token, found := strings.CutPrefix(protocol, websocketBearerPrefix); found {
			return token, true
		}
	}
	return "", false
}

// bearerToken returns the credential of an "Authorization: Bearer" header, or of the subprotocol of a terminal's
// WebSocket (see websocketBearer). presented is true when the header names the Bearer scheme at all, even with an
// empty credential, so a bad token is never silently ignored in favour of a cookie.
func bearerToken(r *http.Request) (token string, presented bool) {
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	const scheme = "bearer"
	if len(header) < len(scheme) || !strings.EqualFold(header[:len(scheme)], scheme) {
		return websocketBearer(r)
	}
	rest := header[len(scheme):]
	if rest != "" && rest[0] != ' ' && rest[0] != '\t' {
		return "", false
	}
	return strings.TrimSpace(rest), true
}

// ---- storage ----

func loadAPITokens(secret *corev1.Secret) map[string]apitokens.Record {
	records := map[string]apitokens.Record{}
	for id, raw := range secret.Data {
		var record apitokens.Record
		if err := json.Unmarshal(raw, &record); err != nil || record.ID != id {
			continue
		}
		records[id] = record
	}
	return records
}

func (s *Server) listAPITokens(ctx context.Context) (map[string]apitokens.Record, error) {
	if remote := s.remote(); remote != nil {
		return remote.list(ctx)
	}
	secret := &corev1.Secret{}
	err := s.Client.Get(asSystem(ctx), client.ObjectKey{Name: apiTokensSecretName, Namespace: systemNamespace}, secret)
	if apierrors.IsNotFound(err) {
		return map[string]apitokens.Record{}, nil
	}
	if err != nil {
		return nil, err
	}
	return loadAPITokens(secret), nil
}

// mutateAPITokens applies mutate to the latest records and saves them when it reports a change. It
// retries when a concurrent request changed the Secret first, so parallel creates keep every token.
func (s *Server) mutateAPITokens(ctx context.Context, mutate func(records map[string]apitokens.Record) (bool, error)) error {
	if remote := s.remote(); remote != nil {
		return s.mutateRemoteTokens(ctx, remote, mutate)
	}
	key := client.ObjectKey{Name: apiTokensSecretName, Namespace: systemNamespace}
	return retry.RetryOnConflict(writeRetry, func() error {
		secret := &corev1.Secret{}
		err := s.Client.Get(asSystem(ctx), key, secret)
		exists := err == nil
		if err != nil && !apierrors.IsNotFound(err) {
			return err
		}
		records := loadAPITokens(secret)
		changed, err := mutate(records)
		if err != nil || !changed {
			return err
		}
		data := make(map[string][]byte, len(records))
		for id, record := range records {
			raw, err := json.Marshal(record)
			if err != nil {
				return err
			}
			data[id] = raw
		}
		if !exists {
			err := s.Client.Create(asSystem(ctx), &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace},
				Data:       data,
			})
			if apierrors.IsAlreadyExists(err) {
				return apierrors.NewConflict(schema.GroupResource{Resource: "secrets"}, key.Name, err)
			}
			return err
		}
		secret.Data = data
		return s.Client.Update(asSystem(ctx), secret)
	})
}

// mutateRemoteTokens applies mutate to geass-auth's keys. A hosted cluster's keys are only deleted this way: geass-auth
// makes them (createAPIToken), and keeps when each was last used.
func (s *Server) mutateRemoteTokens(ctx context.Context, remote *remoteTokens, mutate func(records map[string]apitokens.Record) (bool, error)) error {
	before, err := remote.list(ctx)
	if err != nil {
		return err
	}
	after := make(map[string]apitokens.Record, len(before))
	maps.Copy(after, before)
	changed, err := mutate(after)
	if err != nil || !changed {
		return err
	}
	var gone []string
	for id := range before {
		if _, kept := after[id]; !kept {
			gone = append(gone, id)
		}
	}
	for id := range after {
		if _, had := before[id]; !had {
			return errRemoteCreate
		}
	}
	return remote.delete(ctx, gone)
}

// createAPIToken stores a new token and returns it, once. A hosted cluster's keys are made by geass-auth, as the person
// with actorEmail. Elsewhere the token is made here, and the limits and the one deploy hook for each service checked.
func (s *Server) createAPIToken(ctx context.Context, request apitokens.Request, actorEmail string) (string, apitokens.Record, error) {
	if remote := s.remote(); remote != nil {
		// The same rules as a token made here decide its name, role, and scope.
		_, normalized, err := apitokens.New(request, time.Now())
		if err != nil {
			return "", apitokens.Record{}, err
		}
		request.Name, request.Role = normalized.Name, normalized.Role
		request.Scopes, request.Projects = normalized.Scopes, normalized.Projects
		records, err := remote.list(ctx)
		if err != nil {
			return "", apitokens.Record{}, err
		}
		if err := tokenLimits(records, request.Org, request.Scope, request.App); err != nil {
			return "", apitokens.Record{}, err
		}
		return remote.create(ctx, request, actorEmail)
	}
	token, record, err := apitokens.New(request, time.Now())
	if err != nil {
		return "", apitokens.Record{}, err
	}
	err = s.mutateAPITokens(ctx, func(records map[string]apitokens.Record) (bool, error) {
		if err := tokenLimits(records, record.Org, record.Scope, record.App); err != nil {
			return false, err
		}
		records[record.ID] = record
		return true, nil
	})
	return token, record, err
}

// tokenLimits says why one more token cannot be made: too many, or a second deploy hook for one service.
func tokenLimits(records map[string]apitokens.Record, org, scope, app string) error {
	if tooManyTokens(records, org) {
		return errTooManyTokens
	}
	if scope == apitokens.ScopeService {
		for _, existing := range records {
			if existing.Scope == apitokens.ScopeService && existing.App == app {
				return errHookExists
			}
		}
	}
	return nil
}

// ---- authentication ----

// authenticateAPIToken resolves a presented token to its stored record.
func (s *Server) authenticateAPIToken(ctx context.Context, presented string) (*apitokens.Record, error) {
	if remote := s.remote(); remote != nil {
		return remoteTokenOfScope(ctx, remote, presented, apitokens.ScopeWorkspace, apitokens.ScopeProject)
	}
	id, secret, scope, ok := apitokens.Parse(presented)
	// A deploy hook's secret is in a URL, where logs and proxies see it, so it is good for that URL and nothing
	// else: it is no credential for the API.
	if !ok || scope == apitokens.ScopeService {
		return nil, errInvalidToken
	}
	records, err := s.listAPITokens(ctx)
	if err != nil {
		return nil, err
	}
	record, found := records[id]
	now := time.Now()
	if !found || record.Scope != scope || !record.Matches(secret) || record.Expired(now) {
		return nil, errInvalidToken
	}
	s.recordTokenUse(ctx, record, now)
	return &record, nil
}

// remoteTokenOfScope checks a key with geass-auth, and takes it only for one of scopes, which its prefix must say too.
func remoteTokenOfScope(ctx context.Context, remote *remoteTokens, presented string, scopes ...string) (*apitokens.Record, error) {
	scope := scopeOfKey(presented)
	if !slices.Contains(scopes, scope) {
		return nil, errInvalidToken
	}
	record, err := remote.verify(ctx, presented)
	if err != nil {
		return nil, err
	}
	if record.Scope != scope {
		return nil, errInvalidToken
	}
	return record, nil
}

// recordTokenUse stores when a token was last used, at most once per interval. A failure to record
// must never fail the request that carries a valid token.
func (s *Server) recordTokenUse(ctx context.Context, record apitokens.Record, now time.Time) {
	if record.LastUsedAt != nil && now.Sub(*record.LastUsedAt) < tokenUseRecordInterval {
		return
	}
	if last, ok := s.tokenUsed.Load(record.ID); ok && now.Sub(last.(time.Time)) < tokenUseRecordInterval {
		return
	}
	s.tokenUsed.Store(record.ID, now)
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = s.mutateAPITokens(writeCtx, func(records map[string]apitokens.Record) (bool, error) {
		current, ok := records[record.ID]
		if !ok {
			return false, nil
		}
		current.LastUsedAt = &now
		records[record.ID] = current
		return true, nil
	})
}

// ---- project token access ----

// tokenRoute is an endpoint a project token may call. app is the service the request acts on, when it
// acts on one; the dashboard checks that service belongs to the token's project and environment.
type tokenRoute struct {
	app string
}

var (
	projectTokenAppReads  = map[string]bool{"logs": true, "runtime": true, "variables": true, "metrics": true, activityEvents: true, activityRuns: true}
	projectTokenAppWrites = map[string]bool{
		"deploy": true, "rollback": true, "scale": true, "retry-provision": true, "update": true,
		"build": true, "build/cancel": true,
		"config/set": true, "config/delete": true, "config/raw": true,
		"secrets/set": true, "secrets/delete": true, "env/delete": true,
	}
)

// projectTokenRoute is the complete list of what a project token can do. Everything not listed here,
// such as creating or deleting resources, the terminal, networking, and settings, is refused.
func projectTokenRoute(method, path string) (tokenRoute, bool) {
	if v1Path, found := strings.CutPrefix(path, v1Prefix); found {
		return projectTokenV1Route(method, v1Path)
	}
	switch {
	case method == http.MethodGet && (path == "/api/token" || path == "/api/token/services"):
		return tokenRoute{}, true
	case method == http.MethodPost && path == "/api/token/deploy":
		return tokenRoute{}, true
	}
	rest, found := strings.CutPrefix(path, "/api/apps/")
	if !found {
		return tokenRoute{}, false
	}
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) < 2 || parts[0] == "" {
		return tokenRoute{}, false
	}
	name, action := parts[0], strings.Join(parts[1:], "/")
	switch method {
	case http.MethodGet:
		deploymentLogs := len(parts) == 4 && parts[1] == "deployments" && parts[3] == "logs"
		runLogs := len(parts) == 4 && parts[1] == activityRuns && parts[3] == activityRunLogs
		if projectTokenAppReads[action] || deploymentLogs || runLogs {
			return tokenRoute{app: name}, true
		}
	case http.MethodPost:
		if projectTokenAppWrites[action] {
			return tokenRoute{app: name}, true
		}
	}
	return tokenRoute{}, false
}

// projectTokenV1Route is the part of the v1 API a project token can read that is answered by v1 itself rather
// than by a dashboard route (a service's logs among them, which v1 gives as structured lines). What the
// dashboard also offers (metrics, variables) is reached by its dashboard path, which the adapter rewrites v1
// requests to before they get here, so the list above covers those too. A mutation was rewritten before it
// got here as well.
func projectTokenV1Route(method, path string) (tokenRoute, bool) {
	if method != http.MethodGet && method != http.MethodHead {
		return tokenRoute{}, false
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	switch {
	case len(parts) == 1 && (parts[0] == "me" || parts[0] == "version" || parts[0] == kindApps):
		return tokenRoute{}, true
	case len(parts) >= 2 && parts[0] == kindApps:
		switch strings.Join(parts[2:], "/") {
		case "", "status", "deployments", "logs", "logs/stream":
			return tokenRoute{app: parts[1]}, true
		}
	}
	return tokenRoute{}, false
}

// allowProjectToken enforces a project token's limits and writes the refusal itself.
func (s *Server) allowProjectToken(w http.ResponseWriter, r *http.Request, record *apitokens.Record) bool {
	route, ok := projectTokenRoute(r.Method, r.URL.Path)
	if !ok {
		writeJSON(w, http.StatusForbidden, map[string]string{dashboardLiteralError: "this token cannot access that endpoint"})
		return false
	}
	if r.Method == http.MethodPost {
		if r.ContentLength != 0 {
			mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if mediaType != "application/x-www-form-urlencoded" {
				writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{dashboardLiteralError: "send form-encoded data"})
				return false
			}
		}
		if err := r.ParseForm(); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{dashboardLiteralError: "could not read form data"})
			return false
		}
		// A service update could otherwise move the service into another project or environment.
		for field, want := range map[string]string{"project": record.Project, "environment": record.Environment} {
			for _, value := range r.Form[field] {
				if value = strings.TrimSpace(value); value != "" && value != want {
					writeJSON(w, http.StatusForbidden, map[string]string{dashboardLiteralError: "this token is limited to " + record.Project + " / " + record.Environment})
					return false
				}
			}
		}
	}
	if route.app == "" {
		return true
	}
	app, err := s.getApp(r, route.app)
	if err != nil || app.Spec.Project != record.Project || string(app.Spec.Environment) != record.Environment {
		// The same answer for a missing service and one the token cannot see, so names do not leak.
		writeJSON(w, http.StatusNotFound, map[string]string{dashboardLiteralError: "app not found"})
		return false
	}
	return true
}

// ---- endpoints for token holders ----

type apiTokenView struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Scope       string `json:"scope"`
	Project     string `json:"project,omitempty"`
	Environment string `json:"environment,omitempty"`
	App         string `json:"app,omitempty"`
	Role        string `json:"role"`
	// Scopes, Projects and OnlyCreated are what a scoped token is limited to.
	Scopes      []string `json:"scopes,omitempty" doc:"What a scoped token can do"`
	Projects    []string `json:"projects,omitempty" doc:"The projects a scoped token is limited to, each project or project/environment"`
	OnlyCreated bool     `json:"onlyCreated,omitempty" doc:"Whether a scoped token reaches only the projects it made"`
	// Org and Workspace say where the token acts, when the platform has organizations. Empty is install-wide.
	Org        string     `json:"org,omitempty"`
	Workspace  string     `json:"workspace,omitempty"`
	CreatedBy  string     `json:"createdBy,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
	ExpiresAt  *time.Time `json:"expiresAt,omitempty"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
	Expired    bool       `json:"expired"`
}

func viewOfToken(record apitokens.Record, now time.Time) apiTokenView {
	return apiTokenView{
		ID: record.ID, Name: record.Name, Scope: record.Scope, Project: record.Project, Environment: record.Environment, App: record.App,
		Role: record.Role, Org: record.Org, Workspace: record.Workspace, CreatedBy: record.CreatedBy, CreatedAt: record.CreatedAt, ExpiresAt: record.ExpiresAt,
		LastUsedAt: record.LastUsedAt, Expired: record.Expired(now),
		Scopes: record.Scopes, Projects: record.Projects, OnlyCreated: record.OnlyCreated,
	}
}

// handleAPIToken tells a token holder what its token is allowed to do.
func (s *Server) handleAPIToken(w http.ResponseWriter, r *http.Request) {
	record := tokenFromRequest(r)
	if record == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{dashboardLiteralError: "this endpoint needs an API token"})
		return
	}
	writeJSON(w, http.StatusOK, viewOfToken(*record, time.Now()))
}

type tokenService struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Kind           string `json:"kind"`
	Source         string `json:"source,omitempty"`
	Ready          bool   `json:"ready"`
	PendingChanges int    `json:"pendingChanges,omitempty"`
}

// handleAPITokenServices lists the services and databases a token can reach, so a CLI can resolve names.
func (s *Server) handleAPITokenServices(w http.ResponseWriter, r *http.Request) {
	record := tokenFromRequest(r)
	if record == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{dashboardLiteralError: "this endpoint needs an API token"})
		return
	}
	project, environment := record.Project, record.Environment
	if record.Scope == apitokens.ScopeWorkspace {
		project = strings.TrimSpace(r.URL.Query().Get("project"))
		environment = strings.TrimSpace(r.URL.Query().Get("environment"))
		if project == "" || environment == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{dashboardLiteralError: "project and environment are required"})
			return
		}
	}
	ctx := r.Context()
	var apps geassv1alpha1.GeassAppList
	if err := s.Client.List(ctx, &apps, client.InNamespace(systemNamespace)); err != nil {
		writeDashboardUnavailable(w)
		return
	}
	var databases geassv1alpha1.GeassDatabaseList
	if err := s.Client.List(ctx, &databases, client.InNamespace(systemNamespace)); err != nil {
		writeDashboardUnavailable(w)
		return
	}
	services := []tokenService{}
	for i := range apps.Items {
		app := &apps.Items[i]
		if app.Spec.Project != project || string(app.Spec.Environment) != environment || !app.DeletionTimestamp.IsZero() {
			continue
		}
		source := "image"
		switch {
		case app.Spec.Source.Git != nil:
			source = "git"
		case app.Spec.Source.Function != nil:
			source = "function"
		}
		services = append(services, tokenService{
			ID: app.Name, Name: platform.ResourceDisplayName(app.ObjectMeta), Kind: "service", Source: source,
			Ready:          conditionStatus(app.Status.Conditions, platform.ConditionReady) == string(metav1.ConditionTrue),
			PendingChanges: len(appPendingKinds(app)),
		})
	}
	for i := range databases.Items {
		db := &databases.Items[i]
		if db.Spec.Project != project || string(db.Spec.Environment) != environment || !db.DeletionTimestamp.IsZero() {
			continue
		}
		services = append(services, tokenService{
			ID: db.Name, Name: platform.ResourceDisplayName(db.ObjectMeta), Kind: "database", Source: strings.ToLower(string(db.Spec.Engine)),
			Ready: conditionStatus(db.Status.Conditions, platform.ConditionReady) == string(metav1.ConditionTrue),
		})
	}
	slices.SortFunc(services, func(a, b tokenService) int { return cmp.Compare(a.Name, b.Name) })
	writeJSON(w, http.StatusOK, map[string]any{"project": project, "environment": environment, "services": services})
}

// handleAPITokenDeploy deploys every pending change in the project environment a project token belongs to.
func (s *Server) handleAPITokenDeploy(w http.ResponseWriter, r *http.Request) {
	record := tokenFromRequest(r)
	if record == nil || record.Scope != apitokens.ScopeProject {
		writeJSON(w, http.StatusForbidden, map[string]string{dashboardLiteralError: "only project tokens can use this endpoint; use POST /api/projects/{project}/deploy"})
		return
	}
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{dashboardLiteralError: "could not read form data"})
		return
	}
	r.Form.Set("environment", record.Environment)
	s.handleProjectDeployPending(w, r, record.Project)
}

// ---- token management (dashboard admins only) ----

// requireTokenAdmin allows only a signed-in admin. Tokens, even admin tokens, cannot mint or list tokens.
func (s *Server) requireTokenAdmin(w http.ResponseWriter, r *http.Request) bool {
	if credentialIsBearer(r) || !s.sessionCanMutate(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{dashboardLiteralError: errTokensViewOnly.Error()})
		return false
	}
	return true
}

func (s *Server) handleAPITokensList(w http.ResponseWriter, r *http.Request) {
	if !s.requireTokenAdmin(w, r) {
		return
	}
	records, err := s.listAPITokens(r.Context())
	if err != nil {
		writeDashboardUnavailable(w)
		return
	}
	project := strings.TrimSpace(r.URL.Query().Get("project"))
	now := time.Now()
	tenant, _ := tenantOf(r.Context())
	items := []apiTokenView{}
	for _, record := range records {
		if project != "" && record.Project != project {
			continue
		}
		if !s.tokenVisibleTo(r.Context(), tenant, record) {
			continue
		}
		items = append(items, viewOfToken(record, now))
	}
	slices.SortFunc(items, func(a, b apiTokenView) int {
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return b.CreatedAt.Compare(a.CreatedAt) // newest first
		}
		return cmp.Compare(a.ID, b.ID)
	})
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{jsonItems: items})
}

func (s *Server) handleAPITokenCreate(w http.ResponseWriter, r *http.Request) {
	if !requireMutation(w, r, "/") || !parseFormOrRedirect(w, r, "/") || !s.requireTokenAdmin(w, r) {
		return
	}
	days := 0
	if raw := strings.TrimSpace(r.FormValue("expiresInDays")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{dashboardLiteralError: "expiresInDays must be a whole number of days"})
			return
		}
		days = parsed
	}
	request := apitokens.Request{
		Name:          r.FormValue("name"),
		Scope:         strings.TrimSpace(r.FormValue("scope")),
		Project:       strings.TrimSpace(r.FormValue("project")),
		Environment:   strings.TrimSpace(r.FormValue("environment")),
		App:           strings.TrimSpace(r.FormValue("app")),
		Role:          strings.TrimSpace(r.FormValue("role")),
		Scopes:        splitNames(r.Form["scopes"]),
		Projects:      splitNames(r.Form["projects"]),
		OnlyCreated:   formFlagSet(r, "onlyCreated"),
		CreatedBy:     s.currentSession(r).Username,
		CreatedByID:   s.currentSession(r).Identity,
		ExpiresInDays: days,
	}
	// A token is the creator's own: it acts for the organization and workspace they work in. Only the platform's
	// administrators may make one for an organization they are not in, which is how automation for a customer is set up.
	var scopeErr error
	if request.Org, request.Workspace, scopeErr = s.tokenScopeFor(r); scopeErr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{dashboardLiteralError: scopeErr.Error()})
		return
	}
	// The request is checked as it would be stored, before anything is made.
	_, record, err := apitokens.New(request, time.Now())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{dashboardLiteralError: err.Error()})
		return
	}
	if record.Scope == apitokens.ScopeProject || record.Scope == apitokens.ScopeService {
		var project geassv1alpha1.GeassProject
		if err := s.Client.Get(r.Context(), client.ObjectKey{Name: record.Project, Namespace: systemNamespace}, &project); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{dashboardLiteralError: "project was not found"})
			return
		}
		if !slices.Contains(project.Spec.Environments, record.Environment) {
			writeJSON(w, http.StatusBadRequest, map[string]string{dashboardLiteralError: "environment was not found in this project"})
			return
		}
	}
	if message := s.checkTokenLimits(r.Context(), &record); message != "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{dashboardLiteralError: message})
		return
	}
	if record.Scope == apitokens.ScopeService {
		app := &geassv1alpha1.GeassApp{}
		if err := s.Client.Get(r.Context(), client.ObjectKey{Name: record.App, Namespace: systemNamespace}, app); err != nil ||
			app.Spec.Project != record.Project || string(app.Spec.Environment) != record.Environment {
			writeJSON(w, http.StatusBadRequest, map[string]string{dashboardLiteralError: "service was not found in this project and environment"})
			return
		}
	}
	token, record, err := s.createAPIToken(r.Context(), request, s.currentSession(r).Username)
	switch {
	case errors.Is(err, errTooManyTokens), errors.Is(err, errHookExists):
		writeJSON(w, http.StatusBadRequest, map[string]string{dashboardLiteralError: err.Error()})
		return
	case errors.Is(err, errTokensViewOnly):
		writeJSON(w, http.StatusForbidden, map[string]string{dashboardLiteralError: err.Error()})
		return
	case err != nil:
		redirectFormInternalError(w, r, "/")
		return
	}
	ctrllog.FromContext(r.Context()).Info("Created API token", "id", record.ID, "scope", record.Scope, "project", record.Project, "environment", record.Environment, "service", record.App,
		"scopes", record.Scopes, "projects", record.Projects, "onlyCreated", record.OnlyCreated, "createdBy", record.CreatedBy)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "token": token, "item": viewOfToken(record, time.Now())})
}

// checkTokenLimits says what is wrong with the scopes and projects of a new token, or nothing. The person who makes it has
// to see the projects, and only the platform's administrators can give what is the platform's.
func (s *Server) checkTokenLimits(ctx context.Context, record *apitokens.Record) string {
	if !isPlatformContext(ctx) || record.Org != "" {
		for _, name := range record.Scopes {
			if scope, _ := apitokens.FindScope(name); scope.Platform {
				return "the scope " + name + " is only for a token of the whole platform"
			}
		}
	}
	for _, grant := range record.Projects {
		name, environment := apitokens.SplitGrant(grant)
		var project geassv1alpha1.GeassProject
		if err := s.Client.Get(ctx, client.ObjectKey{Name: name, Namespace: systemNamespace}, &project); err != nil {
			return "project " + name + " was not found"
		}
		if record.Org != "" && (project.Spec.Org != record.Org || record.Workspace != "" && project.Spec.Workspace != record.Workspace) {
			return "project " + name + " is not where the token acts"
		}
		if environment != "" && !slices.Contains(project.Spec.Environments, environment) {
			return "environment " + environment + " was not found in project " + name
		}
	}
	return ""
}

// handleAPITokenScopes serves GET /api/tokens/scopes: what a token can be given, for the page that makes one.
func (s *Server) handleAPITokenScopes(w http.ResponseWriter, r *http.Request) {
	if !s.requireTokenAdmin(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{jsonItems: apitokens.Scopes})
}

// tokenScopeFor is the organization and workspace a new token acts for. It is the creator's own scope, or a narrower one:
// a person who works in a whole organization may make a token for one workspace of it. Only a platform administrator may
// name an organization they are not in, which is how automation for a customer is set up; it has to be one that is set up
// and open. Nobody picks a wider scope than their own.
func (s *Server) tokenScopeFor(r *http.Request) (org, workspace string, err error) {
	session := s.currentSession(r)
	asked := strings.TrimSpace(r.FormValue("org"))
	askedWorkspace := strings.TrimSpace(r.FormValue("workspace"))
	if asked == "" && askedWorkspace == "" {
		return session.Org, session.Workspace, nil
	}
	tenant, _ := tenantOf(r.Context())
	if !tenant.Platform {
		switch {
		case asked != "" && asked != session.Org:
			return "", "", errTokenScopeWider
		case session.Workspace != "" && askedWorkspace != session.Workspace:
			return "", "", errTokenScopeWider
		case session.Workspace != "" || askedWorkspace == "":
			return session.Org, session.Workspace, nil
		}
		asked = session.Org
	} else if asked == "" {
		return "", "", errors.New("name the organization the workspace belongs to")
	}
	found, lookupErr := s.organization(r.Context(), asked)
	if lookupErr != nil {
		return "", "", lookupErr
	}
	if found == nil || found.Spec.Suspended {
		return "", "", errors.New("organization was not found, or is suspended")
	}
	if askedWorkspace != "" && !slices.ContainsFunc(found.Spec.Workspaces, func(w geassv1alpha1.GeassOrganizationWorkspace) bool { return w.ID == askedWorkspace }) {
		return "", "", errors.New("workspace was not found in that organization")
	}
	return found.Name, askedWorkspace, nil
}

func (s *Server) handleAPITokenRevoke(w http.ResponseWriter, r *http.Request) {
	if !requireMutation(w, r, "/") || !parseFormOrRedirect(w, r, "/") || !s.requireTokenAdmin(w, r) {
		return
	}
	id := strings.TrimSpace(r.FormValue("id"))
	tenant, _ := tenantOf(r.Context())
	err := s.mutateAPITokens(r.Context(), func(records map[string]apitokens.Record) (bool, error) {
		// A token that is another organization's is answered as one that is not there.
		if record, ok := records[id]; !ok || !s.tokenVisibleTo(r.Context(), tenant, record) {
			return false, errTokenNotFound
		}
		delete(records, id)
		return true, nil
	})
	switch {
	case errors.Is(err, errTokenNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{dashboardLiteralError: err.Error()})
		return
	case err != nil:
		redirectFormInternalError(w, r, "/")
		return
	}
	s.tokenUsed.Delete(id)
	s.releaseHook(id)
	ctrllog.FromContext(r.Context()).Info("Revoked API token", "id", id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// tooManyTokens is whether one more token for the organization would be over a limit: the Secret's, or the organization's
// own. An install-wide token (org "") counts only against the Secret's.
func tooManyTokens(records map[string]apitokens.Record, org string) bool {
	if len(records) >= apitokens.MaxTokens {
		return true
	}
	if org == "" {
		return false
	}
	held := 0
	for _, existing := range records {
		if existing.Org == org {
			held++
		}
	}
	return held >= apitokens.MaxTokensPerOrg
}

// tokenVisibleTo is whether the tenant may see, and revoke, a token. The platform sees them all. An organization sees the
// tokens made for it, and those of its projects, but never the install-wide ones that were made before organizations
// existed or by the platform's administrators.
func (s *Server) tokenVisibleTo(ctx context.Context, tenant Tenant, record apitokens.Record) bool {
	if tenant.Platform {
		return true
	}
	if record.Scope == apitokens.ScopeWorkspace {
		return record.Org != "" && record.Org == tenant.Org && (tenant.Workspace == "" || record.Workspace == tenant.Workspace)
	}
	// A project's token or deploy hook belongs to whoever the project does now.
	var project geassv1alpha1.GeassProject
	if err := s.Client.Get(asSystem(ctx), client.ObjectKey{Name: record.Project, Namespace: systemNamespace}, &project); err != nil {
		return false
	}
	return tenant.sees(&project)
}

// deleteAPITokensFor revokes the project tokens of a deleted project, or of one removed environment
// when environment is set, so a stale token never outlives what it was created for.
func (s *Server) deleteAPITokensFor(ctx context.Context, project, environment string) {
	err := s.mutateAPITokens(ctx, func(records map[string]apitokens.Record) (bool, error) {
		changed := false
		for id, record := range records {
			if record.Project == project && (environment == "" || record.Environment == environment) {
				delete(records, id)
				s.tokenUsed.Delete(id)
				s.releaseHook(id)
				changed = true
			}
		}
		return changed, nil
	})
	if err != nil {
		ctrllog.FromContext(ctx).Error(err, "Could not revoke API tokens", "project", project, "environment", environment)
	}
}
