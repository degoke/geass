package mcpserver

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/degoke/geass/pkg/client"
)

type buildRunnersInput struct {
	Project string `json:"project,omitempty" jsonschema:"list what this project may use, and what is selected for it"`
}

type selectRunnerInput struct {
	Runner  string `json:"runner" jsonschema:"the runner's name, as listed by build_runners. geass is the built-in one, and an empty string selects none, so that the next level decides"`
	App     string `json:"app,omitempty" jsonschema:"the service to select it for. Name this or project"`
	Project string `json:"project,omitempty" jsonschema:"the project to select it for. Name this or app"`
}

type runnerNameInput struct {
	Name string `json:"name" jsonschema:"the runner's name, as listed by build_runners"`
}

// registerRunners offers the tools for build runners. An agent selects among the runners that a person added: a runner
// holds credentials, and gets the source of what it builds, so none of the tools adds or changes one.
func (s *Server) registerRunners() {
	api := s.opts.Client

	add(s, toolSpec{name: "build_runners", description: "List where images can be built besides the servers that run the services: servers kept for builds, BuildKit, Depot and GitHub Actions. For each, what its last test found, and for GitHub Actions which repositories lack the workflow file. " +
		"selected is what is set at the level asked about, and inherited what is used without it. Credentials are never returned. A person adds runners, in the dashboard or with `geass runners add`.", level: readAccess, workspaceOnly: true, readOnly: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, in buildRunnersInput) (any, error) {
			runners, err := api.BuildRunners(ctx, in.Project)
			if runners.Items == nil {
				runners.Items = []client.BuildRunner{}
			}
			return runners, err
		})

	add(s, toolSpec{name: "select_build_runner", description: "Select the build runner of a service or of a project. The next build uses it: call rebuild_app to build now.", level: workspaceAdmin, workspaceOnly: true, idempotent: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, in selectRunnerInput) (any, error) {
			if (in.App == "") == (in.Project == "") {
				return nil, errors.New("name a service (app) or a project, and not both")
			}
			if in.App != "" {
				if _, err := api.UpdateApp(ctx, in.App, map[string]any{"buildRunner": in.Runner}); err != nil {
					return nil, err
				}
			} else if err := api.SelectBuildRunner(ctx, in.Runner, in.Project); err != nil {
				return nil, err
			}
			return map[string]any{"selected": in.Runner}, nil
		})

	add(s, toolSpec{name: "test_build_runner", description: "Test a build runner again. The test takes up to a few minutes: read what it found with build_runners.", level: workspaceAdmin, workspaceOnly: true, idempotent: true},
		func(ctx context.Context, _ *mcp.CallToolRequest, in runnerNameInput) (any, error) {
			return map[string]any{"testing": in.Name}, api.TestBuildRunner(ctx, in.Name)
		})
}
