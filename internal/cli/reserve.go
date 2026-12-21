package cli

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Askrike/ent/internal/api"
)

func parseHostMemory(value string) (int, error) {
	v := strings.ToUpper(strings.TrimSpace(value))
	if v == "AUTO" {
		return 0, nil
	}
	unit := 1
	for _, suffix := range []struct {
		text string
		mb   int
	}{{"GB", 1024}, {"G", 1024}, {"MB", 1}, {"M", 1}} {
		if number, ok := strings.CutSuffix(v, suffix.text); ok {
			v, unit = strings.TrimSpace(number), suffix.mb
			break
		}
	}
	amount, err := strconv.ParseFloat(v, 64)
	if err != nil || amount <= 0 {
		return 0, fmt.Errorf("%q is not an amount of memory: use megabytes like 4096, 4G, or auto", value)
	}
	return int(amount * float64(unit)), nil
}

func describeHostMemory(n api.Node) string {
	if n.ReservedMemOverrideMB > 0 {
		return fmt.Sprintf("%s keeps %s GB of memory for its host", bold(n.Name), gb(n.ReservedMemMB))
	}
	return fmt.Sprintf("%s keeps %s GB of memory for its host, its own setting", bold(n.Name), gb(n.ReservedMemMB))
}

func reserveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "reserve <worker> <memory|auto>",
		Short: "Keep memory on a worker for its host and other services",
		Long:  "Keep memory on a worker for its host and other services; auto uses the worker's own setting.",
		Args:  cobra.ExactArgs(2),
		ValidArgsFunction: func(cmd *cobra.Command, args []string, prefix string) ([]cobra.Completion, cobra.ShellCompDirective) {
			if len(args) == 1 {
				return []cobra.Completion{"auto"}, cobra.ShellCompDirectiveNoFileComp
			}
			return completeWorker(cmd, args, prefix)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			mb, err := parseHostMemory(args[1])
			if err != nil {
				return err
			}
			c, err := mustClient()
			if err != nil {
				return err
			}
			n, err := c.UpdateNode(cmd.Context(), args[0], api.UpdateNodeRequest{ReservedMemoryMB: &mb})
			if err != nil {
				return err
			}
			return output(n, func() { success("%s", describeHostMemory(n)) })
		},
	}
}
