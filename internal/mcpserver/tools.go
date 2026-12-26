package mcpserver

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/degoke/geass/pkg/client"
)

// ---- inputs ----

// keyApp is the name of the field every service tool answers with.
const keyApp = "app"

type noInput struct{}

type listInput struct {
	Project     string `json:"project,omitempty" jsonschema:"only resources in this project"`
	Environment string `json:"environment,omitempty" jsonschema:"only resources in this environment, such as production"`
}

type appInput struct {
	App string `json:"app" jsonschema:"the service's name, as listed by list_apps"`
}

type activityInput struct {
	Kind string `json:"kind,omitempty" jsonschema:"apps (default), databases, object-stores or logical-databases"`
	Name string `json:"name" jsonschema:"the resource's name"`
}

type runLogsInput struct {
	Kind string `json:"kind,omitempty" jsonschema:"apps (default), databases or logical-databases"`
	Name string `json:"name" jsonschema:"the resource's name"`
	Run  string `json:"run" jsonschema:"the run, as list_runs names it"`
}

type updateAppInput struct {
	App     string    `json:"app" jsonschema:"the service"`
	Host    *string   `json:"host,omitempty" jsonschema:"the main public hostname. Takes effect at once"`
	Routes  *[]string `json:"routes,omitempty" jsonschema:"routes beside the main host, each host or host/path. An empty list removes them. Takes effect at once"`
	Command *string   `json:"command,omitempty" jsonschema:"the start command, split as a shell splits words"`
	Args    *string   `json:"args,omitempty" jsonschema:"the arguments of the start command, split the same way: quote an argument that holds a space"`
	Commit  *string   `json:"commit,omitempty" jsonschema:"for a Git service: build this commit only. An empty string follows the branch again"`
	Deploy  bool      `json:"deploy,omitempty" jsonschema:"deploy now, so that every setting applies"`
}

func activityKind(kind string) string {
	if kind == "" {
		return "apps"
	}
	return kind
}

type nameInput struct {
	Name string `json:"name" jsonschema:"the resource's name"`
}

type projectInput struct {
	Project string `json:"project" jsonschema:"the project's name"`
}

// setQuotaInput names the limits to change. A limit that is left out keeps its value, and one given as an empty
// string is removed, which is why these can be absent: "not given" and "empty" are different things. A limit is an
// amount such as "500m" or "8Gi", or a plain number, and agents send numbers as numbers (4, 20) as often as strings, so a
// field takes either.
type setQuotaInput struct {
	Project        string `json:"project" jsonschema:"the project's name"`
	CPU            any    `json:"cpu,omitempty" jsonschema:"the most CPU one environment's pods may ask for, such as 4 or 500m; empty removes the limit"`
	Memory         any    `json:"memory,omitempty" jsonschema:"the most memory one environment's pods may ask for, such as 8Gi; empty removes the limit"`
	Storage        any    `json:"storage,omitempty" jsonschema:"the most disk one environment's volumes may ask for, such as 50Gi; empty removes the limit"`
	Pods           any    `json:"pods,omitempty" jsonschema:"the most pods one environment may have at once, such as 20; empty removes the limit"`
	ProjectCPU     any    `json:"project_cpu,omitempty" jsonschema:"the most CPU the whole project's pods may ask for, added up over its environments; empty removes the limit"`
	ProjectMemory  any    `json:"project_memory,omitempty" jsonschema:"the most memory the whole project's pods may ask for; empty removes the limit"`
	ProjectStorage any    `json:"project_storage,omitempty" jsonschema:"the most disk the whole project's volumes may ask for; empty removes the limit"`
	ProjectPods    any    `json:"project_pods,omitempty" jsonschema:"the most pods the whole project may have at once; empty removes the limit"`
}

// fields is the limits the agent named, by the names the API uses.
func (in setQuotaInput) fields() map[string]string {
	fields := map[string]string{}
	for name, value := range map[string]any{
		"cpu": in.CPU, "memory": in.Memory, "storage": in.Storage, "pods": in.Pods,
		"projectCpu": in.ProjectCPU, "projectMemory": in.ProjectMemory, "projectStorage": in.ProjectStorage, "projectPods": in.ProjectPods,
	} {
		switch typed := value.(type) {
		case nil:
		case string:
			fields[name] = strings.TrimSpace(typed)
		case float64:
			fields[name] = strconv.FormatFloat(typed, 'f', -1, 64)
		default:
			fields[name] = strings.TrimSpace(fmt.Sprint(typed))
		}
	}
	return fields
}

type metricsInput struct {
	Name   string `json:"name" jsonschema:"the service, database or project to measure"`
	Kind   string `json:"kind,omitempty" jsonschema:"apps (default), databases or projects"`
	Window string `json:"window,omitempty" jsonschema:"how far back: 15m, 1h (default), 6h or 24h"`
}

// defaultMetricsWindow is the window app_metrics asks for when the agent gives none. The API's own default is
// shorter (15m); the tool says 1h, as the command line's --window does, and sends it.
const defaultMetricsWindow = "1h"

// maxDeploymentLogLines is how many lines of each stage deployment_logs returns, from the end: a build or a
// rollout says why it failed last, and a result too long is cut from the end it would be read from.
const maxDeploymentLogLines = 200

type logsInput struct {
	App    string `json:"app" jsonschema:"the service's name"`
	Tail   int    `json:"tail,omitempty" jsonschema:"how many of the newest lines to return (default 100, at most 500). level and search look through the most recent lines only, so raise this to look further back"`
	Since  string `json:"since,omitempty" jsonschema:"only lines newer than this long ago, such as 15m or 2h"`
	Level  string `json:"level,omitempty" jsonschema:"only this level: error, warn, info or debug"`
	Search string `json:"search,omitempty" jsonschema:"only lines containing this text"`
}

type deploymentLogsInput struct {
	App        string `json:"app" jsonschema:"the service's name"`
	Deployment string `json:"deployment" jsonschema:"a deployment id from app_deployments"`
}

type deployInput struct {
	App            string `json:"app" jsonschema:"the service to deploy"`
	Wait           bool   `json:"wait,omitempty" jsonschema:"wait until it is ready or has failed, and return the outcome (recommended)"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty" jsonschema:"how long to wait (default 300, at most 900)"`
}

type rebuildInput struct {
	App            string `json:"app" jsonschema:"the service to build again"`
	Wait           bool   `json:"wait,omitempty" jsonschema:"wait for the build and rollout, and return the outcome (recommended)"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty" jsonschema:"how long to wait (default 300, at most 900)"`
}

type scaleInput struct {
	App      string `json:"app" jsonschema:"the service to scale"`
	Replicas int    `json:"replicas" jsonschema:"how many copies should run, 0 or more"`
}

type sleepInput struct {
	App         string `json:"app" jsonschema:"the service to change"`
	Enabled     bool   `json:"enabled" jsonschema:"true to stop it when idle and start it on the next request, false to keep it running"`
	IdleSeconds int    `json:"idle_seconds,omitempty" jsonschema:"how long without requests before it stops, 30 to 86400 (default 300)"`
}

type triggerInput struct {
	App      string `json:"app" jsonschema:"the function"`
	Name     string `json:"name" jsonschema:"the schedule's name, such as nightly. Adding a schedule with a name that exists replaces it"`
	Schedule string `json:"schedule,omitempty" jsonschema:"a cron expression in UTC with five fields, or @hourly, @daily, @weekly, @monthly, @yearly. Required to add"`
	Path     string `json:"path,omitempty" jsonschema:"the path to call (default /)"`
	Payload  string `json:"payload,omitempty" jsonschema:"the JSON body to send (default says which trigger ran)"`
}

type removeTriggerInput struct {
	App  string `json:"app" jsonschema:"the function"`
	Name string `json:"name" jsonschema:"the schedule to remove"`
}

type invokeInput struct {
	App    string `json:"app" jsonschema:"the function to call"`
	Path   string `json:"path,omitempty" jsonschema:"the path to call, with a query if needed (default /)"`
	Method string `json:"method,omitempty" jsonschema:"GET, or POST when there is a body (default)"`
	Body   string `json:"body,omitempty" jsonschema:"the JSON body to send"`
}

type rollbackInput struct {
	App        string `json:"app" jsonschema:"the service to roll back"`
	Deployment string `json:"deployment,omitempty" jsonschema:"the deployment to return to; the previous one by default"`
	Wait       bool   `json:"wait,omitempty" jsonschema:"wait until it is ready and return the outcome"`
}

type setVariableInput struct {
	App    string `json:"app" jsonschema:"the service"`
	Key    string `json:"key" jsonschema:"the variable's name, such as LOG_LEVEL"`
	Value  string `json:"value" jsonschema:"its value"`
	Secret bool   `json:"secret,omitempty" jsonschema:"store it as a secret"`
	Deploy bool   `json:"deploy,omitempty" jsonschema:"apply it now by deploying"`
}

type unsetVariableInput struct {
	App    string `json:"app" jsonschema:"the service"`
	Key    string `json:"key" jsonschema:"the variable to remove"`
	Secret bool   `json:"secret,omitempty" jsonschema:"it is a secret"`
	Deploy bool   `json:"deploy,omitempty" jsonschema:"apply it now by deploying"`
}

type createAppInput struct {
	Project     string `json:"project" jsonschema:"the project"`
	Environment string `json:"environment" jsonschema:"the environment, such as production"`
	Name        string `json:"name" jsonschema:"the service's name"`
	Image       string `json:"image,omitempty" jsonschema:"a container image to run (give this, or repository)"`
	Repository  string `json:"repository,omitempty" jsonschema:"a GitHub repository to build, owner/name"`
	Branch      string `json:"branch,omitempty" jsonschema:"the branch to build (default main)"`
	Port        int    `json:"port,omitempty" jsonschema:"the port it serves on"`
	Deploy      bool   `json:"deploy,omitempty" jsonschema:"deploy it now instead of saving a draft"`
}

type deleteInput struct {
	Kind    string `json:"kind" jsonschema:"apps, databases, object-stores or logical-databases"`
	Name    string `json:"name" jsonschema:"the resource's name"`
	Confirm string `json:"confirm" jsonschema:"the resource's name again, to confirm that it is to be deleted for good"`
}

// register offers each tool the token may use.
func (s *Server) register() {
	api := s.opts.Client
	s.registerActivity(api)

	add(s, toolSpec{name: "whoami", description: "Say who this agent acts as, and what it may do.", level: readAccess, readOnly: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ noInput) (any, error) { return s.me, nil })

	add(s, toolSpec{name: "list_projects", description: "List the projects.", level: readAccess, workspaceOnly: true, readOnly: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ noInput) (any, error) {
			return listKind(ctx, api, "projects", client.Filter{})
		})

	add(s, toolSpec{name: "list_apps", description: "List services with their state (ready, pending, failed, draft). Filter by project and environment.", level: readAccess, readOnly: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, in listInput) (any, error) {
			return listKind(ctx, api, "apps", client.Filter{Project: in.Project, Environment: in.Environment})
		})

	add(s, toolSpec{name: "get_app", description: "Show one service's settings and status. Secret values are never included. Plain configuration values are, for a token with full access.", level: readAccess, readOnly: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, in appInput) (any, error) {
			return api.Get(ctx, "apps", in.App)
		})

	add(s, toolSpec{name: "app_status", description: "Show whether a service is up and what its last deploy did: its state, replicas, the latest build and why it failed if it did. Call this to find out whether a deploy worked.", level: readAccess, readOnly: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, in appInput) (any, error) {
			return api.AppStatus(ctx, in.App)
		})

	add(s, toolSpec{name: "app_deployments", description: "List a service's deployment history, newest first. The ids are what rollback_app and deployment_logs take.", level: readAccess, readOnly: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, in appInput) (any, error) {
			items, err := api.Deployments(ctx, in.App)
			return map[string]any{"items": items}, err
		})

	add(s, toolSpec{name: "list_databases", description: "List databases with their state.", level: readAccess, workspaceOnly: true, readOnly: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, in listInput) (any, error) {
			return listKind(ctx, api, "databases", client.Filter{Project: in.Project, Environment: in.Environment})
		})

	add(s, toolSpec{name: "get_database", description: "Show one database's settings and status.", level: readAccess, workspaceOnly: true, readOnly: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, in nameInput) (any, error) {
			return api.Get(ctx, "databases", in.Name)
		})

	add(s, toolSpec{name: "database_connection", description: "Show how to reach a database: host, port, database and user. The password and connection string are never returned.", level: adminReadAccess, readOnly: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, in nameInput) (any, error) {
			out, err := api.Connection(ctx, "databases", in.Name, false)
			delete(out, "keys")
			return out, err
		})

	add(s, toolSpec{name: "list_buckets", description: "List object storage buckets.", level: readAccess, workspaceOnly: true, readOnly: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, in listInput) (any, error) {
			return listKind(ctx, api, "object-stores", client.Filter{Project: in.Project, Environment: in.Environment})
		})

	add(s, toolSpec{name: "list_nodes", description: "List the cluster's nodes with their region, zone and tags, including compliance tags.", level: readAccess, workspaceOnly: true, readOnly: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ noInput) (any, error) {
			nodes, err := api.Nodes(ctx)
			return map[string]any{"items": nodes}, err
		})

	add(s, toolSpec{name: "project_compliance", description: "Show the node tags a project requires (such as hipaa) and where it falls short of them.", level: readAccess, workspaceOnly: true, readOnly: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, in projectInput) (any, error) {
			return api.Compliance(ctx, in.Project)
		})

	add(s, toolSpec{name: "project_network", description: "Show who can reach a project's services (only the project itself, or the whole cluster, and any other projects let in) and whether they are kept away from the machines the cluster runs on. This tool reads it and cannot change it.", level: readAccess, workspaceOnly: true, readOnly: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, in projectInput) (any, error) {
			return api.ProjectNetwork(ctx, in.Project)
		})

	add(s, toolSpec{name: "project_quota", description: "Show what a project is capped at (per environment, and for the project as a whole) and what its environments ask for together. A project with no limits can ask for everything the cluster has.", level: readAccess, workspaceOnly: true, readOnly: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, in projectInput) (any, error) {
			return api.ProjectQuota(ctx, in.Project)
		})

	add(s, toolSpec{name: "set_project_quota", description: "Change a project's limits on what its pods may ask for. Name the limits to change: one you leave out keeps its value, and one given as an empty string is removed. A service that no longer fits stays unavailable until the limit is raised, so check project_quota first. Takes effect within a moment.", level: workspaceAdmin, idempotent: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, in setQuotaInput) (any, error) {
			fields := in.fields()
			if len(fields) == 0 {
				return nil, fmt.Errorf("name at least one limit to change, such as cpu or project_memory")
			}
			return api.SetProjectQuota(ctx, in.Project, fields)
		})

	add(s, toolSpec{name: "app_metrics", description: "CPU, memory, network and request use over time, for a service, database or project.", level: readAccess, readOnly: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, in metricsInput) (any, error) {
			kind := in.Kind
			if kind == "" {
				kind = "apps"
			}
			window := in.Window
			if window == "" {
				window = defaultMetricsWindow
			}
			return api.Metrics(ctx, kind, in.Name, window)
		})

	add(s, toolSpec{name: "get_logs", description: "Read a service's recent log lines. Use level=error or search to narrow them.", level: sensitiveAccess, readOnly: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, in logsInput) (any, error) {
			tail := in.Tail
			if tail <= 0 {
				tail = 100
			}
			lines, err := api.Logs(ctx, in.App, client.LogOptions{Tail: min(tail, maxLogLines), Since: in.Since, Level: in.Level, Search: in.Search})
			if err != nil {
				return nil, err
			}
			var b strings.Builder
			for _, line := range lines {
				fmt.Fprintf(&b, "%s %s %s\n", line.Time.Format(time.RFC3339), line.Pod, line.Text)
			}
			if b.Len() == 0 {
				return "No log lines matched.", nil
			}
			return b.String(), nil
		})

	add(s, toolSpec{name: "list_variables", description: "List a service's variables: the names of its secrets, and its plain configuration with values. Secret values are never returned. Plain configuration is not secret, so keep anything sensitive in a secret.", level: sensitiveAccess, readOnly: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, in appInput) (any, error) {
			return api.Variables(ctx, in.App)
		})

	add(s, toolSpec{name: "deployment_logs", description: "The build and deploy logs of one deployment. Read these when a deploy failed. Each stage is cut to its last 200 lines.", level: sensitiveAccess, readOnly: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, in deploymentLogsInput) (any, error) {
			logs, err := api.DeploymentLogs(ctx, in.App, in.Deployment)
			if err != nil {
				return nil, err
			}
			for i := range logs.Sections {
				logs.Sections[i].Lines = lastLines(logs.Sections[i].Lines, maxDeploymentLogLines)
			}
			return logs, nil
		})

	add(s, toolSpec{name: "deploy_app", description: "Deploy a service's pending changes. With wait=true, wait until it is ready or has failed and return the outcome, including why a build failed.", level: writeAccess},
		func(ctx context.Context, req *mcp.CallToolRequest, in deployInput) (any, error) {
			if _, err := api.Deploy(ctx, in.App); err != nil {
				return nil, err
			}
			if !in.Wait {
				return map[string]any{keyApp: in.App, "deploying": true, "next": "call app_status to see how it is going"}, nil
			}
			return s.wait(ctx, req, in.App, waitTimeout(in.TimeoutSeconds), nil)
		})

	add(s, toolSpec{name: "rebuild_app", description: "Build a service from its repository again, as a push does, and roll it out. With wait=true, return the outcome, including why the build failed. Pending changes still need deploy_app.", level: writeAccess},
		func(ctx context.Context, req *mcp.CallToolRequest, in rebuildInput) (any, error) {
			// The build as it is now, so that waiting is for the build about to start and not for the one before it.
			var before *client.BuildStatus
			if in.Wait {
				status, err := api.AppStatus(ctx, in.App)
				if err != nil {
					return nil, err
				}
				before = status.Build
			}
			if err := api.RestartBuild(ctx, in.App); err != nil {
				return nil, err
			}
			if !in.Wait {
				return map[string]any{keyApp: in.App, "building": true, "next": "call app_status to see how it is going"}, nil
			}
			return s.wait(ctx, req, in.App, waitTimeout(in.TimeoutSeconds), before)
		})

	add(s, toolSpec{name: "scale_app", description: "Set how many copies of a service run. Takes effect at once.", level: writeAccess, idempotent: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, in scaleInput) (any, error) {
			if in.Replicas < 0 {
				return nil, fmt.Errorf("replicas cannot be negative")
			}
			return map[string]any{keyApp: in.App, "replicas": in.Replicas}, api.Scale(ctx, in.App, in.Replicas)
		})

	add(s, toolSpec{name: "set_sleep_when_idle", description: "Make a service stop when it has had no requests for a while and start again on the next request, or keep it running. Needs the serverless add-on and a public host. Takes effect at once.", level: writeAccess, idempotent: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, in sleepInput) (any, error) {
			if in.IdleSeconds != 0 && (in.IdleSeconds < 30 || in.IdleSeconds > 86400) {
				return nil, fmt.Errorf("idle_seconds must be between 30 and 86400")
			}
			if err := api.SetSleepWhenIdle(ctx, in.App, in.Enabled, in.IdleSeconds); err != nil {
				return nil, err
			}
			out := map[string]any{keyApp: in.App, "sleepWhenIdle": in.Enabled}
			if !in.Enabled {
				return out, nil
			}
			// The setting is saved at once, but the operator decides whether it takes effect: a service that cannot
			// sleep keeps running, and the agent is told so instead of being told it sleeps.
			state, err := api.WaitForSleep(ctx, in.App, client.WaitOptions{Timeout: s.opts.SleepCheckTimeout, Interval: s.opts.PollInterval})
			if err != nil {
				// The setting is saved, which the agent must not lose sight of: an error here would read as if it were not.
				out["note"] = "saved, but whether the service can sleep when idle could not be checked (" + err.Error() + "): call get_app and read resource.details.scaleToZero"
				return out, nil
			}
			out["active"] = state.Active
			if !state.Active {
				out["reason"] = state.Why()
				out["note"] = "saved, but the service cannot sleep when idle yet and stays running"
			}
			return out, nil
		})

	add(s, toolSpec{name: "set_function_trigger", description: "Call a function on a schedule, adding the schedule or replacing the one with the same name. The schedule starts once the function is next deployed (call deploy_app).", level: writeAccess, idempotent: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, in triggerInput) (any, error) {
			if in.Name == "" || in.Schedule == "" {
				return nil, fmt.Errorf("name and schedule are required")
			}
			trigger := client.FunctionTrigger{Name: in.Name, Schedule: in.Schedule, Path: in.Path, Payload: in.Payload}
			return map[string]any{keyApp: in.App, "trigger": in.Name, "pending": true, "next": "call deploy_app to start the schedule"}, api.AddFunctionTrigger(ctx, in.App, trigger)
		})

	add(s, toolSpec{name: "remove_function_trigger", description: "Stop calling a function on a schedule. It stops once the function is next deployed.", level: writeAccess, idempotent: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, in removeTriggerInput) (any, error) {
			removed, err := api.RemoveFunctionTrigger(ctx, in.App, in.Name)
			if err == nil && !removed {
				return nil, fmt.Errorf("%s has no schedule named %q", in.App, in.Name)
			}
			return map[string]any{keyApp: in.App, "removed": in.Name, "pending": true}, err
		})

	add(s, toolSpec{name: "invoke_function", description: "Call a function at its public address and return its answer. This runs the function, which may change things, and wakes it if it is asleep.", level: writeAccess},
		func(ctx context.Context, _ *mcp.CallToolRequest, in invokeInput) (any, error) {
			fn, err := api.Function(ctx, in.App)
			if err != nil {
				return nil, err
			}
			method := strings.ToUpper(in.Method)
			if method == "" {
				method = http.MethodGet
				if in.Body != "" {
					method = http.MethodPost
				}
			}
			path := in.Path
			if path == "" {
				path = "/"
			}
			return api.Invoke(ctx, fn, method, path, in.Body)
		})

	add(s, toolSpec{name: "rollback_app", description: "Return a service to an earlier deployment (the previous one by default).", level: writeAccess},
		func(ctx context.Context, req *mcp.CallToolRequest, in rollbackInput) (any, error) {
			revision := in.Deployment
			if revision == "" {
				history, err := api.Deployments(ctx, in.App)
				if err != nil {
					return nil, err
				}
				if len(history) < 2 {
					return nil, fmt.Errorf("%s has no earlier deployment to go back to", in.App)
				}
				revision = history[1].ID
			}
			if err := api.Rollback(ctx, in.App, revision); err != nil {
				return nil, err
			}
			if !in.Wait {
				return map[string]any{keyApp: in.App, "rollingBackTo": revision}, nil
			}
			return s.wait(ctx, req, in.App, waitTimeout(0), nil)
		})

	add(s, toolSpec{name: "set_variable", description: "Set a variable or a secret on a service. It applies when the service is deployed; pass deploy=true to deploy now.", level: writeAccess, idempotent: true},
		func(ctx context.Context, req *mcp.CallToolRequest, in setVariableInput) (any, error) {
			if err := api.SetVariable(ctx, in.App, in.Key, in.Value, in.Secret); err != nil {
				return nil, err
			}
			return s.afterVariableChange(ctx, req, in.App, in.Key, "set", in.Deploy)
		})

	add(s, toolSpec{name: "unset_variable", description: "Remove a variable or secret from a service. It applies when the service is deployed.", level: writeAccess, idempotent: true},
		func(ctx context.Context, req *mcp.CallToolRequest, in unsetVariableInput) (any, error) {
			if err := api.UnsetVariable(ctx, in.App, in.Key, in.Secret); err != nil {
				return nil, err
			}
			return s.afterVariableChange(ctx, req, in.App, in.Key, "removed", in.Deploy)
		})

	add(s, toolSpec{name: "create_app", description: "Create a service from an image or a GitHub repository. It is saved as a draft unless deploy=true.", level: workspaceAdmin, workspaceOnly: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, in createAppInput) (any, error) {
			fields := map[string]any{"project": in.Project, "environment": in.Environment, "name": in.Name}
			// A service is a draft or it is deployed as it is saved, and the API takes the two to be different asks.
			if in.Deploy {
				fields["deploy"] = true
			} else {
				fields["draft"] = true
			}
			switch {
			case in.Image != "":
				fields["source"], fields["image"] = "image", in.Image
			case in.Repository != "":
				branch := in.Branch
				if branch == "" {
					branch = "main"
				}
				fields["source"], fields["repository"], fields["branch"] = "git", in.Repository, branch
			default:
				return nil, fmt.Errorf("give an image or a repository to run")
			}
			if in.Port > 0 {
				fields["port"] = in.Port
			}
			answer, err := api.CreateApp(ctx, fields)
			if err != nil {
				return nil, err
			}
			// Only what the API says it did is reported: a Geass older than this server ignores deploy and saves a draft.
			deployed := in.Deploy && answer["deployed"] == true
			out := map[string]any{"created": in.Name, "draft": !deployed}
			switch {
			case deployed:
				out["deploying"] = true
				out["next"] = "call app_status to see how it is going"
			case in.Deploy:
				out["note"] = "saved as a draft: this Geass did not deploy it (it may be older than this server). Call deploy_app"
			}
			return out, nil
		})

	s.registerCompute()
	s.registerRunners()

	if s.opts.AllowDelete {
		add(s, toolSpec{name: "delete_resource", description: "Permanently delete a service, database, bucket or logical database. This cannot be undone and deletes data: confirm must repeat the name.", level: workspaceAdmin, workspaceOnly: true, destructive: true},
			func(ctx context.Context, _ *mcp.CallToolRequest, in deleteInput) (any, error) {
				if in.Confirm != in.Name {
					return nil, fmt.Errorf("not deleted: confirm must be exactly %q", in.Name)
				}
				switch in.Kind {
				case "apps", "databases", "object-stores", "logical-databases":
				default:
					return nil, fmt.Errorf("kind must be apps, databases, object-stores or logical-databases")
				}
				return map[string]any{"deleted": in.Name}, api.Delete(ctx, in.Kind, in.Name)
			})
	}
}

// lastLines keeps the last n lines of text, and says how many it left out.
func lastLines(text string, n int) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) <= n {
		return text
	}
	return fmt.Sprintf("... (%d earlier lines left out)\n%s", len(lines)-n, strings.Join(lines[len(lines)-n:], "\n"))
}

// listKind lists resources as {"items": [...]}.
func listKind(ctx context.Context, api *client.Client, kind string, filter client.Filter) (any, error) {
	items, err := api.List(ctx, kind, filter)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []client.Resource{}
	}
	return map[string]any{"items": items}, nil
}

// afterVariableChange deploys a change when asked, and says it is pending when not.
func (s *Server) afterVariableChange(ctx context.Context, req *mcp.CallToolRequest, app, key, verb string, deploy bool) (any, error) {
	out := map[string]any{keyApp: app, "key": key, "change": verb}
	if !deploy {
		out["pending"] = true
		out["next"] = "call deploy_app to apply it"
		return out, nil
	}
	if _, err := s.opts.Client.Deploy(ctx, app); err != nil {
		return nil, err
	}
	status, err := s.wait(ctx, req, app, waitTimeout(0), nil)
	out["deploy"] = status
	return out, err
}

// wait follows a deploy to its end, telling the agent how it is going, and returns the outcome. A failed
// deploy comes back as a result that says why, not as a protocol error: the agent has to read the reason.
func (s *Server) wait(ctx context.Context, req *mcp.CallToolRequest, app string, timeout time.Duration, buildBefore *client.BuildStatus) (any, error) {
	var token any
	if req != nil && req.Params != nil {
		token = req.Params.GetProgressToken()
	}
	steps := 0.0
	last := ""
	status, err := s.opts.Client.WaitForApp(ctx, app, client.WaitOptions{
		Timeout:    timeout,
		Interval:   s.opts.PollInterval,
		AfterBuild: buildBefore,
		OnStatus: func(status client.AppStatus) {
			line := status.State
			if status.Build != nil && status.Build.Phase != "" {
				line += ", build " + status.Build.Phase
			}
			if line == last || token == nil || req.Session == nil {
				return
			}
			last = line
			steps++
			_ = req.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{ProgressToken: token, Message: app + ": " + line, Progress: steps})
		},
	})
	outcome := map[string]any{keyApp: app, "status": status, "ready": status.Ready && err == nil}
	if err != nil {
		outcome["error"] = err.Error()
		if errorsIsDeployFailed(err) {
			outcome["failed"] = true
			return outcome, nil
		}
		return outcome, nil
	}
	return outcome, nil
}

func errorsIsDeployFailed(err error) bool {
	return strings.Contains(err.Error(), client.ErrDeployFailed.Error())
}

// registerActivity offers the tools that read what a resource ran and what the cluster said about it, and the one that
// changes a service's routes, start command and commit.
func (s *Server) registerActivity(api *client.Client) {
	add(s, toolSpec{name: "resource_events", description: "What the cluster reported about a service, database, bucket or logical database, newest first: why a copy waits for a server, cannot pull its image, is over a limit, or crashed. Read these when something does not start.", level: sensitiveAccess, readOnly: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, in activityInput) (any, error) {
			return api.Events(ctx, activityKind(in.Kind), in.Name)
		})

	add(s, toolSpec{name: "list_runs", description: "List the runs of a function's schedules, of a database's backups and restores, or of a logical database's creation, newest first, with why one failed.", level: sensitiveAccess, readOnly: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, in activityInput) (any, error) {
			return api.Runs(ctx, activityKind(in.Kind), in.Name)
		})

	add(s, toolSpec{name: "run_logs", description: "The output of one run that list_runs names, cut to its last lines.", level: sensitiveAccess, readOnly: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, in runLogsInput) (any, error) {
			lines, err := api.RunLogs(ctx, activityKind(in.Kind), in.Name, in.Run)
			if err != nil {
				return nil, err
			}
			if len(lines) > maxLogLines {
				lines = lines[len(lines)-maxLogLines:]
			}
			var b strings.Builder
			for _, line := range lines {
				fmt.Fprintf(&b, "%s %s\n", line.Time.Format(time.RFC3339), line.Text)
			}
			if b.Len() == 0 {
				return "The run has no output left on the server.", nil
			}
			return b.String(), nil
		})

	add(s, toolSpec{name: "update_app", description: "Change a service's main host, its routes beside it, its start command and arguments, or the commit it builds. Name only what changes. The host and routes take effect at once. The rest applies at the next deploy, or now with deploy=true.", level: writeAccess, idempotent: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, in updateAppInput) (any, error) {
			fields := map[string]any{}
			if in.Host != nil {
				fields["host"] = *in.Host
			}
			if in.Routes != nil {
				fields["routes"] = strings.Join(*in.Routes, "\n")
			}
			if in.Command != nil {
				fields["command"] = *in.Command
			}
			if in.Args != nil {
				fields["args"] = *in.Args
			}
			if in.Commit != nil {
				fields["commit"] = *in.Commit
			}
			if len(fields) == 0 {
				return nil, fmt.Errorf("name something to change: host, routes, command, args or commit")
			}
			if in.Deploy {
				fields["deploy"] = true
			}
			return api.UpdateApp(ctx, in.App, fields)
		})

}
