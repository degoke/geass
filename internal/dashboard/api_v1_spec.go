package dashboard

import (
	"cmp"
	"encoding/json"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/degoke/geass/pkg/apitokens"
)

// v1Field is a field of a request body.
type v1Field struct {
	Name        string
	Type        string // string, integer, boolean, array, object (see v1FieldTypes)
	Description string
	Required    bool
}

// v1Operation is one thing the v1 API does. The list below is the API's description: the OpenAPI document is
// generated from it, so what is documented and what is served cannot drift apart without a test noticing
// (api_v1_spec_test.go checks every operation here is answered, and every read the API serves is here).
type v1Operation struct {
	Method  string
	Path    string
	Summary string
	// Access is who may call it: public, viewer (anyone signed in), observer (also reads what is kept from
	// viewers), project (a project token for its own environment may too) or admin.
	Access string
	Tag    string
	Fields []v1Field
	// Stream says the response is server-sent events.
	Stream bool
}

var (
	fieldConfirm = v1Field{"confirmName", jsonString, "The name of the resource, to confirm deleting it", true}
	fieldProject = v1Field{formProject, jsonString, "The project", true}
	fieldEnv     = v1Field{formEnvironment, jsonString, "The environment, such as production", true}
)

// buildRunnerFields are the settings of a build runner, for its type.
var buildRunnerFields = []v1Field{
	{formPoolTags, jsonArray, "For Servers: the server tags a build needs. builds without any", false},
	{formRunnerNodes, jsonArray, "For Servers: servers to keep for builds. They get the tags, reserved", false},
	{formMaxMemory, jsonString, "For Servers: the most memory a build may use, such as 8Gi. An empty string takes the limit away", false},
	{formMaxCPU, jsonString, "For Servers: the most CPU a build may use, such as 4. An empty string takes the limit away", false},
	{formAddress, jsonString, "For BuildKit: the address of the server, such as tcp://build.example.com:1234", false},
	{formServerName, jsonString, "For BuildKit: the name in the server's certificate, when it is not the host of the address", false},
	{"ca", jsonString, "For BuildKit: the CA certificate, as PEM", false},
	{"cert", jsonString, "For BuildKit: the client certificate, as PEM", false},
	{jsonKey, jsonString, "For BuildKit: the key of the client certificate, as PEM", false},
	{formDepotProject, jsonString, "For Depot: the ID of the Depot project", false},
	{"token", jsonString, "For Depot: a project token", false},
	{formRunsOn, jsonArray, "For GitHubActions: the labels of the GitHub runner. ubuntu-latest without any", false},
	{formWorkflow, jsonString, "For GitHubActions: the name of the workflow file. geass-build.yml without one", false},
	{formMaxConcurrent, jsonInteger, "The most builds at the same time, 1 to 50. 5 without one. Not for Servers", false},
	{formTimeoutMinutes, jsonInteger, "The minutes a build may take, 1 to 360. 60 without one", false},
	{formAllowRequiredTags, jsonBoolean, "Let projects with required server tags build here too. For the platform's administrators only", false},
}

// v1Operations is the whole API. Reads that only v1 has are native; the others are the dashboard's own
// routes under the version prefix; every write is a dashboard handler fed a form made from the JSON body.
var v1Operations = []v1Operation{
	// ---- the service itself ----
	{http.MethodGet, "/version", "The API version", accessViewer, tagService, nil, false},
	{http.MethodGet, "/me", "Who the caller is and what they may do", accessViewer, tagService, nil, false},
	{http.MethodGet, "/openapi.json", "This description of the API", accessViewer, tagService, nil, false},
	{http.MethodGet, "/events", "A stream that says when anything changes, so a caller need not poll", accessViewer, tagService, nil, true},
	{http.MethodGet, "/usage", "Resource use across the cluster", accessViewer, tagService, nil, false},

	{http.MethodGet, "/settings/addons", "The add-ons that can be turned on and off (sleep when idle, replicated storage, metrics, logs): whether each is on, how it is doing (Off, Installing, Ready or Failed, with the reason), and what can be done to it. An admin only", accessAdmin, tagService, nil, false},
	{http.MethodPost, "/settings/addons/{name}/save", "Turn an add-on on or off, or change its options. {name} is serverless, longhorn, monitoring or logging. Replicated storage (longhorn) cannot be turned off, because Geass never removes it and databases keep their data on it. Turning metrics or logs off removes them and what they kept. A field that is not sent stays as it is. An admin only", accessAdmin, tagService, []v1Field{
		{"enabled", jsonBoolean, "true to turn it on, false to turn it off", false},
		{"profile", jsonString, "For monitoring: lite or full", false},
		{"retentionDays", jsonInteger, "For logging: how many days logs are kept, 1 to 90", false},
	}, false},
	{http.MethodGet, "/settings/registry", "Where repository builds push their images when a service names no registry, and whether they log in. The login is never returned. An admin only", accessAdmin, tagService, nil, false},
	{http.MethodPost, "/settings/registry/save", "Set where repository builds push their images. The login is optional, and is stored in a Secret. An admin only", accessAdmin, tagService, []v1Field{
		{"repository", jsonString, "The repository images are pushed to, such as ghcr.io/acme/builds", true},
		{formUsername, jsonString, "The registry username. Send it with password, or send neither", false},
		{formPassword, jsonString, "The registry password or token. Send it in the body, never in the address", false},
		{"keepExisting", jsonBoolean, "true to keep the saved login when username and password are empty", false},
	}, false},
	{http.MethodPost, "/settings/registry/clear", "Remove the registry and its saved login. Builds of services that name no registry stop until one is set. An admin only", accessAdmin, tagService, nil, false},
	{http.MethodPost, "/settings/addons/{name}/retry", "Start the install of an add-on over, when it is Failed because its install job failed or was suspended. The operator deletes the stuck job and K3s makes a new one. An admin only", accessAdmin, tagService, nil, false},

	// ---- signing in ----
	{http.MethodPost, "/auth/device", "Start a sign-in from a program. Returns a code for the person to approve", accessPublic, tagAuth,
		[]v1Field{{"clientName", jsonString, "What is asking, shown to the person who approves", false}}, false},
	{http.MethodPost, "/auth/token", "Ask whether a sign-in has been approved. Returns the token once it has", accessPublic, tagAuth,
		[]v1Field{{"deviceCode", jsonString, "The device code from the start of the sign-in", true}}, false},
	{http.MethodGet, "/auth/device/{code}", "What a sign-in request is, before approving it (the dashboard page uses this)", accessAdmin, tagAuth, nil, false},
	{http.MethodPost, "/auth/device/approve", "Approve or refuse a sign-in. A signed-in admin only", accessAdmin, tagAuth, []v1Field{
		{"userCode", jsonString, "The code the program is showing", true},
		{formRole, jsonString, "admin, observer or viewer. Defaults to observer", false},
		{"expiresInDays", jsonInteger, "How long the token lasts. Defaults to 30", false},
		{"deny", jsonBoolean, "Refuse the sign-in instead", false},
	}, false},
	{http.MethodGet, "/tokens", "API tokens (a signed-in admin only)", accessAdmin, tagAuth, nil, false},
	{http.MethodPost, "/tokens", "Create an API token. A signed-in admin only", accessAdmin, tagAuth, []v1Field{
		{pathNameParam, jsonString, "A label for the token", true},
		{"scope", jsonString, "workspace, project or service (a deploy hook)", true},
		{"role", jsonString, "For a workspace token without scopes: admin, observer or viewer", false},
		{"scopes", jsonArray, "For a workspace token: what it can do, such as apps:deploy. The list is in x-scopes of this description", false},
		{"projects", jsonArray, "With scopes: limit the token to these projects, each project or project/environment", false},
		{"onlyCreated", jsonBoolean, "With scopes: limit the token to the projects it creates", false},
		{formProject, jsonString, "For a project token or a deploy hook: the project", false},
		{formEnvironment, jsonString, "For a project token or a deploy hook: the environment", false},
		{"app", jsonString, "For a deploy hook (scope service): the service it deploys", false},
		{"expiresInDays", jsonInteger, "Days until it expires; 0 for never", false},
	}, false},
	{http.MethodDelete, "/tokens/{id}", "Revoke an API token. A signed-in admin only", accessAdmin, tagAuth, nil, false},
	{http.MethodGet, "/users", "The users who sign in to the dashboard with a password, with their roles, never a password. The platform's administrators only", accessAdmin, tagAuth, nil, false},
	{http.MethodPost, "/users", "Make a dashboard user. Without a password Geass makes one up and returns it once. The platform's administrators only. A token can make a viewer, not an admin", accessAdmin, tagAuth, []v1Field{
		{formUsername, jsonString, "The name to sign in with: letters, digits and . _ @ + -, up to 64 characters", true},
		{formRole, jsonString, "admin or viewer. Defaults to viewer", false},
		{formPassword, jsonString, "At least 12 characters. Leave it out to have one made up", false},
	}, false},
	{http.MethodPost, "/users/{name}/role", "Change a user's role. The last admin cannot be made a viewer. A token can only make a viewer", accessAdmin, tagAuth, []v1Field{
		{formRole, jsonString, "admin or viewer", true},
	}, false},
	{http.MethodPost, "/users/{name}/password", "Set a user's password and sign them out. Without a password Geass makes one up and returns it once. A token can reset the password of a viewer, not of an admin", accessAdmin, tagAuth, []v1Field{
		{formPassword, jsonString, "At least 12 characters. Leave it out to have one made up", false},
	}, false},
	{http.MethodDelete, "/users/{name}", "Remove a user and sign them out. The last admin cannot be removed", accessAdmin, tagAuth, nil, false},
	{http.MethodPost, "/users/sign-out-all", "End every dashboard session, of every user and of everyone who signed in through an identity provider, yours included. API tokens keep working", accessAdmin, tagAuth, nil, false},

	{http.MethodGet, "/audit-records", "Who changed what, newest first. No value that anyone sent is in a record. An admin only", accessAdmin, tagService, nil, false},
	{http.MethodGet, "/audit-records/export", "Every audit record that the filters match, as a file. An admin only", accessAdmin, tagService, nil, false},

	// ---- projects ----
	{http.MethodGet, "/projects", "List projects", accessViewer, kindProjects, nil, false},
	{http.MethodPost, "/projects", "Create a project", accessAdmin, kindProjects, []v1Field{
		{"displayName", jsonString, "The name shown in the dashboard. Made up when it is not sent", false},
		{formRegion, jsonString, "The region it runs in", false},
	}, false},
	{http.MethodGet, "/projects/{name}", "One project", accessViewer, kindProjects, nil, false},
	{http.MethodPatch, "/projects/{name}", "Change a project's settings", accessAdmin, kindProjects, []v1Field{
		{"displayName", jsonString, "The name shown in the dashboard", false},
		{"environments", jsonArray, "The environments the project has", false},
		{formRegion, jsonString, "The region it runs in", false},
	}, false},
	{http.MethodDelete, "/projects/{name}", "Delete a project and everything in it", accessAdmin, kindProjects, []v1Field{fieldConfirm}, false},
	{http.MethodPost, "/projects/{name}/deploy", "Deploy every pending change in an environment", accessAdmin, kindProjects, []v1Field{{formEnvironment, jsonString, "The environment", true}}, false},
	{http.MethodPost, "/projects/{name}/environments", "Add an environment", accessAdmin, kindProjects, []v1Field{{formEnvironment, jsonString, "The new environment", true}}, false},
	{http.MethodPost, "/projects/{name}/compliance", "Set the node tags every workload of the project must run on", accessAdmin, kindProjects, []v1Field{
		{"requiredTags", jsonArray, "Tags such as hipaa. Every one must be a compliance tag on the nodes that carry it", false},
	}, false},
	{http.MethodGet, "/projects/{name}/compliance", "The project's required tags and where it falls short of them", accessViewer, kindProjects, nil, false},
	{http.MethodGet, "/projects/{name}/network", "Who can reach the project's services, and whether they are kept away from the cluster's machines", accessViewer, kindProjects, nil, false},
	{http.MethodPost, "/projects/{name}/network", "Choose who can reach the project's services", accessAdmin, kindProjects, []v1Field{
		{"isolation", jsonString, "Project or None", true},
		{"allowFromProjects", jsonArray, "Other projects allowed to reach this one", false},
		{formBlockNodeAddresses, jsonBoolean, "Keep the project's services away from the machines the cluster runs on. Left as it is when not sent", false},
	}, false},
	{http.MethodGet, "/projects/{name}/quota", "What the project is capped at, and what its environments ask for together", accessViewer, kindProjects, nil, false},
	{http.MethodPost, "/projects/{name}/quota", "Cap what each environment, and the whole project, can use. A limit that is not sent stays as it is; one sent empty is removed", accessAdmin, kindProjects, []v1Field{
		{formQuotaCPU, jsonString, "The most CPU one environment's pods may ask for, such as 4 or 500m", false},
		{formQuotaMemory, jsonString, "The most memory one environment's pods may ask for, such as 8Gi", false},
		{formQuotaStorage, jsonString, "The most disk one environment's volumes may ask for, such as 50Gi", false},
		{formQuotaPods, jsonInteger, "The most pods one environment may have at once", false},
		{formProjectQuotaCPU, jsonString, "The most CPU the whole project's pods may ask for, added up over its environments", false},
		{formProjectQuotaMemory, jsonString, "The most memory the whole project's pods may ask for", false},
		{formProjectQuotaStorage, jsonString, "The most disk the whole project's volumes may ask for", false},
		{formProjectQuotaPods, jsonInteger, "The most pods the whole project may have at once", false},
	}, false},
	{http.MethodPost, "/projects/{name}/variables/save", "Set a shared variable", accessAdmin, kindProjects, []v1Field{
		{pathNameParam, jsonString, "The variable's name", true}, {formEnvironment, jsonString, "The environment", true},
		{"value", jsonString, "The value", true}, {"secret", jsonBoolean, "Keep the value secret", false},
	}, false},
	{http.MethodPost, "/projects/{name}/export", "Export a project as a bundle (application/gzip): its definition, with its services, databases and buckets, and none of its secret values. Add ?summary=true for the manifest alone, as JSON: what has to be entered again on the target, and what a bundle cannot carry. It only reads", accessAdmin, kindProjects, nil, false},
	{http.MethodPost, "/projects/import", "Make a new project from a bundle that another cluster (or this one) exported. Send the bundle as the body (Content-Type: application/gzip) with ?dryRun=true&name=&region=&keepProjectId=true, or as JSON with the same fields and the bundle's base64 as bundle. A dry run says what would be made and what the cluster lacks, and changes nothing. An import makes drafts: nothing runs until it is deployed", accessAdmin, kindProjects, []v1Field{
		{"bundle", jsonString, "The bundle, base64. Send the raw bytes as the body instead when the body is not JSON", false},
		{"dryRun", jsonBoolean, "Only say what would be made", false},
		{pathNameParam, jsonString, "The new project's name. Default: the name in the bundle. Refused when a project you can see has it", false},
		{formRegion, jsonString, "Put the project in this region instead of the bundle's", false},
		{"keepProjectId", jsonBoolean, "Make the project under the id it had, which database backups are filed under. For the platform's administrators", false},
	}, false},
	{http.MethodGet, "/projects/{name}/metrics", "CPU, memory and network over time for a project", accessViewer, kindProjects, nil, false},
	{http.MethodGet, "/projects/{name}/logs", "Recent logs of the project's services", accessObserver, kindProjects, nil, false},
	{http.MethodGet, "/projects/{name}/logs/stream", "Follow the project's logs", accessObserver, kindProjects, nil, true},
	{http.MethodGet, "/projects/{name}/logs/history", "Older logs, from the logging add-on", accessObserver, kindProjects, nil, false},

	// ---- apps ----
	{http.MethodGet, "/apps", "List services. Filter with ?project= and ?environment=", accessProject, kindApps, nil, false},
	{http.MethodPost, "/apps", "Create a service", accessAdmin, kindApps, []v1Field{
		fieldProject, fieldEnv,
		{pathNameParam, jsonString, "The service's name", false},
		{"source", jsonString, "image, git or function", true},
		{"image", jsonString, "For an image source: the image", false},
		{"repository", jsonString, "For a git source: owner/repo", false},
		{"branch", jsonString, "For a git source: the branch", false},
		{"dockerfile", jsonString, "For a git source: the path of the Dockerfile. Without one, Geass works out how to build", false},
		{"context", jsonString, "For a git source: the directory to build", false},
		{"waitForCI", jsonBoolean, "For a git source: wait for the checks of a commit before a deploy", false},
		{"runtime", jsonString, "For a function: bun, node or python", false},
		{jsonKeyCode, jsonString, "For a function: its source", false},
		{"mode", jsonString, "For a function: http (a program that serves HTTP, the default) or event (a handler that is given an event)", false},
		{"functionTriggers", jsonArray, "For a function: its schedules, each {name, schedule, path?, payload?}", false},
		{"port", jsonInteger, "The port it serves on", false},
		{"cpu", jsonString, "The CPU it reserves, one of 100m, 250m, 500m, 1 or 2 (default 100m)", false},
		{"memory", jsonString, "The memory it reserves, one of 128Mi, 256Mi, 512Mi, 1Gi, 2Gi or 4Gi (default 128Mi)", false},
		{"cpuMax", jsonString, "The most CPU it may use when the server has room. Default: the same as cpu", false},
		{"memoryMax", jsonString, "The most memory it may use when the server has room. Default: the same as memory", false},
		{"cpuRequest", jsonString, "With cpuLimit, instead of cpu and cpuMax: the exact CPU it reserves, of any size, such as 150m. A limit sent without a request is also the request, and the other way round", false},
		{"cpuLimit", jsonString, "With cpuRequest, instead of cpu and cpuMax: the exact most CPU it may use, of any size, not below cpuRequest", false},
		{"memoryRequest", jsonString, "With memoryLimit, instead of memory and memoryMax: the exact memory it reserves, of any size, such as 300Mi", false},
		{"memoryLimit", jsonString, "With memoryRequest, instead of memory and memoryMax: the exact most memory it may use, of any size, not below memoryRequest", false},
		{"replicas", jsonInteger, "How many copies run (default 1)", false},
		{"autoscaling", jsonBoolean, "Add copies when the service is busy", false},
		{"minReplicas", jsonInteger, "With autoscaling: the fewest copies", false},
		{"maxReplicas", jsonInteger, "With autoscaling: the most copies", false},
		{"targetCPU", jsonInteger, "With autoscaling: the CPU use, in percent, to stay near", false},
		{"host", jsonString, "The main public hostname", false},
		{"draft", jsonBoolean, "Save it as a draft to deploy later. This is what happens when neither draft nor deploy is given", false},
		{formDeploy, jsonBoolean, "Deploy it as soon as it is saved, instead of leaving a draft. Cannot be combined with draft", false},
	}, false},
	{http.MethodGet, "/apps/{name}", "One service, with its settings and status", accessProject, kindApps, nil, false},
	{http.MethodPatch, "/apps/{name}", "Change a service's settings. They apply when it is next deployed, unless live", accessProject, kindApps, []v1Field{
		{"port", jsonInteger, "The port it serves on", false}, {"image", jsonString, "The image", false},
		{"cpu", jsonString, "The CPU it reserves, one of 100m, 250m, 500m, 1 or 2", false},
		{"memory", jsonString, "The memory it reserves, one of 128Mi, 256Mi, 512Mi, 1Gi, 2Gi or 4Gi", false},
		{"cpuMax", jsonString, "The most CPU it may use when the server has room, one of the sizes above and not below cpu. Empty means the same as cpu. Left out, it keeps the ceiling it has", false},
		{"memoryMax", jsonString, "The most memory it may use when the server has room, one of the sizes above and not below memory. Empty means the same as memory. Left out, it keeps the ceiling it has. A service over it is restarted", false},
		{"cpuRequest", jsonString, "With cpuLimit, instead of cpu and cpuMax: the exact CPU it reserves, of any size, such as 150m. A limit sent without a request is also the request, and the other way round", false},
		{"cpuLimit", jsonString, "With cpuRequest, instead of cpu and cpuMax: the exact most CPU it may use, of any size, not below cpuRequest", false},
		{"memoryRequest", jsonString, "With memoryLimit, instead of memory and memoryMax: the exact memory it reserves, of any size, such as 300Mi", false},
		{"memoryLimit", jsonString, "With memoryRequest, instead of memory and memoryMax: the exact most memory it may use, of any size, not below memoryRequest", false},
		{"replicas", jsonInteger, "How many copies run", false}, {formDeploy, jsonBoolean, "Deploy straight away", false},
		{"functionCode", jsonString, "For a function: its source", false}, {"functionRuntime", jsonString, "For a function: bun, node or python", false},
		{"functionMode", jsonString, "For a function: http or event", false},
		{"functionTriggers", jsonArray, "For a function: its schedules, each {name, schedule, path?, payload?}. They apply when it is next deployed. An empty string removes them all", false},
		{"scaleToZero", jsonString, "on to stop the service when idle and start it on the next request, off to keep it running. Takes effect at once", false},
		{"idleSeconds", jsonInteger, "How long without requests before it stops, 30 to 86400 (default 300)", false},
		{"scaleToZeroMax", jsonInteger, "At most how many copies run when awake, 1 to 100 (default 3)", false},
		{"repository", jsonString, "For a Git service: owner/repo", false},
		{"branch", jsonString, "For a Git service: the branch", false},
		{"dockerfile", jsonString, "For a Git service: the path of the Dockerfile. Without one, Geass works out how to build", false},
		{"context", jsonString, "For a Git service: the directory to build", false},
		{"waitForCI", jsonBoolean, "For a Git service: wait for the checks of a commit before a deploy", false},
		{"watchPatterns", jsonString, "For a Git service: only pushes that change these paths start a build, one path on each line", false},
		{"workingDir", jsonString, "The directory the service starts in", false},
		{"buildCache", jsonBoolean, "Keep what a build can use again", false},
		{formBuildRunner, jsonString, "For a Git service: the build runner of the next builds. geass is the built-in one, and an empty string selects the project's. Takes effect at once", false},
		{"autoscaling", jsonBoolean, "Add copies when the service is busy", false},
		{"minReplicas", jsonInteger, "With autoscaling: the fewest copies", false},
		{"maxReplicas", jsonInteger, "With autoscaling: the most copies", false},
		{"targetCPU", jsonInteger, "With autoscaling: the CPU use, in percent, to stay near", false},
		{"tls", jsonBoolean, "Serve the hostname with HTTPS", false},
		{"readinessPath", jsonString, "The path that answers when a copy is ready to take requests. An empty string removes the check", false},
		{"readinessPort", jsonInteger, "The port of that path", false},
		{"readinessPeriod", jsonInteger, "Seconds between two checks", false},
		{"readinessTimeout", jsonInteger, "Seconds to wait for an answer", false},
		{"readinessFailureThreshold", jsonInteger, "How many failures count", false},
		{"livenessPath", jsonString, "The path that answers when a copy is still working. An empty string removes the check", false},
		{"livenessPort", jsonInteger, "The port of that path", false},
		{"livenessPeriod", jsonInteger, "Seconds between two checks", false},
		{"livenessTimeout", jsonInteger, "Seconds to wait for an answer", false},
		{"livenessFailureThreshold", jsonInteger, "How many failures count", false},
		{"host", jsonString, "The main public hostname. Takes effect at once", false},
		{formRoutes, jsonString, "More routes beside the main host, one host or host/path on each line. An empty string removes them. Takes effect at once", false},
		{"command", jsonString, "The start command, split as a shell splits words: quote an argument that holds a space", false},
		{"args", jsonString, "The arguments of the start command, split the same way", false},
		{formCommit, jsonString, "For a Git service: build this commit only, and ignore later pushes. An empty string follows the branch again", false},
		{formRegistryUsername, jsonString, "For an image service: the username of a login to the image's registry, sent with registryPassword", false},
		{formRegistryPassword, jsonString, "The password or token of that login. It is never returned", false},
		{formRemoveRegistryLogin, jsonBoolean, "Remove the registry login", false},
	}, false},
	{http.MethodDelete, "/apps/{name}", "Delete a service", accessAdmin, kindApps, []v1Field{fieldConfirm}, false},
	{http.MethodGet, "/apps/{name}/status", "Everything a deploy leaves behind, in one read: state, replicas, build, last attempt", accessProject, kindApps, nil, false},
	{http.MethodGet, "/apps/{name}/deployments", "A service's deployment history, newest first", accessProject, kindApps, nil, false},
	{http.MethodGet, "/apps/{name}/deployments/{id}/logs", "The build and deploy logs of one deployment", accessProject, kindApps, nil, false},
	{http.MethodPost, "/apps/{name}/deploy", "Deploy a service's pending changes", accessProject, kindApps, nil, false},
	{http.MethodPost, "/apps/{name}/scale", "Set how many copies run. Takes effect at once", accessProject, kindApps, []v1Field{{"replicas", jsonInteger, "How many", true}}, false},
	{http.MethodPost, "/apps/{name}/rollback", "Go back to an earlier deployment", accessProject, kindApps, []v1Field{{"revision", jsonString, "The deployment to return to", true}}, false},
	{http.MethodPost, "/apps/{name}/build", "Start the build again", accessProject, kindApps, nil, false},
	{http.MethodPost, "/apps/{name}/build/cancel", "Cancel a running build", accessProject, kindApps, nil, false},
	{http.MethodPost, "/apps/{name}/retry-provision", "Try again after a failed deploy", accessProject, kindApps, nil, false},
	{http.MethodPost, "/apps/{name}/config/set", "Set a configuration value", accessProject, kindApps, []v1Field{{jsonKey, jsonString, "The name", true}, {"value", jsonString, "The value", true}}, false},
	{http.MethodPost, "/apps/{name}/config/delete", "Remove a configuration value", accessProject, kindApps, []v1Field{{jsonKey, jsonString, "The name", true}}, false},
	{http.MethodGet, "/secrets/key", "The public key a secret is sealed with before it is set", accessProject, kindApps, nil, false},
	{http.MethodPost, "/apps/{name}/secrets/set", "Set a secret", accessProject, kindApps, []v1Field{{jsonKey, jsonString, "The name", true}, {"value", jsonString, "The value", true}}, false},
	{http.MethodPost, "/apps/{name}/secrets/delete", "Remove a secret", accessProject, kindApps, []v1Field{{jsonKey, jsonString, "The name", true}}, false},
	{http.MethodGet, "/apps/{name}/variables", "A service's variables: secrets and attached references by name, plain configuration with its values. Secret values are never returned", accessObserver, kindApps, nil, false},
	{http.MethodGet, "/apps/{name}/logs", "Recent logs of a service, as {\"lines\": [...]} with one entry per line. Narrow them with ?tail=, ?since=, ?level= and ?q=", accessProject, kindApps, nil, false},
	{http.MethodGet, "/apps/{name}/logs/stream", "Follow a service's logs", accessProject, kindApps, nil, true},
	{http.MethodGet, "/apps/{name}/runtime", "A service's pods", accessProject, kindApps, nil, false},
	{http.MethodGet, "/apps/{name}/events", "What the cluster reported about the service, newest first: why a copy waits, fails to start or was stopped", accessProject, kindApps, nil, false},
	{http.MethodGet, "/apps/{name}/runs", "The runs of a function's schedules, newest first", accessProject, kindApps, nil, false},
	{http.MethodGet, "/apps/{name}/runs/{run}/logs", "The output of one run, as {\"lines\": [...]}", accessProject, kindApps, nil, false},
	{http.MethodGet, "/apps/{name}/metrics", "CPU, memory, network and requests over time", accessProject, kindApps, nil, false},

	// ---- databases ----
	{http.MethodGet, "/databases", "List databases", accessViewer, kindDatabases, nil, false},
	{http.MethodPost, "/databases", "Create a database", accessAdmin, kindDatabases, []v1Field{
		fieldProject, fieldEnv, {pathNameParam, jsonString, "The database's name", false},
		{"engine", jsonString, "postgres, mysql, mariadb, redis or sqlite", true}, {"highAvailability", jsonBoolean, "Run it replicated", false},
		{"version", jsonString, "The version of the engine. Default: the newest that Geass runs", false},
		{"cpu", jsonString, "The CPU it reserves, one of 100m, 250m, 500m, 1 or 2", false},
		{"memory", jsonString, "The memory it reserves, one of 128Mi, 256Mi, 512Mi, 1Gi, 2Gi or 4Gi", false},
		{"storageSize", jsonString, "The size of its disk, such as 10Gi. It can grow and not shrink", false},
		{"placement", jsonString, "InCluster (the default) or External, for a database that something else runs", false},
		{"provider", jsonString, "For an external database: AWS, PlanetScale or another provider that Geass names", false},
		{"mode", jsonString, "For an external database: Create or Connect", false},
		{"connectionRef", jsonString, "For an external database: the cloud connection", false},
		{"clusterSize", jsonString, "For PlanetScale: the size", false},
		{"host", jsonString, "For a database that Geass connects to: its address", false},
		{"port", jsonInteger, "For a database that Geass connects to: its port", false},
		{"databaseName", jsonString, "The name of the database in the server", false},
		{formUsername, jsonString, "For a database that Geass connects to: the user", false},
		{formPassword, jsonString, "For a database that Geass connects to: the password. It is never returned", false},
		{"draft", jsonBoolean, "Save it as a draft, with a made-up name when none is sent. A database always waits for a deploy", false},
	}, false},
	{http.MethodGet, "/databases/{name}", "One database", accessViewer, kindDatabases, nil, false},
	{http.MethodPatch, "/databases/{name}", "Change a database's settings", accessAdmin, kindDatabases, []v1Field{
		{"version", jsonString, "The version of the engine", false},
		{"cpu", jsonString, "The CPU it reserves, one of 100m, 250m, 500m, 1 or 2", false},
		{"memory", jsonString, "The memory it reserves, one of 128Mi, 256Mi, 512Mi, 1Gi, 2Gi or 4Gi", false},
		{"storageSize", jsonString, "The size of its disk, such as 10Gi. It can grow and not shrink", false},
		{"backups", jsonString, "on or off. Takes effect at once", false},
		{"backupRetentionDays", jsonInteger, "How many days backups are kept", false},
		{"clusterSize", jsonString, "For PlanetScale: the size, before the database is created", false},
		{"host", jsonString, "For a database that Geass connects to: its address", false},
		{"port", jsonInteger, "For a database that Geass connects to: its port", false},
		{"databaseName", jsonString, "For a database that Geass connects to: the name of the database", false},
		{formUsername, jsonString, "For a database that Geass connects to: the user", false},
		{formPassword, jsonString, "For a database that Geass connects to: the password. It is never returned", false},
	}, false},
	{http.MethodDelete, "/databases/{name}", "Delete a database", accessAdmin, kindDatabases, []v1Field{fieldConfirm}, false},
	{http.MethodPost, "/databases/{name}/deploy", "Deploy a database's pending changes", accessAdmin, kindDatabases, nil, false},
	{http.MethodGet, "/databases/{name}/connection", "How to connect. The password and URI only with ?reveal=true, to a workspace admin", accessAdmin, kindDatabases, nil, false},
	{http.MethodGet, "/databases/{name}/metrics", "CPU, memory, disk and network over time", accessViewer, kindDatabases, nil, false},
	{http.MethodGet, "/databases/{name}/events", "What the cluster reported about the database, newest first", accessObserver, kindDatabases, nil, false},
	{http.MethodGet, "/databases/{name}/runs", "The database's backup and restore runs, newest first", accessObserver, kindDatabases, nil, false},
	{http.MethodGet, "/databases/{name}/runs/{run}/logs", "The output of one run", accessObserver, kindDatabases, nil, false},
	{http.MethodPost, "/databases/restore", "Restore a backup into a new database", accessAdmin, kindDatabases, []v1Field{
		{"archive", jsonString, "The backup archive", true}, {"restorePoint", jsonString, "The restore point", false},
		{"time", jsonString, "Instead of a restore point, for Postgres: the moment to go back to, RFC 3339", false},
		{formEnvironment, jsonString, "The environment of the new database. Default: the one the backup is from", false},
	}, false},

	// ---- logical databases, buckets ----
	{http.MethodGet, "/logical-databases", "List logical databases", accessViewer, kindDatabases, nil, false},
	{http.MethodPost, "/logical-databases", "Create a database on a shared server", accessAdmin, kindDatabases, []v1Field{
		fieldProject, fieldEnv,
		{pathNameParam, jsonString, "The name to show", false},
		{"server", jsonString, "The ID of the database server that holds it", true},
		{formDatabase, jsonString, "The name of the database in the server", true},
		{"connectionLimit", jsonInteger, "The most connections at one time, 1 to 1000", false},
		{"draft", jsonBoolean, "Make up what is not sent, except the server", false},
	}, false},
	{http.MethodGet, "/logical-databases/{name}", "One logical database", accessViewer, kindDatabases, nil, false},
	{http.MethodDelete, "/logical-databases/{name}", "Delete a logical database", accessAdmin, kindDatabases, []v1Field{fieldConfirm}, false},
	{http.MethodGet, "/logical-databases/{name}/connection", "How to connect, as for a database", accessAdmin, kindDatabases, nil, false},
	{http.MethodGet, "/logical-databases/{name}/events", "What the cluster reported about the logical database", accessObserver, kindDatabases, nil, false},
	{http.MethodGet, "/logical-databases/{name}/runs", "The runs that create and remove the logical database", accessObserver, kindDatabases, nil, false},
	{http.MethodGet, "/logical-databases/{name}/runs/{run}/logs", "The output of one run", accessObserver, kindDatabases, nil, false},
	{http.MethodGet, "/object-stores", "List buckets", accessViewer, kindObjectStores, nil, false},
	{http.MethodPost, "/object-stores", "Create a bucket", accessAdmin, kindObjectStores, []v1Field{
		fieldProject, fieldEnv,
		{pathNameParam, jsonString, "The name to show", false},
		{"bucket", jsonString, "The name of the bucket. Default: the name", false},
		{"placement", jsonString, "InCluster (the default) or External, for a bucket at AWS", false},
		{"region", jsonString, "For an external bucket: its region", false},
		{"connectionRef", jsonString, "For an external bucket: the cloud connection", false},
		{"createBucket", jsonBoolean, "For an external bucket: create it, and not only connect to it", false},
		{"draft", jsonBoolean, "Save it without a bucket name, to finish later", false},
	}, false},
	{http.MethodGet, "/object-stores/{name}", "One bucket", accessViewer, kindObjectStores, nil, false},
	{http.MethodPatch, "/object-stores/{name}", "Change a bucket's settings", accessAdmin, kindObjectStores, []v1Field{
		{"bucket", jsonString, "The name of the bucket", false},
		{"connectionRef", jsonString, "For an external bucket: the cloud connection", false},
	}, false},
	{http.MethodPost, "/object-stores/{name}/deploy", "Deploy a bucket's pending changes", accessAdmin, kindObjectStores, nil, false},
	{http.MethodGet, "/object-stores/{name}/events", "What the cluster reported about the bucket", accessObserver, kindObjectStores, nil, false},
	{http.MethodDelete, "/object-stores/{name}", "Delete a bucket", accessAdmin, kindObjectStores, []v1Field{fieldConfirm}, false},

	// ---- nodes ----
	{http.MethodGet, "/nodes", "The cluster's nodes, with their region, zone and tags", accessViewer, tagNodes, nil, false},
	{http.MethodPost, "/nodes/{name}/placement", "Set a node's region, zone and tags", accessAdmin, tagNodes, []v1Field{
		{formRegion, jsonString, "The region", false}, {"zone", jsonString, "The site", false},
		{"tags", jsonArray, "The node's tags", false}, {"reserved", jsonArray, "Tags to reserve the node for", false},
		{"compliance", jsonArray, "Tags that are compliance tags, which are always reserved", false},
	}, false},
	{http.MethodPost, "/nodes/{name}/cordon", "Cordon a node: what runs on it stays, and no new service starts there. Refused for the last node that can start new services", accessAdmin, tagNodes, nil, false},
	{http.MethodPost, "/nodes/{name}/uncordon", "Uncordon a node. Refused for a node that Geass cordoned itself, to upgrade it or to empty it", accessAdmin, tagNodes, nil, false},
	// ---- machines: clouds, pools and single servers ----
	{http.MethodGet, "/compute/providers", "The clouds Geass can create machines at, and the credentials and settings each takes", accessViewer, tagCompute, nil, false},
	{http.MethodGet, "/compute/sizes", "The machine sizes a cloud offers in a region, cheapest first. Send ?connection= and ?region=", accessAdmin, tagCompute, nil, false},
	{http.MethodGet, "/connections", "Connections to clouds, with whether the cloud accepts them and what depends on them", accessViewer, tagCompute, nil, false},
	{http.MethodPost, "/connections", "Connect a cloud so that Geass can create machines there. The credentials are stored in a Secret and never shown again", accessAdmin, tagCompute, []v1Field{
		{pathNameParam, jsonString, "A name for the connection", true},
		{"provider", jsonString, "The cloud: see /compute/providers", true},
		{"purposes", jsonArray, "Compute (the default for a cloud that creates machines), and for AWS also Storage or Database", false},
		{formRegion, jsonString, "The connection's default region", false},
		{"credentials", jsonString, "Not a field: send each credential the provider names under its own key (token, accessKeyId, ...)", false},
	}, false},
	{http.MethodGet, "/connections/{name}", "One connection", accessViewer, tagCompute, nil, false},
	{http.MethodPatch, "/connections/{name}", "Change a connection's purposes or default region, or replace credentials (send only the ones that change)", accessAdmin, tagCompute, []v1Field{
		{"purposes", jsonArray, "Storage, Database and Compute", false},
		{formRegion, jsonString, "The default region", false},
	}, false},
	{http.MethodDelete, "/connections/{name}", "Remove a connection and its credentials. Refused while a pool or a machine depends on it", accessAdmin, tagCompute, []v1Field{fieldConfirm}, false},
	{http.MethodPost, "/connections/{name}/verify", "Ask the cloud again whether it accepts the connection's credentials", accessAdmin, tagCompute, nil, false},
	// ---- build runners ----
	{http.MethodGet, "/build-runners", "Where images can be built besides the servers that run the services: servers kept for builds, a BuildKit server, Depot, and GitHub Actions. With what is selected for the project of ?project=, or for the organization or the platform", accessViewer, tagBuilds, nil, false},
	{http.MethodPost, "/build-runners", "Add a build runner. Its credentials are stored in a Secret and never shown again. Only the platform's administrators add one of the type Servers", accessAdmin, tagBuilds, append([]v1Field{
		{pathNameParam, jsonString, "A name for the runner", true},
		{formRunnerType, jsonString, "Servers, BuildKit, Depot or GitHubActions. It cannot change later", true},
		{formProject, jsonString, "The project the runner is for. Without one, it is for all projects of the organization, or of the platform", false},
		{jsonOrg, jsonString, "For the platform's administrators: the organization the runner is for", false},
	}, buildRunnerFields...), false},
	{http.MethodPost, "/build-runners/default", "Select the runner that a project, an organization or the whole platform builds on. A service can have one of its own: see PATCH /apps/{name}", accessAdmin, tagBuilds, []v1Field{
		{formRunner, jsonString, "The runner's name. geass is the built-in one, and an empty string selects none, so that the next level decides", true},
		{formProject, jsonString, "The project. Without one, the runner is selected for the organization, or for the platform", false},
		{jsonOrg, jsonString, "For the platform's administrators: the organization", false},
	}, false},
	{http.MethodGet, "/build-runners/{name}", "One build runner", accessViewer, tagBuilds, nil, false},
	{http.MethodPatch, "/build-runners/{name}", "Change a build runner, or replace credentials (send only the ones that change)", accessAdmin, tagBuilds, buildRunnerFields, false},
	{http.MethodDelete, "/build-runners/{name}", "Remove a build runner and its credentials. Refused while something is set to build on it", accessAdmin, tagBuilds, []v1Field{fieldConfirm}, false},
	{http.MethodPost, "/build-runners/{name}/test", "Test a build runner again", accessAdmin, tagBuilds, nil, false},
	{http.MethodGet, "/pools", "Pools of nodes, with what each has and is doing", accessViewer, tagCompute, nil, false},
	{http.MethodPost, "/pools", "Make a pool of nodes: machines created at a cloud, or servers of yours joined when needed", accessAdmin, tagCompute, []v1Field{
		{pathNameParam, jsonString, "The pool's name", true},
		{"connection", jsonString, "The cloud connection that creates the machines (or send inventory instead)", false},
		{"inventory", jsonArray, "Instead of a connection, servers you own: each {name, address, sshUser, sshPort?, sshKeySecret?}", false},
		{"inventoryKey", jsonString, "The SSH private key of the inventory's servers, stored as a Secret", false},
		{formRegion, jsonString, "The cloud's own region or location", false},
		{"size", jsonString, "The cloud's name for a machine size, such as cx23 or t3.medium", false},
		{"fallbackSizes", jsonArray, "Sizes to try, in order, when the cloud has no room for size", false},
		{"fallbackRegions", jsonArray, "Regions to try, in order, when the cloud has no room in region", false},
		{"image", jsonString, "The operating system image. Default: the cloud's Ubuntu 24.04", false},
		{"spot", jsonBoolean, "Use the cloud's cheaper machines that it may take back", false},
		{"addressType", jsonString, "Public (the default) or Private", false},
		{formPoolSettings, jsonObject, "Settings of the cloud (a subnet, a firewall)", false},
		{"placementRegion", jsonString, "The region the nodes carry, for placing projects", false},
		{"placementZone", jsonString, "The site the nodes carry", false},
		{"tags", jsonArray, "Node tags the nodes carry", false},
		{"reservedTags", jsonArray, "Of those, the tags that keep everything else off the nodes", false},
		{"storage", jsonString, "None (the default: no databases or volumes on these nodes) or Allow", false},
		{"minNodes", jsonInteger, "The fewest nodes the pool has. A pool that does not autoscale has exactly this many", false},
		{"maxNodes", jsonInteger, "The most nodes the pool ever has. Required", true},
		{"autoscaling", jsonBoolean, "Add nodes when pods cannot start, and remove idle ones", false},
		{"scaleUpDelaySeconds", jsonInteger, "How long pods must be unable to start before a node is added (default 30)", false},
		{"maxScaleUp", jsonInteger, "The most nodes added in one step (default 5)", false},
		{"scaleDownUtilizationPercent", jsonInteger, "A node used less than this is a candidate for removal (default 50)", false},
		{"scaleDownAfterMinutes", jsonInteger, "How long a node must be a candidate before it goes (default 10)", false},
		{"scaleDownDelayAfterAddMinutes", jsonInteger, "No removals this long after a node was added (default 10)", false},
		{"minNodeLifetimeMinutes", jsonInteger, "A node lives at least this long, for clouds that bill each started hour", false},
		{"spareNodes", jsonInteger, "Empty nodes kept ready for a burst", false},
		{"orphanPolicy", jsonString, "Report (the default) or Delete machines at the cloud that no node owns", false},
	}, false},
	{http.MethodGet, "/pools/{name}", "One pool, with its nodes", accessViewer, tagCompute, nil, false},
	{http.MethodPatch, "/pools/{name}", "Change a pool. Size, region and settings apply to nodes made from then on", accessAdmin, tagCompute, []v1Field{
		{"minNodes", jsonInteger, "The fewest nodes", false}, {"maxNodes", jsonInteger, "The most nodes", false},
		{"autoscaling", jsonBoolean, "Follow load between the minimum and the maximum", false},
		{"suspend", jsonBoolean, "Stop adding and removing nodes", false},
		{"size", jsonString, "The size of nodes made from now on", false},
	}, false},
	{http.MethodDelete, "/pools/{name}", "Delete a pool, its nodes and their machines", accessAdmin, tagCompute, []v1Field{fieldConfirm}, false},
	{http.MethodPost, "/pools/{name}/resume", "End the pause of a pool that stopped after repeated failures, and forget them", accessAdmin, tagCompute, nil, false},
	{http.MethodPost, "/servers", "Add a server: a machine created at a cloud (send connection and size), or one you have (send address and sshUser)", accessAdmin, tagCompute, []v1Field{
		{pathNameParam, jsonString, "The server's name. Made up for a machine at a cloud when left out", false},
		{"source", jsonString, "cloud or existing. Default: cloud, or existing when an address is sent", false},
		{"connection", jsonString, "For a cloud: the connection", false},
		{formRegion, jsonString, "For a cloud: its region", false},
		{"size", jsonString, "For a cloud: the machine size", false},
		{"image", jsonString, "For a cloud: the image", false},
		{formPoolSettings, jsonObject, "For a cloud: its settings", false},
		{"address", jsonString, "For a server you have: where Geass reaches it over SSH", false},
		{"sshUser", jsonString, "For a server you have: a user that is root or can sudo without a password", false},
		{"sshPort", jsonInteger, "For a server you have: the SSH port (default 22)", false},
		{"sshPrivateKey", jsonString, "For a server you have: the SSH private key, stored as a Secret", false},
		{"sshKeySecret", jsonString, "For a server you have: a Secret that already holds the key", false},
		{"knownHosts", jsonString, "For a server you have: its host keys, to pin it", false},
		{"placementRegion", jsonString, "The region the node carries", false},
		{"placementZone", jsonString, "The site the node carries", false},
		{"tags", jsonArray, "Node tags", false},
		{"storage", jsonString, "None or Allow (the default for a single server)", false},
	}, false},
	{http.MethodGet, "/servers", "The servers Geass joins to the cluster, with the phase of each and, for one that failed, why. A server that has not joined is here and in no list of nodes", accessViewer, tagCompute, nil, false},
	{http.MethodPost, "/servers/{name}/retry", "Start a server that failed to join over. Refused for a server that has not failed", accessAdmin, tagCompute, nil, false},
	{http.MethodPost, "/servers/{name}/host-keys", "Replace the host keys Geass accepts from a server you have, for example after you rebuilt the machine. Only the lines for that server change", accessAdmin, tagCompute, []v1Field{
		{"knownHosts", jsonString, "The lines that ssh-keyscan prints for the server", true},
	}, false},
	{http.MethodDelete, "/servers/{name}", "Remove a server that was added on its own: its services move elsewhere and a machine made for it is deleted. For a server that joined with a command, uninstall in the answer is what to run on the machine", accessAdmin, tagCompute, []v1Field{fieldConfirm}, false},
	{http.MethodGet, "/cluster/metrics", "What services use across the cluster, and what the machines are doing", accessViewer, tagNodes, nil, false},
	{http.MethodGet, "/operator/metrics", "How the operator is doing", accessViewer, tagNodes, nil, false},

	{http.MethodPost, "/projects/{name}/github/install", "Connect a project to GitHub. The answer is where to install the cluster's App", accessAdmin, kindProjects, []v1Field{
		{formEnvironment, jsonString, "The environment the person came from", false},
	}, false},

	// ---- templates ----
	{http.MethodGet, "/templates", "Catalog and saved templates", accessObserver, tagTemplates, nil, false},
	{http.MethodPost, "/templates", "Save an environment of a project as a template. The values of secrets are left out", accessAdmin, tagTemplates, []v1Field{
		fieldProject, fieldEnv,
		{pathNameParam, jsonString, "The name of the template", true},
		{schemaDescription, jsonString, "What it is for", false},
	}, false},
	{http.MethodDelete, "/templates/{id}", "Delete a saved template", accessAdmin, tagTemplates, nil, false},
	{http.MethodPost, "/templates/{id}/deploy", "Make the resources of a template in an environment, as drafts. Deploy the environment to start them", accessAdmin, tagTemplates, []v1Field{fieldProject, fieldEnv}, false},

	// ---- for project tokens ----
	{http.MethodGet, "/token/services", "The services a project token can deploy, and whether they are ready", accessProject, tagTokens, nil, false},
	{http.MethodPost, "/token/deploy", "Deploy every pending change in the token's environment", accessProject, tagTokens, nil, false},
}

var pathParameter = regexp.MustCompile(`\{([^}]+)\}`)

// v1OpenAPI is the API described in OpenAPI 3.
func v1OpenAPI() map[string]any {
	schemas := newV1Schemas()
	schemas.byName["Error"] = map[string]any{
		schemaType: jsonObject, "required": []string{dashboardLiteralError, jsonKeyCode},
		"properties": map[string]any{
			dashboardLiteralError: map[string]any{schemaType: jsonString, schemaDescription: "What went wrong, for a person"},
			jsonKeyCode:           map[string]any{schemaType: jsonString, schemaDescription: "What went wrong, for a program, such as not_found"},
		},
	}
	paths := map[string]map[string]any{}
	for _, operation := range v1Operations {
		item := paths[operation.Path]
		if item == nil {
			item = map[string]any{}
			paths[operation.Path] = item
		}
		item[strings.ToLower(operation.Method)] = operationObject(operation, schemas)
	}
	scopes := make([]any, 0, len(apitokens.Scopes))
	for _, scope := range apitokens.Scopes {
		scopes = append(scopes, map[string]any{pathNameParam: scope.Name, schemaDescription: scope.Description, "platform": scope.Platform, "whole": scope.Whole})
	}
	return map[string]any{
		"openapi": "3.0.3",
		"info": map[string]any{
			"title":           "Geass API",
			"version":         "1",
			schemaDescription: "Deploy and run services, databases and buckets. Send `Authorization: Bearer <token>`, with a body of JSON. Every error is {\"error\": \"...\", \"code\": \"...\"}. New fields can appear in an answer at any time, so ignore the ones you do not know.",
		},
		"servers":  []map[string]string{{"url": "/api/v1"}},
		"security": []map[string][]string{{"bearer": {}}},
		"components": map[string]any{
			"securitySchemes": map[string]any{"bearer": map[string]any{schemaType: "http", "scheme": "bearer"}},
			"schemas":         schemas.byName,
		},
		"x-scopes": scopes,
		"paths":    paths,
	}
}

// APIDescription is the OpenAPI description as it is kept in api/openapi/v1.json, where the compatibility check and the
// SDKs read it.
func APIDescription() ([]byte, error) {
	raw, err := json.MarshalIndent(v1OpenAPI(), "", "  ")
	return append(raw, '\n'), err
}

func operationObject(operation v1Operation, schemas *v1Schemas) map[string]any {
	contract := operation.contract()
	object := map[string]any{
		"summary":     operation.Summary,
		"tags":        []string{operation.Tag},
		"operationId": operationID(operation),
		"x-access":    operation.Access,
		"responses":   responses(operation, schemas),
	}
	if action := auditNameOfOperation(operation); action != "" {
		object["x-audit-action"] = action
	}
	if contract.Scope != anyToken && contract.Scope != noScopedToken {
		object["x-scope"] = contract.Scope
	}
	parameters := make([]map[string]any, 0, len(contract.Query)+1)
	for _, match := range pathParameter.FindAllStringSubmatch(operation.Path, -1) {
		parameters = append(parameters, map[string]any{pathNameParam: match[1], "in": "path", "required": true, "schema": map[string]any{schemaType: jsonString}})
	}
	for _, field := range contract.Query {
		parameters = append(parameters, map[string]any{
			pathNameParam: field.Name, "in": "query", "required": field.Required, schemaDescription: field.Description, "schema": map[string]any{schemaType: field.Type},
		})
	}
	if len(parameters) > 0 {
		object["parameters"] = parameters
	}
	if operation.Access == accessPublic {
		object["security"] = []map[string][]string{}
	}
	if len(operation.Fields) > 0 {
		properties := map[string]any{}
		var required []string
		for _, field := range operation.Fields {
			properties[field.Name] = fieldSchema(field, schemas)
			if field.Required {
				required = append(required, field.Name)
			}
		}
		schema := map[string]any{schemaType: jsonObject, "properties": properties}
		if len(required) > 0 {
			slices.Sort(required)
			schema["required"] = required
		}
		if contract.OpenBody {
			schema["additionalProperties"] = true
		}
		object["requestBody"] = map[string]any{"required": len(required) > 0, "content": map[string]any{"application/json": map[string]any{"schema": schema}}}
	}
	return object
}

func fieldSchema(field v1Field, schemas *v1Schemas) map[string]any {
	schema := map[string]any{schemaType: field.Type}
	if t, ok := v1FieldTypes[field.Name]; ok {
		schema = schemas.of(t)
	} else if field.Type == jsonArray {
		schema["items"] = map[string]any{schemaType: jsonString}
	}
	schema[schemaDescription] = field.Description
	return schema
}

func responses(operation v1Operation, schemas *v1Schemas) map[string]any {
	contract := operation.contract()
	media, description := "application/json", "Success"
	if operation.Stream {
		media, description = "text/event-stream", "A stream of server-sent events. The data of each is JSON of this shape"
	}
	schema := schemas.of(reflect.TypeOf(contract.Reply))
	if contract.File != "" {
		media, description, schema = contract.File, "A file", map[string]any{schemaType: jsonString}
	}
	out := map[string]any{strconv.Itoa(cmp.Or(contract.Status, http.StatusOK)): map[string]any{
		schemaDescription: description, "content": map[string]any{media: map[string]any{"schema": schema}},
	}}
	failure := map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/Error"}}}
	for _, status := range []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound} {
		out[strconv.Itoa(status)] = map[string]any{schemaDescription: http.StatusText(status), "content": failure}
	}
	return out
}

func operationID(operation v1Operation) string {
	segments := strings.Split(strings.Trim(operation.Path, "/"), "/")
	parts := make([]string, 0, 1+len(segments))
	parts = append(parts, strings.ToLower(operation.Method))
	for _, segment := range segments {
		segment = strings.NewReplacer("{", "", "}", "").Replace(segment)
		parts = append(parts, strings.ToUpper(segment[:1])+segment[1:])
	}
	return strings.Join(parts, "")
}

func (s *Server) v1OpenAPIHandler(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(v1OpenAPI())
}
