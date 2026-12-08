package cli

import (
	"fmt"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/spf13/cobra"
)

func schedulesCmd() *cobra.Command {
	var all bool
	var sandboxFlag string
	cmd := &cobra.Command{
		Use:     "schedules",
		Aliases: []string{"crons"},
		GroupID: "access",
		Short:   "List scheduled work: Claude cron jobs, crontab entries and systemd timers",
		Long: "Lists everything set to run on a schedule in your selected sandbox: jobs Claude made with CronCreate, crontab entries and systemd timers that are not part of the base system.\n" +
			"A Claude job lives only as long as the session that made it, so one whose session has stopped shows as orphaned and will not run.",
		Example: "  bat schedules\n  bat schedules --all\n  bat schedules --json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := mustClient()
			if err != nil {
				return err
			}
			var schedules []api.Schedule
			if all {
				schedules, err = c.ListAllSchedules(ctx)
			} else {
				sb, resolveErr := resolveSandbox(ctx, c, sandboxFlag)
				if resolveErr != nil {
					return withSandboxHint(resolveErr, "pass --sandbox")
				}
				schedules, err = c.ListSchedules(ctx, sb.Name)
			}
			if err != nil {
				return err
			}
			return output(schedules, func() {
				if len(schedules) == 0 {
					info("nothing is scheduled")
					return
				}
				header := []string{"kind", "state", "when", "next", "last", "what"}
				if all {
					header = append(header, "sandbox")
				}
				rows := make([][]string, len(schedules))
				for i, s := range schedules {
					rows[i] = []string{string(s.Kind), scheduleStateColor(s.State), clip(firstNonEmpty(s.Summary, s.Expression), 32), until(s.NextRunAt), agoPtr(s.LastRunAt), clip(firstNonEmpty(s.Command, s.SessionTitle), 50)}
					if all {
						rows[i] = append(rows[i], s.SandboxName)
					}
				}
				table(header, rows)
			})
		},
	}
	f := cmd.Flags()
	f.BoolVarP(&all, "all", "a", false, "schedules from every running sandbox")
	f.StringVarP(&sandboxFlag, "sandbox", "s", "", "sandbox to use instead of the selected one")
	cmd.RegisterFlagCompletionFunc("sandbox", completeSandboxFlag)
	return cmd
}

func scheduleStateColor(state api.ScheduleState) string {
	switch state {
	case api.ScheduleActive:
		return green(string(state))
	case api.ScheduleOrphaned:
		return red(string(state))
	default:
		return dim(string(state))
	}
}

func agoPtr(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return ago(*t)
}

func until(t *time.Time) string {
	if t == nil {
		return "-"
	}
	d := time.Until(*t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("in %dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("in %dh %dm", int(d.Hours()), int(d.Minutes())%60)
	default:
		return fmt.Sprintf("in %dd", int(d.Hours()/24))
	}
}
