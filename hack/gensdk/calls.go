package main

// call is where an operation is in the SDKs: geass.<service>.<name>(). A call without a service is on the client itself.
type call struct {
	service, name string
	// inner is a call that a handwritten one wraps, so it is not for the people who use the SDK.
	inner bool
}

// leftOut are the operations that are not for a program: a person signs in with them, a tool reads them, or they answer with
// a file.
var leftOut = []string{
	"POST /auth/device", "POST /auth/device/approve", "GET /auth/device/{code}", "POST /auth/token", "GET /openapi.json",
	"GET /audit-records/export",
}

// calls names every other operation. The names are a promise as the API is: change none that a release has.
var calls = map[string]call{
	"GET /me":      {"", "me", false},
	"GET /version": {"", "version", false},
	"GET /usage":   {"", "usage", false},
	"GET /events":  {"", "events", false},

	"GET /projects":                        {"projects", "list", false},
	"POST /projects":                       {"projects", "create", false},
	"GET /projects/{name}":                 {"projects", "get", false},
	"PATCH /projects/{name}":               {"projects", "update", false},
	"DELETE /projects/{name}":              {"projects", "delete", false},
	"POST /projects/{name}/deploy":         {"projects", "deploy", false},
	"POST /projects/{name}/environments":   {"projects", "addEnvironment", false},
	"POST /projects/{name}/variables/save": {"projects", "setVariable", false},
	"POST /projects/{name}/export":         {"projects", "export", false},
	"POST /projects/import":                {"projects", "import", false},
	"POST /projects/{name}/github/install": {"projects", "installGitHub", false},
	"GET /projects/{name}/logs":            {"projects", "logs", false},
	"GET /projects/{name}/logs/history":    {"projects", "logHistory", false},
	"GET /projects/{name}/logs/stream":     {"projects", "streamLogs", false},
	"GET /projects/{name}/metrics":         {"projects", "metrics", false},
	"GET /projects/{name}/network":         {"projects", "network", false},
	"POST /projects/{name}/network":        {"projects", "setNetwork", false},
	"GET /projects/{name}/quota":           {"projects", "quota", false},
	"POST /projects/{name}/quota":          {"projects", "setQuota", false},
	"GET /projects/{name}/compliance":      {"projects", "compliance", false},
	"POST /projects/{name}/compliance":     {"projects", "setCompliance", false},

	"GET /apps":                              {"apps", "list", false},
	"POST /apps":                             {"apps", "create", false},
	"GET /apps/{name}":                       {"apps", "get", false},
	"PATCH /apps/{name}":                     {"apps", "update", false},
	"DELETE /apps/{name}":                    {"apps", "delete", false},
	"GET /apps/{name}/status":                {"apps", "status", false},
	"POST /apps/{name}/deploy":               {"apps", "deploy", false},
	"POST /apps/{name}/rollback":             {"apps", "rollback", false},
	"POST /apps/{name}/scale":                {"apps", "scale", false},
	"POST /apps/{name}/build":                {"apps", "build", false},
	"POST /apps/{name}/build/cancel":         {"apps", "cancelBuild", false},
	"POST /apps/{name}/retry-provision":      {"apps", "retryProvision", false},
	"GET /apps/{name}/variables":             {"apps", "variables", false},
	"POST /apps/{name}/config/set":           {"apps", "setVariable", false},
	"POST /apps/{name}/config/delete":        {"apps", "deleteVariable", false},
	"POST /apps/{name}/secrets/set":          {"apps", "sendSecret", true},
	"POST /apps/{name}/secrets/delete":       {"apps", "deleteSecret", false},
	"GET /secrets/key":                       {"apps", "secretsKey", true},
	"GET /apps/{name}/deployments":           {"apps", "deployments", false},
	"GET /apps/{name}/deployments/{id}/logs": {"apps", "deploymentLogs", false},
	"GET /apps/{name}/events":                {"apps", "events", false},
	"GET /apps/{name}/logs":                  {"apps", "logs", false},
	"GET /apps/{name}/logs/stream":           {"apps", "streamLogs", false},
	"GET /apps/{name}/metrics":               {"apps", "metrics", false},
	"GET /apps/{name}/runs":                  {"apps", "runs", false},
	"GET /apps/{name}/runs/{run}/logs":       {"apps", "runLogs", false},
	"GET /apps/{name}/runtime":               {"apps", "runtime", false},

	"GET /databases":                        {"databases", "list", false},
	"POST /databases":                       {"databases", "create", false},
	"POST /databases/restore":               {"databases", "restore", false},
	"GET /databases/{name}":                 {"databases", "get", false},
	"PATCH /databases/{name}":               {"databases", "update", false},
	"DELETE /databases/{name}":              {"databases", "delete", false},
	"POST /databases/{name}/deploy":         {"databases", "deploy", false},
	"GET /databases/{name}/connection":      {"databases", "connection", false},
	"GET /databases/{name}/events":          {"databases", "events", false},
	"GET /databases/{name}/metrics":         {"databases", "metrics", false},
	"GET /databases/{name}/runs":            {"databases", "runs", false},
	"GET /databases/{name}/runs/{run}/logs": {"databases", "runLogs", false},

	"GET /logical-databases":                        {"logicalDatabases", "list", false},
	"POST /logical-databases":                       {"logicalDatabases", "create", false},
	"GET /logical-databases/{name}":                 {"logicalDatabases", "get", false},
	"DELETE /logical-databases/{name}":              {"logicalDatabases", "delete", false},
	"GET /logical-databases/{name}/connection":      {"logicalDatabases", "connection", false},
	"GET /logical-databases/{name}/events":          {"logicalDatabases", "events", false},
	"GET /logical-databases/{name}/runs":            {"logicalDatabases", "runs", false},
	"GET /logical-databases/{name}/runs/{run}/logs": {"logicalDatabases", "runLogs", false},

	"GET /object-stores":                {"buckets", "list", false},
	"POST /object-stores":               {"buckets", "create", false},
	"GET /object-stores/{name}":         {"buckets", "get", false},
	"PATCH /object-stores/{name}":       {"buckets", "update", false},
	"DELETE /object-stores/{name}":      {"buckets", "delete", false},
	"POST /object-stores/{name}/deploy": {"buckets", "deploy", false},
	"GET /object-stores/{name}/events":  {"buckets", "events", false},

	"GET /templates":              {"templates", "list", false},
	"POST /templates":             {"templates", "create", false},
	"DELETE /templates/{id}":      {"templates", "delete", false},
	"POST /templates/{id}/deploy": {"templates", "deploy", false},

	"GET /tokens":         {"tokens", "list", false},
	"POST /tokens":        {"tokens", "create", false},
	"DELETE /tokens/{id}": {"tokens", "delete", false},
	"POST /token/deploy":  {"projectToken", "deploy", false},
	"GET /token/services": {"projectToken", "services", false},

	"GET /audit-records": {"auditRecords", "list", false},

	"GET /users":                  {"users", "list", false},
	"POST /users":                 {"users", "create", false},
	"DELETE /users/{name}":        {"users", "delete", false},
	"POST /users/{name}/password": {"users", "resetPassword", false},
	"POST /users/{name}/role":     {"users", "setRole", false},
	"POST /users/sign-out-all":    {"users", "signOutAll", false},

	"GET /nodes":                   {"nodes", "list", false},
	"POST /nodes/{name}/cordon":    {"nodes", "cordon", false},
	"POST /nodes/{name}/uncordon":  {"nodes", "uncordon", false},
	"POST /nodes/{name}/placement": {"nodes", "setPlacement", false},
	"GET /cluster/metrics":         {"nodes", "metrics", false},
	"GET /operator/metrics":        {"nodes", "operatorMetrics", false},

	"GET /servers":                   {"servers", "list", false},
	"POST /servers":                  {"servers", "create", false},
	"DELETE /servers/{name}":         {"servers", "delete", false},
	"POST /servers/{name}/retry":     {"servers", "retry", false},
	"POST /servers/{name}/host-keys": {"servers", "setHostKeys", false},

	"GET /pools":                {"pools", "list", false},
	"POST /pools":               {"pools", "create", false},
	"GET /pools/{name}":         {"pools", "get", false},
	"PATCH /pools/{name}":       {"pools", "update", false},
	"DELETE /pools/{name}":      {"pools", "delete", false},
	"POST /pools/{name}/resume": {"pools", "resume", false},

	"GET /connections":                {"connections", "list", false},
	"POST /connections":               {"connections", "create", false},
	"GET /connections/{name}":         {"connections", "get", false},
	"PATCH /connections/{name}":       {"connections", "update", false},
	"DELETE /connections/{name}":      {"connections", "delete", false},
	"POST /connections/{name}/verify": {"connections", "verify", false},
	"GET /compute/providers":          {"connections", "providers", false},
	"GET /compute/sizes":              {"connections", "sizes", false},

	"GET /settings/addons":               {"addons", "list", false},
	"POST /settings/addons/{name}/save":  {"addons", "update", false},
	"POST /settings/addons/{name}/retry": {"addons", "retry", false},
	"GET /settings/registry":             {"registry", "get", false},
	"POST /settings/registry/save":       {"registry", "update", false},
	"POST /settings/registry/clear":      {"registry", "clear", false},
}
