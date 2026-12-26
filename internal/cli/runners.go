package cli

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/degoke/geass/pkg/client"
)

// runnerTypes are the types of build runner by what a person types, with the credentials that each takes.
var runnerTypes = []client.ComputeProvider{
	{ID: client.RunnerServers, Label: "servers"},
	{ID: client.RunnerBuildKit, Label: "buildkit", Fields: []client.ProviderField{
		{Key: "ca", Label: "CA certificate", Multiline: true},
		{Key: "cert", Label: "Client certificate", Multiline: true},
		{Key: "key", Label: "Client key", Secret: true, Multiline: true},
	}},
	{ID: client.RunnerDepot, Label: "depot", Fields: []client.ProviderField{{Key: "token", Label: "Project token", Secret: true}}},
	{ID: client.RunnerGitHubActions, Label: "github-actions"},
}

func (a *App) runnersCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "runners",
		Aliases: []string{"runner"},
		Short:   "Choose where images are built: servers of yours, BuildKit, Depot or GitHub Actions",
		Long: "A build runner is a place where Geass builds the images of services from a repository. The built-in runner, geass, " +
			"builds on the servers that the services run on. Add others, and select one for the platform, a project or a service.\n\n" +
			"Changing build runners needs an admin's token.",
	}
	cmd.AddCommand(a.runnersListCmd(), a.runnersShowCmd(), a.runnersAddCmd(), a.runnersUpdateCmd(), a.runnersUseCmd(), a.runnersTestCmd(), a.runnersRemoveCmd())
	return cmd
}

func runnerOwner(r client.BuildRunner) string {
	switch {
	case r.Project != "":
		return "project " + r.Project
	case r.Org != "":
		return "organization"
	}
	return "platform"
}

func (a *App) runnersListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List the build runners, and which one is used",
		Long:    "List the build runners, and which one is used. With --project, list the ones that the project can use.",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			api, _, err := a.api()
			if err != nil {
				return err
			}
			runners, err := api.BuildRunners(cmd.Context(), a.flags.project)
			if err != nil {
				return err
			}
			if a.flags.json {
				if runners.Items == nil {
					runners.Items = []client.BuildRunner{}
				}
				return a.printJSON(runners)
			}
			used := runners.Selected
			if used == "" {
				used = runners.Inherited
			}
			mark := func(name string) string {
				if name == used {
					return "yes"
				}
				return "-"
			}
			rows := [][]string{{client.BuiltInRunner, "built-in", "platform", "Ready", mark(client.BuiltInRunner)}}
			for _, r := range runners.Items {
				state := r.State
				if r.Problem != "" {
					state = "Not allowed: " + r.Problem
				}
				rows = append(rows, []string{r.Name, r.Type, runnerOwner(r), state, mark(r.Name)})
			}
			a.printTable([]string{columnName, "TYPE", "FOR", "STATUS", "USED"}, rows)
			return nil
		},
	}
}

func (a *App) runnersShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show NAME",
		Short: "Show a build runner: its settings, its last test, and what uses it",
		Args:  usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, _, err := a.api()
			if err != nil {
				return err
			}
			r, err := api.GetBuildRunner(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(r)
			}
			a.kv("Name", r.Name)
			a.kv("Type", r.Type)
			a.kv("For", runnerOwner(r))
			a.kv("Status", r.State)
			for _, pair := range [][2]string{
				{"Message", r.Message}, {"Server tags", strings.Join(r.Tags, ", ")}, {"Most memory", r.MaxMemory}, {"Most CPU", r.MaxCPU},
				{"Address", r.Address}, {"Server name", r.ServerName}, {"Depot project", r.DepotProject},
				{"Runs on", strings.Join(r.RunsOn, ", ")}, {"Workflow", r.Workflow},
			} {
				if pair[1] != "" {
					a.kv(pair[0], pair[1])
				}
			}
			if r.MaxConcurrent > 0 {
				a.kv("Most builds at once", strconv.Itoa(r.MaxConcurrent))
			}
			a.kv("Time limit", strconv.Itoa(r.TimeoutMinutes)+" minutes")
			a.kv("Used by", dash(strings.Join(r.UsedBy, ", ")))
			a.printRunnerRepositories(r)
			return nil
		},
	}
}

func (a *App) printRunnerRepositories(r client.BuildRunner) {
	for _, repository := range r.Repositories {
		switch {
		case repository.Ready:
			a.kv(repository.Repository, "Ready")
		case repository.WorkflowURL != "":
			a.kv(repository.Repository, "The workflow file is missing. Add it at "+repository.WorkflowURL)
		default:
			a.kv(repository.Repository, repository.Message)
		}
	}
}

// runnerFlags are the settings of a runner. Only the ones that are given are sent.
type runnerFlags struct {
	address, serverName, depotProject, workflow, maxMemory, maxCPU string
	tags, servers, runsOn                                          []string
	maxBuilds, timeout                                             int
	allowRequiredTags                                              bool
	credentials                                                    credentialFlags
}

func (f *runnerFlags) add(cmd *cobra.Command) {
	fl := cmd.Flags()
	fl.StringVar(&f.address, "address", "", "for buildkit: the address of the server, such as tcp://build.example.com:1234")
	fl.StringVar(&f.serverName, "server-name", "", "for buildkit: the name in the server's certificate, when it is not the host of the address")
	fl.StringVar(&f.depotProject, "depot-project", "", "for depot: the ID of the Depot project")
	fl.StringSliceVar(&f.runsOn, "runs-on", nil, "for github-actions: the labels of the GitHub runner (default ubuntu-latest); repeatable")
	fl.StringVar(&f.workflow, "workflow", "", "for github-actions: the name of the workflow file (default geass-build.yml)")
	fl.StringSliceVar(&f.servers, "server", nil, "for servers: a server to keep for builds; repeatable")
	fl.StringSliceVar(&f.tags, "tag", nil, "for servers: the server tag that a build needs (default builds); repeatable")
	fl.StringVar(&f.maxMemory, "max-memory", "", "for servers: the most memory a build may use, such as 8Gi")
	fl.StringVar(&f.maxCPU, "max-cpu", "", "for servers: the most CPU a build may use, such as 4")
	fl.IntVar(&f.maxBuilds, "max-builds", 0, "the most builds at the same time, 1 to 50 (default 5; not for servers)")
	fl.IntVar(&f.timeout, "timeout-minutes", 0, "the minutes a build may take, 1 to 360 (default 60)")
	fl.BoolVar(&f.allowRequiredTags, "allow-required-tags", false, "let projects with required server tags build here too (platform admins only)")
	f.credentials.add(cmd)
}

// fields are the flags that were given, under the names of the API.
func (f *runnerFlags) fields(cmd *cobra.Command) map[string]any {
	out := map[string]any{}
	for flag, field := range map[string]struct {
		name  string
		value any
	}{
		"address": {"address", f.address}, "server-name": {"serverName", f.serverName}, "depot-project": {"depotProject", f.depotProject},
		"runs-on": {"runsOn", f.runsOn}, "workflow": {"workflow", f.workflow}, "server": {"nodes", f.servers}, "tag": {"tags", f.tags},
		"max-memory": {"maxMemory", f.maxMemory}, "max-cpu": {"maxCPU", f.maxCPU}, "max-builds": {"maxConcurrent", f.maxBuilds},
		"timeout-minutes": {"timeoutMinutes", f.timeout}, "allow-required-tags": {"allowRequiredTags", f.allowRequiredTags},
	} {
		if cmd.Flags().Changed(flag) {
			out[field.name] = field.value
		}
	}
	return out
}

func (a *App) runnersAddCmd() *cobra.Command {
	var kind string
	var settings runnerFlags
	cmd := &cobra.Command{
		Use:   "add NAME --type TYPE",
		Short: "Add a build runner",
		Long: "Add a build runner, and test it. With --project, it is for that project only.\n\n" +
			"The types are servers (servers of yours that are kept for builds), buildkit (a BuildKit server with TLS), depot (depot.dev) " +
			"and github-actions (a workflow in the repository of the service).\n\n" +
			"buildkit takes the credentials ca, cert and key, and depot takes token. Give each with --credential-file KEY=PATH, or in " +
			"$GEASS_CREDENTIAL_KEY (GEASS_CREDENTIAL_TOKEN).",
		Example: "  geass runners add fast --type servers --server big-1 --max-memory 8Gi\n" +
			"  geass runners add buildkit --type buildkit --address tcp://build.example.com:1234 --credential-file ca=ca.pem --credential-file cert=cert.pem --credential-file key=key.pem\n" +
			"  geass runners add depot --type depot --depot-project abc123 --credential-file token=./token.txt\n" +
			"  geass runners add actions --type github-actions --project shop",
		Args: usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			var chosen *client.ComputeProvider
			wanted := strings.ReplaceAll(strings.ToLower(kind), "-", "")
			for i := range runnerTypes {
				if strings.ToLower(runnerTypes[i].ID) == wanted {
					chosen = &runnerTypes[i]
				}
			}
			if chosen == nil {
				return usageError("say which type with --type: servers, buildkit, depot or github-actions")
			}
			api, _, err := a.api()
			if err != nil {
				return err
			}
			credentials, err := a.givenCredentials(*chosen, settings.credentials)
			if err != nil {
				return err
			}
			if err := a.completeCredentials(*chosen, credentials); err != nil {
				return err
			}
			// The API names a runner in lowercase, so it is read back by the name it was given.
			name := strings.ToLower(strings.TrimSpace(args[0]))
			body := settings.fields(cmd)
			body["name"], body["type"] = name, chosen.ID
			if a.flags.project != "" {
				body["project"] = a.flags.project
			}
			for key, value := range credentials {
				body[key] = value
			}
			if err := api.CreateBuildRunner(cmd.Context(), body); err != nil {
				return err
			}
			a.printf("Added the build runner %s.\n", name)
			return a.checkRunner(cmd.Context(), api, name)
		},
	}
	cmd.Flags().StringVar(&kind, "type", "", "servers, buildkit, depot or github-actions")
	settings.add(cmd)
	return cmd
}

func (a *App) runnersUpdateCmd() *cobra.Command {
	var settings runnerFlags
	cmd := &cobra.Command{
		Use:     "update NAME",
		Short:   "Change a build runner, or replace its credentials",
		Long:    "Change a build runner. What you do not name keeps its value. The type cannot change.",
		Example: "  geass runners update depot --credential-file token=./new-token.txt\n  geass runners update actions --runs-on self-hosted --runs-on linux",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, _, err := a.api()
			if err != nil {
				return err
			}
			current, err := api.GetBuildRunner(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			body := settings.fields(cmd)
			for _, kind := range runnerTypes {
				if kind.ID != current.Type {
					continue
				}
				credentials, err := a.givenCredentials(kind, settings.credentials)
				if err != nil {
					return err
				}
				for key, value := range credentials {
					body[key] = value
				}
			}
			if len(body) == 0 {
				return usageError("say what to change")
			}
			if err := api.UpdateBuildRunner(cmd.Context(), args[0], body); err != nil {
				return err
			}
			a.printf("Updated the build runner %s.\n", args[0])
			return a.checkRunner(cmd.Context(), api, args[0])
		},
	}
	settings.add(cmd)
	return cmd
}

// checkRunner waits a while for the test of a runner, and says what it found. A test of a remote runner starts a pod, so it
// can take longer than this waits.
func (a *App) checkRunner(ctx context.Context, api *client.Client, name string) error {
	for range 30 {
		runner, err := api.GetBuildRunner(ctx, name)
		if err != nil {
			return err
		}
		switch runner.State {
		case "Ready":
			a.printf("The runner is ready.\n")
			return nil
		case "NotUsed":
			a.note("No service that uses this runner is built from a repository yet. Select it with `geass runners use %s`.", name)
			return nil
		case "Failed":
			if runner.Message != "" {
				return fmt.Errorf("the test of the runner %s failed: %s", name, runner.Message)
			}
			a.printRunnerRepositories(runner)
			return fmt.Errorf("the runner %s cannot build some repositories", name)
		}
		a.Sleep(time.Second)
	}
	a.note("The test has not finished yet. See what it finds with `geass runners show %s`.", name)
	return nil
}

func (a *App) runnersUseCmd() *cobra.Command {
	var app string
	cmd := &cobra.Command{
		Use:   "use NAME",
		Short: "Select the runner that a service, a project or the platform builds on",
		Long: "Select a build runner. With --app, it is for that service. With --project, it is for the services of the project. " +
			"With neither, it is for every project of your organization, or of the platform.\n\n" +
			"geass is the built-in runner. inherit selects none, so that the next level decides. The next build uses the selection.",
		Example: "  geass runners use depot\n  geass runners use actions --project shop\n  geass runners use inherit --app web",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, _, err := a.api()
			if err != nil {
				return err
			}
			runner := args[0]
			if runner == "inherit" {
				runner = ""
			}
			if app != "" {
				_, err = api.UpdateApp(cmd.Context(), app, map[string]any{"buildRunner": runner})
			} else {
				err = api.SelectBuildRunner(cmd.Context(), runner, a.flags.project)
			}
			if err != nil {
				return err
			}
			a.printf("The next build uses the selection.\n")
			return nil
		},
	}
	cmd.Flags().StringVar(&app, "app", "", "the service to select the runner for")
	return cmd
}

func (a *App) runnersTestCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "test NAME",
		Short: "Test a build runner again",
		Args:  usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, _, err := a.api()
			if err != nil {
				return err
			}
			if err := api.TestBuildRunner(cmd.Context(), args[0]); err != nil {
				return err
			}
			return a.checkRunner(cmd.Context(), api, args[0])
		},
	}
}

func (a *App) runnersRemoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "remove NAME",
		Aliases: []string{"rm", "delete"},
		Short:   "Remove a build runner and its stored credentials",
		Long:    "Remove a build runner and its stored credentials. Geass refuses while the platform, a project or a service is set to build on it.",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.confirm(fmt.Sprintf("Remove the build runner %q and its stored credentials?", args[0])); err != nil {
				return err
			}
			api, _, err := a.api()
			if err != nil {
				return err
			}
			if err := api.DeleteBuildRunner(cmd.Context(), args[0]); err != nil {
				return err
			}
			a.printf("Removed the build runner %s.\n", args[0])
			return nil
		},
	}
}
