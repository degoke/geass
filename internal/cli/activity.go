/*
Copyright 2026 Adegoke Adewoye. All rights reserved.
*/

package cli

import (
	"bufio"
	"strings"

	"github.com/spf13/cobra"
)

// eventsCmd lists what the cluster reported about one resource of a kind.
func (a *App) eventsCmd(kind, noun string) *cobra.Command {
	return &cobra.Command{
		Use:   "events NAME",
		Short: "Show what the cluster reported about a " + noun + ", newest first",
		Long: "Show what the cluster reported about a " + noun + ": why a copy waits for a server, cannot pull its image, " +
			"is over a limit, or was stopped. Reading events needs the same access as reading logs.",
		Args: usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, _, err := a.api()
			if err != nil {
				return err
			}
			events, err := api.Events(cmd.Context(), kind, args[0])
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(events)
			}
			if len(events) == 0 {
				a.note("No events. The cluster keeps events for about an hour.")
				return nil
			}
			rows := make([][]string, 0, len(events))
			for _, event := range events {
				rows = append(rows, []string{age(event.Time), event.Type, event.Reason, event.Object, event.Message})
			}
			a.printTable([]string{"AGE", "TYPE", "REASON", "OBJECT", "MESSAGE"}, rows)
			return nil
		},
	}
}

// runsCmd lists the runs of one resource, or prints the output of one run.
func (a *App) runsCmd(kind, noun, what string) *cobra.Command {
	return &cobra.Command{
		Use:   "runs NAME [RUN]",
		Short: "List a " + noun + "'s " + what + ", or show the output of one",
		Args:  usageArgs(cobra.RangeArgs(1, 2)),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, _, err := a.api()
			if err != nil {
				return err
			}
			if len(args) == 2 {
				lines, err := api.RunLogs(cmd.Context(), kind, args[0], args[1])
				if err != nil {
					return err
				}
				for _, line := range lines {
					if a.flags.json {
						if err := a.printJSON(line); err != nil {
							return err
						}
						continue
					}
					a.printf("%s %s\n", line.Time.Format("15:04:05"), line.Text)
				}
				if len(lines) == 0 && !a.flags.json {
					a.note("The run has no output left on the server.")
				}
				return nil
			}
			runs, err := api.Runs(cmd.Context(), kind, args[0])
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(runs)
			}
			if len(runs) == 0 {
				a.note("No runs.")
				return nil
			}
			rows := make([][]string, 0, len(runs))
			for _, run := range runs {
				started := "-"
				if run.StartedAt != nil {
					started = age(*run.StartedAt)
				}
				rows = append(rows, []string{run.Name, run.What, run.Status, started, run.Message})
			}
			a.printTable([]string{"RUN", "WHAT", "STATUS", "STARTED", "MESSAGE"}, rows)
			a.note("Show the output of a run with `geass %s runs %s RUN`.", kind, args[0])
			return nil
		},
	}
}

// updateAppCmd changes the settings of a service that have no command of their own.
func (a *App) updateAppCmd() *cobra.Command {
	var host, command, arguments, commit, username string
	var routes []string
	var passwordStdin, removeLogin, deploy bool
	cmd := &cobra.Command{
		Use:   "update NAME",
		Short: "Change a service's routes, start command, commit pin, or registry login",
		Long: "Change a service's settings. A setting you do not name keeps its value.\n\n" +
			"--command and --args are split as a shell splits words, so quote an argument that holds a space.\n" +
			"Routes and the host take effect at once. The other settings apply at the next deploy, or now with --deploy.",
		Example: "  geass apps update web --route www.example.com --route example.com/docs\n" +
			"  geass apps update web --args '--name \"hello world\"'\n" +
			"  geass apps update api --commit 3f9c2ab\n" +
			"  echo \"$TOKEN\" | geass apps update web --registry-username bot --registry-password-stdin",
		Args: usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			flags := cmd.Flags()
			fields := map[string]any{}
			if flags.Changed("host") {
				fields["host"] = host
			}
			if flags.Changed("route") {
				fields["routes"] = strings.Join(routes, "\n")
			}
			if flags.Changed("command") {
				fields["command"] = command
			}
			if flags.Changed("args") {
				fields["args"] = arguments
			}
			if flags.Changed("commit") {
				fields["commit"] = commit
			}
			if removeLogin {
				fields["removeRegistryLogin"] = true
			}
			if flags.Changed("registry-username") != passwordStdin {
				return usageError("give --registry-username and --registry-password-stdin together")
			}
			if passwordStdin {
				line, _ := bufio.NewReader(a.In).ReadString('\n')
				password := strings.TrimSpace(line)
				if password == "" {
					return usageError("--registry-password-stdin was given and nothing was on standard input")
				}
				fields["registryUsername"], fields["registryPassword"] = username, password
			}
			if len(fields) == 0 {
				return usageError("name something to change, such as --route, --args, --commit or --registry-username")
			}
			if deploy {
				fields["deploy"] = true
			}
			api, _, err := a.api()
			if err != nil {
				return err
			}
			if _, err := api.UpdateApp(cmd.Context(), args[0], fields); err != nil {
				return err
			}
			if deploy {
				a.printf("Updated %s and started deploying it. Follow it with `geass status %s`.\n", args[0], args[0])
			} else {
				a.printf("Updated %s.\n", args[0])
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&host, "host", "", "the main public hostname")
	cmd.Flags().StringArrayVar(&routes, "route", nil, "a route beside the main host, as host or host/path (repeat it; an empty value removes them all)")
	cmd.Flags().StringVar(&command, "command", "", "the start command")
	cmd.Flags().StringVar(&arguments, "args", "", "the arguments of the start command")
	cmd.Flags().StringVar(&commit, "commit", "", "build this commit only and ignore later pushes (empty follows the branch again)")
	cmd.Flags().StringVar(&username, "registry-username", "", "the username of a login to the image's registry")
	cmd.Flags().BoolVar(&passwordStdin, "registry-password-stdin", false, "read the registry password or token from standard input")
	cmd.Flags().BoolVar(&removeLogin, "remove-registry-login", false, "remove the registry login")
	cmd.Flags().BoolVar(&deploy, "deploy", false, "deploy straight away")
	return cmd
}
