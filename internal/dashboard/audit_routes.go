package dashboard

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/degoke/geass/pkg/audit"
)

const (
	actionTerminalOpen  = "apps.console.open"
	actionTerminalClose = "apps.console.close"
	// actionUnlisted is a change through a route that auditRoutes does not name. It is recorded all the same.
	actionUnlisted = "unlisted"
	otherField     = "(other)"
)

// auditAction is what a route does, as a record says it.
type auditAction struct {
	name, kind string
	// targets are the parts of the path that name what is changed, already read from the path.
	targets []string
	// nameField is the form field that names it when the path does not, for a route that makes something.
	nameField string
	keep      map[string]bool
}

// auditRoutes are the dashboard's routes that change something, after /api/, with * for a name. The action of a route is
// its words joined with dots (apps/*/config/set is apps.config.set), unless one follows. Every v1 operation that changes
// something becomes one of these routes. TestEveryRouteThatChangesSomethingHasAnAuditName fails for a route that is not
// here, which would be recorded as "unlisted". Actions are part of the API: do not rename one.
var auditRoutes = map[string]string{
	"login": "auth.sign-in", "logout": "auth.sign-out", "setup": "auth.setup", "session/scope": "", "auth/device/approve": "",
	"tokens/create": "", "tokens/revoke": "", "token/deploy": "",
	"users/create": "", "users/role": "", "users/password": "", "users/remove": "users.delete", "users/sign-out-all": "",

	"orgs/create": "", "orgs/*/update": "", "orgs/*/delete": "", "orgs/*/idp/save": "", "orgs/*/idp/enable": "", "orgs/*/idp/clear": "",
	"orgs/*/workspaces/create": "", "orgs/*/workspaces/*/delete": "",

	"projects/create": "", "projects/import": "", "projects/*/settings/save": "projects.update", "projects/*/settings/delete": "projects.delete",
	"projects/*/variables/save": "", "projects/*/variables/delete": "", "projects/*/environments/create": "", "projects/*/environments/archive": "",
	"projects/*/pr-environments/save": "", "projects/*/pr-environments/close": "", "projects/*/github-reporting/save": "",
	"projects/*/webhooks/save": "", "projects/*/webhooks/delete": "", "projects/*/webhooks/rotate": "", "projects/*/webhooks/test": "",
	"projects/*/backup-storage": "", "projects/*/network": "", "projects/*/quota": "", "projects/*/compliance": "",
	"projects/*/github/install": "", "projects/*/github/disconnect": "", "projects/*/deploy": "", "projects/*/assign": "", "projects/*/export": "",

	"apps/create": "", "apps/*": "apps.delete", "apps/*/delete": "", "apps/*/update": "", "apps/*/display-name": "", "apps/*/scale": "",
	"apps/*/rollback": "", "apps/*/deploy": "", "apps/*/retry-provision": "", "apps/*/build": "", "apps/*/build/cancel": "",
	"apps/*/shared-variables/save": "", "apps/*/console/create": "", "apps/*/console/stream": "", "apps/*/networking/delete": "", "apps/*/attach": "",
	"apps/*/env/delete": "", "apps/*/config/set": "", "apps/*/config/delete": "", "apps/*/config/raw": "", "apps/*/secrets/set": "", "apps/*/secrets/delete": "",

	"databases/create": "", "databases/restore": "", "databases/*": "databases.delete", "databases/*/delete": "", "databases/*/update": "",
	"databases/*/display-name": "", "databases/*/deploy": "", "databases/*/retry-provision": "", "databases/*/query": "",
	"logical-databases/create": "", "logical-databases/*": "logical-databases.delete", "logical-databases/*/delete": "",
	"logical-databases/*/display-name": "", "logical-databases/*/retry-provision": "",
	"shared-databases/create": "", "shared-databases/*/org": "",
	"object-stores/create": "", "object-stores/*": "object-stores.delete", "object-stores/*/delete": "", "object-stores/*/update": "",
	"object-stores/*/display-name": "", "object-stores/*/deploy": "", "object-stores/*/retry-provision": "",
	"object-stores/*/console/create": "", "object-stores/*/console/stream": "",
	"backups/recover": "",

	"nodes/*/placement": "", "nodes/*/cordon": "", "nodes/*/uncordon": "",
	"servers/create": "", "servers/*/delete": "", "servers/*/retry": "", "servers/*/host-keys": "",
	"pools/create": "", "pools/*/update": "", "pools/*/delete": "", "pools/*/resume": "",
	"connections/create": "", "cloud-connections/create": "connections.create", "connections/*/update": "", "connections/*/delete": "", "connections/*/verify": "",
	"build-runners/create": "", "build-runners/default": "build-runners.select", "build-runners/*/update": "", "build-runners/*/delete": "", "build-runners/*/test": "",
	"templates/create": "", "templates/*/deploy": "", "templates/*/delete": "",

	"customers/*/pause": "", "customers/*/resume": "", "customers/*/limits": "",
	"platform/default-region": "", "ha-readiness/check": "",
	"settings/domain/save": "", "settings/domain/verify": "", "settings/domain/acme-email": "",
	"settings/cloudflare/save": "", "settings/cloudflare/clear": "", "settings/cloudflare/discover": "", "settings/cloudflare/refresh": "",
	"settings/registry/save": "", "settings/registry/clear": "", "settings/etcd-snapshots/save": "", "settings/etcd-snapshots/clear": "",
	"settings/auth/save": "", "settings/auth/mode": "", "settings/auth/clear": "", "settings/auth/logout-policy": "", "settings/auth/tenancy": "",
	"settings/github/save": "", "settings/github/test": "", "settings/github/clear": "",
	"settings/addons/*/save": "", "settings/addons/*/retry": "",
	"settings/alerts/smtp/save": "", "settings/alerts/smtp/test": "", "settings/alerts/smtp/clear": "",
	"settings/alerts/channels/save": "", "settings/alerts/channels/delete": "", "settings/alerts/channels/test": "",
	"alerts/channels/save": "", "alerts/channels/delete": "", "alerts/channels/test": "", "registry/save": "", "registry/clear": "",
	"secrets/recovery": "", "secrets/key-requests/answer": "",
}

// auditReads are the reads that are recorded: those that give a secret, open a terminal, or take the audit log away. The
// v1 API's own reads arrive under v1.
var auditReads = map[string]string{
	"v1/databases/*/connection":         "databases.connection.reveal",
	"v1/logical-databases/*/connection": "logical-databases.connection.reveal",
	"apps/*/console/ws":                 actionTerminalOpen,
	"v1/audit-records/export":           "audit-records.export",
}

// auditNotRecorded are the writes that are not recorded. A program that signs in starts a request and asks again and again
// whether it is approved, both before anyone is known. The approval is recorded.
var auditNotRecorded = map[string]bool{"auth/device": true, "auth/token": true}

// auditNameFields are the fields that name what a route makes or changes.
var auditNameFields = map[string]string{
	"tokens/revoke": "id", "users/create": formUsername, "users/role": formUsername, "users/password": formUsername, "users/remove": formUsername,
}

// auditKinds are the first words of the routes, which are the kinds of thing a record can be about.
var auditKinds = func() map[string]bool {
	kinds := map[string]bool{"audit-records": true, "cluster": true, "operator": true, "compute": true, "planetscale": true, "usage": true, "events": true, "bootstrap": true}
	for route := range auditRoutes {
		kinds[strings.SplitN(route, "/", 2)[0]] = true
	}
	return kinds
}()

// auditFieldsLeftOut are fields of every form, which say nothing about what changed.
var auditFieldsLeftOut = map[string]bool{"_method": true, "confirm": true, "confirmName": true}

// auditActionOf is what a request does, or nil for a request that is recorded only when it is refused.
func auditActionOf(method, path string, query url.Values) *auditAction {
	read := method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
	switch {
	case path == "/github/callback":
		return &auditAction{name: "projects.github.connect", kind: kindProjects}
	case path == "/settings/github/manifest/callback":
		return &auditAction{name: "settings.github.manifest", kind: "settings"}
	case strings.HasPrefix(path, deployHookPrefix) && !read:
		// The path is the credential, so nothing of it is kept. The handler names the service.
		return &auditAction{name: "apps.deploy-hook", kind: kindApps}
	case path == oidcCallbackPath:
		return &auditAction{name: "auth.sign-in", kind: "auth"}
	}
	rest, api := strings.CutPrefix(path, "/api/")
	if !api {
		if read {
			return nil
		}
		return &auditAction{name: actionUnlisted}
	}
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if read {
		route, name, targets, ok := matchAuditRoute(auditReads, parts)
		if !ok || method != http.MethodGet {
			return nil
		}
		if strings.HasSuffix(name, ".reveal") {
			if reveal, _ := strconv.ParseBool(query.Get("reveal")); !reveal {
				return nil
			}
		}
		return &auditAction{name: name, kind: strings.SplitN(strings.TrimPrefix(route, "v1/"), "/", 2)[0], targets: targets}
	}
	if auditNotRecorded[strings.Join(parts, "/")] {
		return nil
	}
	action := &auditAction{name: actionUnlisted, keep: map[string]bool{formProject: true, formEnvironment: true}}
	if auditKinds[parts[0]] {
		action.kind = parts[0]
	}
	route, name, targets, ok := matchAuditRoute(auditRoutes, parts)
	if !ok {
		return action
	}
	action.name, action.targets = name, targets
	if route == "cloud-connections/create" {
		action.kind = kindConnections
	}
	if field, named := auditNameFields[route]; named {
		action.nameField = field
	} else if len(targets) == 0 {
		action.nameField = pathNameParam
	}
	if action.nameField != "" {
		action.keep[action.nameField] = true
	}
	return action
}

// matchAuditRoute finds the route of a path. A route with the word itself comes before one with a name in its place, so
// that apps/create is not an app that is called create.
func matchAuditRoute(routes map[string]string, parts []string) (route, name string, targets []string, ok bool) {
	pattern := make([]string, len(parts))
	copy(pattern, parts)
	for _, wild := range [][]int{{}, {1}, {2}, {1, 3}} {
		copy(pattern, parts)
		targets = nil
		fits := true
		for _, i := range wild {
			if i >= len(parts) {
				fits = false
				break
			}
			pattern[i] = "*"
			targets = append(targets, parts[i])
		}
		if !fits {
			continue
		}
		route = strings.Join(pattern, "/")
		if name, ok = routes[route]; ok {
			if name == "" {
				name = routeActionName(route)
			}
			return route, name, targets, true
		}
	}
	return "", "", nil, false
}

func routeActionName(route string) string {
	var words []string
	for word := range strings.SplitSeq(route, "/") {
		if word != "*" {
			words = append(words, word)
		}
	}
	return strings.Join(words, ".")
}

// targetOf is the kind and the name of what a request is about.
func (a *auditAction) targetOf(entry *auditEntry) (kind, name string) {
	if len(a.targets) > 0 {
		names := make([]string, 0, len(a.targets))
		for _, target := range a.targets {
			checked := audit.Name(target)
			if checked == "" {
				return a.kind, ""
			}
			names = append(names, checked)
		}
		return a.kind, strings.Join(names, "/")
	}
	if a.nameField != "" && entry.form != nil {
		return a.kind, audit.Name(entry.form.kept[a.nameField])
	}
	return a.kind, ""
}

// refusedRead is what a refused read was after. The rest of the path is not kept.
func refusedRead(path string) *auditAction {
	parts := strings.Split(strings.Trim(strings.TrimPrefix(strings.TrimPrefix(path, "/api/"), "v1/"), "/"), "/")
	if !auditKinds[parts[0]] {
		return &auditAction{name: actionUnlisted}
	}
	action := &auditAction{name: parts[0] + ".read", kind: parts[0]}
	if len(parts) > 1 && auditNamedKinds[parts[0]] {
		action.targets = parts[1:2]
	}
	return action
}

// auditNamedKinds are the kinds whose name is the second part of the path.
var auditNamedKinds = map[string]bool{
	kindProjects: true, kindApps: true, kindDatabases: true, kindLogicalDatabases: true, kindObjectStores: true,
	kindPools: true, kindConnections: true, kindServers: true, "nodes": true, kindBuildRunners: true,
}

// auditNameOfOperation is the action that a record has for an operation of the v1 API, or "" for one that is not recorded.
func auditNameOfOperation(operation v1Operation) string {
	path := pathParameter.ReplaceAllString(operation.Path, "x")
	if operation.Method == http.MethodGet {
		if action := auditActionOf(http.MethodGet, strings.TrimSuffix(v1Prefix, "/")+path, url.Values{"reveal": {boolTrue}}); action != nil {
			return action.name
		}
		return ""
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	legacy, _, ok := v1LegacyPath(operation.Method, parts)
	if !ok {
		return ""
	}
	if action := auditActionOf(http.MethodPost, legacy, nil); action != nil {
		return action.name
	}
	return ""
}
