package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/anforsm/bat.dev/internal/version"
)

var jsonOutput bool

const interruptedExitCode = 130

func Execute() int {
	root := &cobra.Command{
		Use:           "bat",
		Short:         "båt: self-hosted cloud sandboxes for coding agents",
		Long:          "båt runs persistent Linux microVMs on your own servers, with GitHub and Claude Code ready inside.",
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       version.Version,
		PersistentPreRun: func(cmd *cobra.Command, args []string) {
			warnIfOutdated(cmd)
		},
	}
	root.PersistentFlags().BoolVar(&jsonOutput, "json", false, "print machine-readable JSON")
	root.AddGroup(
		&cobra.Group{ID: "sandbox", Title: "Sandboxes:"},
		&cobra.Group{ID: "access", Title: "Working inside a sandbox:"},
		&cobra.Group{ID: "admin", Title: "Setup and administration:"},
	)
	addCommands(root)
	acceptCurrent(root)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := root.ExecuteContext(ctx); err != nil {
		var ee exitError
		if errors.As(err, &ee) {
			return int(ee)
		}
		if ctx.Err() != nil {
			return interruptedExitCode
		}
		hint := errorHint(err)
		if jsonOutput {
			out := map[string]string{"error": err.Error()}
			if hint != "" {
				out["hint"] = hint
			}
			printJSON(out)
		} else {
			fmt.Fprintln(os.Stderr, red("error: ")+err.Error())
			if hint != "" {
				fmt.Fprintln(os.Stderr, dim("› "+hint))
			}
		}
		return 1
	}
	return 0
}

type exitError int

func (e exitError) Error() string {
	return fmt.Sprintf("exit status %d", int(e))
}
