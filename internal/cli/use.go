package cli

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/client"
)

const sandboxEnv = "ENT_SANDBOX"

var errNoSandboxSelected = errors.New("no sandbox selected: run ent use <sandbox> in this terminal or set $" + sandboxEnv)

func useCmd() *cobra.Command {
	var clearSelection bool
	cmd := &cobra.Command{
		Use:               "use [sandbox]",
		GroupID:           "sandbox",
		Short:             "Make a sandbox current in this terminal",
		Long:              "Every terminal has its own current sandbox. ent new makes the new sandbox current; ent use changes it.\nCommands accept current in place of a sandbox name and use it when you leave the name out (ent rm always needs one).\nWithout a current sandbox they use $ENT_SANDBOX, your only sandbox, or let you pick one in a terminal.",
		Example:           "  ent use mossy-oak\n  ent use\n  ent use --clear",
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: completeSandbox,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clearSelection {
				if err := clearCurrentSandbox(); err != nil {
					return err
				}
				success("no current sandbox in this terminal")
				return nil
			}
			c, err := mustClient()
			if err != nil {
				return err
			}
			var name string
			switch {
			case len(args) == 1:
				sb, err := c.GetSandbox(cmd.Context(), args[0])
				if err != nil {
					return err
				}
				name = sb.Name
			case isTTY(os.Stdin) && isTTY(os.Stdout):
				current, _ := currentSandbox()
				sb, err := chooseSandbox(cmd.Context(), c, current)
				if err != nil {
					return err
				}
				name = sb.Name
			default:
				current, err := currentSandbox()
				if err != nil {
					return err
				}
				fmt.Println(current)
				return nil
			}
			if err := setCurrentSandbox(name); err != nil {
				return err
			}
			return output(map[string]string{"current": name}, func() {
				success("%s is current in this terminal", bold(name))
				fmt.Printf("\n  %s       %s\n  %s    %s\n", cyan("ent ssh"), dim("open a shell in it"), cyan("ent claude"), dim("start a Claude Code session in it"))
			})
		},
	}
	cmd.Flags().BoolVar(&clearSelection, "clear", false, "forget this terminal's current sandbox")
	return cmd
}

func chooseSandbox(ctx context.Context, c *client.Client, current string) (api.Sandbox, error) {
	list, err := c.ListSandboxes(ctx)
	if err != nil {
		return api.Sandbox{}, err
	}
	if len(list) == 0 {
		return api.Sandbox{}, errors.New("you have no sandboxes yet: run ent new")
	}
	items := make([]string, len(list))
	selected := 0
	for i, sb := range list {
		mark := " "
		if sb.Name == current {
			mark = "*"
			selected = i
		}
		items[i] = fmt.Sprintf("%s %-24s %s", mark, sb.Name, sandboxStateText(sb))
	}
	i, err := pick("Sandbox", items, selected)
	if err != nil {
		return api.Sandbox{}, err
	}
	return list[i], nil
}

func selectedName(explicit string) (string, error) {
	if explicit != "" {
		return resolveCurrent(explicit)
	}
	if name := os.Getenv(sandboxEnv); name != "" {
		return resolveCurrent(name)
	}
	if name, err := currentSandbox(); err == nil {
		return name, nil
	}
	return "", nil
}

func resolveSandbox(ctx context.Context, c *client.Client, explicit string) (api.Sandbox, error) {
	name, err := selectedName(explicit)
	if err != nil {
		return api.Sandbox{}, err
	}
	if name != "" {
		return c.GetSandbox(ctx, name)
	}
	list, err := c.ListSandboxes(ctx)
	if err != nil {
		return api.Sandbox{}, err
	}
	switch {
	case len(list) == 1:
		return list[0], nil
	case len(list) == 0:
		return api.Sandbox{}, errors.New("you have no sandboxes yet: run ent new")
	case isTTY(os.Stdin) && isTTY(os.Stderr):
		sb, err := chooseSandbox(ctx, c, "")
		if err == nil {
			info("tip: run %s to make it current in this terminal", cyan("ent use "+sb.Name))
		}
		return sb, err
	}
	return api.Sandbox{}, errNoSandboxSelected
}

func withSandboxHint(err error, hint string) error {
	if errors.Is(err, errNoSandboxSelected) {
		return fmt.Errorf("%w, or %s", err, hint)
	}
	return err
}

func ensureRunning(ctx context.Context, c *client.Client, sb api.Sandbox) (api.Sandbox, error) {
	switch sb.State {
	case api.SandboxRunning:
		return sb, nil
	case api.SandboxStopped:
		info("starting %s…", bold(sb.Name))
		if _, err := c.SandboxAction(ctx, sb.ID, "start", false); err != nil {
			return sb, err
		}
	case api.SandboxPending, api.SandboxCreating, api.SandboxStarting:
		info("waiting for %s…", bold(sb.Name))
	default:
		return sb, fmt.Errorf("%s is %s", sb.Name, sb.State)
	}
	return c.WaitForState(ctx, sb.ID, api.SandboxRunning, nil)
}
