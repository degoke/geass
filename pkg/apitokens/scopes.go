package apitokens

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// ScopeInfo is one thing a scoped token can be given.
type ScopeInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// Platform says the scope is about what is the platform's alone, so only a token of the platform can have it.
	Platform bool `json:"platform,omitempty"`
	// Whole says the scope is about more than projects, so a token that is limited to projects cannot have it.
	Whole bool `json:"whole,omitempty"`
}

// The scopes. A name is a promise to the tokens that hold it: it is never given another meaning, and never removed in a
// release that may not break the API.
const (
	ProjectsRead     = "projects:read"
	ProjectsWrite    = "projects:write"
	ProjectsDeploy   = "projects:deploy"
	AppsRead         = "apps:read"
	AppsWrite        = "apps:write"
	AppsDeploy       = "apps:deploy"
	VariablesRead    = "variables:read"
	VariablesWrite   = "variables:write"
	LogsRead         = "logs:read"
	DatabasesRead    = "databases:read"
	DatabasesWrite   = "databases:write"
	DatabasesConnect = "databases:connect"
	BucketsRead      = "buckets:read"
	BucketsWrite     = "buckets:write"
	TemplatesRead    = "templates:read"
	TemplatesDeploy  = "templates:deploy"
	TemplatesWrite   = "templates:write"
	EventsRead       = "events:read"
	UsageRead        = "usage:read"
	NodesRead        = "nodes:read"
	NodesWrite       = "nodes:write"
	ComputeRead      = "compute:read"
	ComputeWrite     = "compute:write"
	SettingsRead     = "settings:read"
	SettingsWrite    = "settings:write"
	UsersRead        = "users:read"
	UsersWrite       = "users:write"
)

// Scopes is every scope, in the order they are shown.
var Scopes = []ScopeInfo{
	{ProjectsRead, "See projects and their settings", false, false},
	{ProjectsWrite, "Create, change, and delete projects", false, false},
	{ProjectsDeploy, "Deploy every pending change in an environment", false, false},
	{AppsRead, "See services, their status, and their metrics", false, false},
	{AppsWrite, "Create, change, and delete services", false, false},
	{AppsDeploy, "Deploy, scale, build, and roll back services", false, false},
	{VariablesRead, "See variables, but not the values of secrets", false, false},
	{VariablesWrite, "Set and remove variables and secrets", false, false},
	{LogsRead, "Read logs", false, false},
	{DatabasesRead, "See databases and their metrics", false, false},
	{DatabasesWrite, "Create, change, deploy, restore, and delete databases", false, false},
	{DatabasesConnect, "Read the passwords of databases", false, false},
	{BucketsRead, "See buckets", false, false},
	{BucketsWrite, "Create, change, deploy, and delete buckets", false, false},
	{TemplatesRead, "See templates", false, false},
	{TemplatesDeploy, "Deploy a template into a project", false, false},
	{TemplatesWrite, "Save and delete templates", true, true},
	{EventsRead, "Know when something changes", false, false},
	{UsageRead, "See resource use", false, true},
	{NodesRead, "See servers and their metrics", true, true},
	{NodesWrite, "Change where services can run", true, true},
	{ComputeRead, "See clouds, pools, and machines", true, true},
	{ComputeWrite, "Create, change, and delete clouds, pools, and machines", true, true},
	{SettingsRead, "See add-ons and the build registry", true, true},
	{SettingsWrite, "Change add-ons and the build registry", true, true},
	{UsersRead, "See dashboard users", true, true},
	{UsersWrite, "Create, change, and remove dashboard users", true, true},
}

// FindScope is the scope with a name.
func FindScope(name string) (ScopeInfo, bool) {
	i := slices.IndexFunc(Scopes, func(s ScopeInfo) bool { return s.Name == name })
	if i < 0 {
		return ScopeInfo{}, false
	}
	return Scopes[i], true
}

// onlyReads are the scopes that change nothing and show no password.
func onlyReads(scopes []string) bool {
	return !slices.ContainsFunc(scopes, func(name string) bool { return !strings.HasSuffix(name, ":read") })
}

// normalizeScopes checks the scopes a token is asked for and puts them in the order of Scopes, each once.
func normalizeScopes(names []string) ([]string, error) {
	var out []string
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" || slices.Contains(out, name) {
			continue
		}
		if _, ok := FindScope(name); !ok {
			return nil, fmt.Errorf("there is no scope %q", name)
		}
		out = append(out, name)
	}
	order := func(name string) int {
		return slices.IndexFunc(Scopes, func(s ScopeInfo) bool { return s.Name == name })
	}
	slices.SortFunc(out, func(a, b string) int { return cmp.Compare(order(a), order(b)) })
	return out, nil
}

// MaxGrants is how many projects and environments one token can be limited to.
const MaxGrants = 50

// normalizeGrants checks the projects a token is limited to. An environment of a project that is given as a whole is left
// out.
func normalizeGrants(grants []string) ([]string, error) {
	var out []string
	for _, grant := range grants {
		grant = strings.TrimSpace(grant)
		if grant == "" || slices.Contains(out, grant) {
			continue
		}
		project, environment, hasEnvironment := strings.Cut(grant, "/")
		if project == "" || (hasEnvironment && environment == "") || strings.Contains(environment, "/") {
			return nil, fmt.Errorf("%q is not a project or project/environment", grant)
		}
		out = append(out, grant)
	}
	out = slices.DeleteFunc(out, func(grant string) bool {
		project, environment := SplitGrant(grant)
		return environment != "" && slices.Contains(out, project)
	})
	if len(out) > MaxGrants {
		return nil, fmt.Errorf("a token can be limited to at most %d projects and environments", MaxGrants)
	}
	slices.Sort(out)
	return out, nil
}

// SplitGrant is the project and the environment of a limit: "shop/production", or "shop" for all its environments.
func SplitGrant(grant string) (project, environment string) {
	project, environment, _ = strings.Cut(grant, "/")
	return project, environment
}

// PermissionsOfScopes is the scopes as Better Auth keeps them on a key: for each thing, what can be done to it.
func PermissionsOfScopes(scopes []string) map[string][]string {
	out := map[string][]string{}
	for _, scope := range scopes {
		resource, action, _ := strings.Cut(scope, ":")
		out[resource] = append(out[resource], action)
	}
	return out
}

// ScopesOfPermissions is PermissionsOfScopes the other way round. A permission that is no scope is left out.
func ScopesOfPermissions(permissions map[string][]string) []string {
	var out []string
	for _, scope := range Scopes {
		resource, action, _ := strings.Cut(scope.Name, ":")
		if slices.Contains(permissions[resource], action) {
			out = append(out, scope.Name)
		}
	}
	return out
}
