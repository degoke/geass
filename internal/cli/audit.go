package cli

import (
	"errors"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/degoke/geass/pkg/client"
)

// mcpUserAgent tells Geass that an AI agent's MCP server made a request, for the audit log.
func mcpUserAgent(version string) string { return "geass-mcp/" + version }

func (a *App) auditLogCmd() *cobra.Command {
	var filter client.AuditFilter
	var since time.Duration
	var export string
	cmd := &cobra.Command{
		Use:   "audit-log",
		Short: "Show who changed what in the organization",
		Long: "Show who changed what in the organization, newest first. A record has the time, the person or the API token, the action, " +
			"the target and the result. It never has a value that was sent.\n\nIt needs an admin.",
		Example: "  geass audit-log --since 24h\n" +
			"  geass audit-log --action apps.deploy --result failed\n" +
			"  geass audit-log --since 720h --export csv > audit.csv",
		Args: usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if filter.Result != "" {
				result, err := normalizeChoice("result", filter.Result, "succeeded", "failed", "refused")
				if err != nil {
					return err
				}
				filter.Result = result
			}
			if since < 0 {
				return &exitError{ExitUsage, errors.New("--since is a time back from now, such as 24h")}
			}
			if since > 0 {
				filter.From = time.Now().Add(-since)
			}
			api, _, err := a.api()
			if err != nil {
				return err
			}
			// Not the project of the saved context: that would leave the rest out without a word.
			filter.Project = a.flags.project
			if export != "" {
				format, err := normalizeChoice("export", export, "csv", "jsonl")
				if err != nil {
					return err
				}
				return api.ExportAuditRecords(cmd.Context(), filter, format, a.Out)
			}
			page, err := api.AuditRecords(cmd.Context(), filter)
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(page)
			}
			if len(page.Items) == 0 {
				a.note("No records match.")
				return nil
			}
			rows := make([][]string, 0, len(page.Items))
			for _, record := range page.Items {
				target := strings.TrimSpace(record.TargetKind + " " + record.Target)
				rows = append(rows, []string{record.Time.Local().Format(time.DateTime), record.Actor, record.Channel, record.Action, target, record.Result})
			}
			a.printTable([]string{"TIME", "WHO", "CHANNEL", "ACTION", "TARGET", "RESULT"}, rows)
			if page.Cursor != "" {
				a.note("There are older records. Use --limit, --since, or --export to see them.")
			}
			return nil
		},
	}
	flags := cmd.Flags()
	flags.DurationVar(&since, "since", 0, "only records from this long ago to now, such as 24h")
	flags.StringVar(&filter.Actor, "actor", "", "only this person or token: a part of the email or the token's name")
	flags.StringVar(&filter.Action, "action", "", "only this action, such as apps.deploy, or apps for every action on apps")
	flags.StringVar(&filter.Result, "result", "", "succeeded, failed or refused")
	flags.IntVar(&filter.Limit, "limit", 50, "how many records to show, 1 to 500")
	flags.StringVar(&export, "export", "", "print every record that matches, as csv or jsonl")
	return cmd
}
