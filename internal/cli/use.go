package cli

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/client"
)

const sandboxEnv = "BAT_SANDBOX"

func useCmd() *cobra.Command {
	var clearSelection bool
	cmd := &cobra.Command{
		Use:               "use [sandbox]",
		GroupID:           "sandbox",
		Short:             "Select the sandbox that bat claude and bat sessions use by default",
		Example:           "  bat use salty-sloop\n  bat use\n  bat use --clear",
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: completeSandboxes,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			cfg, err := client.LoadConfig()
			if err != nil {
				return err
			}
			if clearSelection {
				cfg.Sandbox = ""
				if err := client.SaveConfig(cfg); err != nil {
					return err
				}
				success("no sandbox selected")
				return nil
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
				sb, err := chooseSandbox(cmd.Context(), c, cfg.Sandbox)
				if err != nil {
					return err
				}
				name = sb.Name
			default:
				if cfg.Sandbox == "" {
					return errors.New("no sandbox selected: run bat use <sandbox>")
				}
				fmt.Println(cfg.Sandbox)
				return nil
			}
			cfg.Sandbox = name
			if err := client.SaveConfig(cfg); err != nil {
				return err
			}
			success("using %s", bold(name))
			fmt.Printf("\n  %s    %s\n  %s  %s\n", cyan("bat claude"), dim("start a Claude Code session in it"), cyan("bat sessions"), dim("get back to a session"))
			return nil
		},
	}
	cmd.Flags().BoolVar(&clearSelection, "clear", false, "forget the selected sandbox")
	return cmd
}

func chooseSandbox(ctx context.Context, c *client.Client, current string) (api.Sandbox, error) {
	list, err := c.ListSandboxes(ctx)
	if err != nil {
		return api.Sandbox{}, err
	}
	if len(list) == 0 {
		return api.Sandbox{}, errors.New("you have no sandboxes yet: run bat new")
	}
	items := make([]string, len(list))
	selected := 0
	for i, sb := range list {
		mark := " "
		if sb.Name == current {
			mark = "*"
			selected = i
		}
		items[i] = fmt.Sprintf("%s %-24s %s", mark, sb.Name, sb.State)
	}
	i, err := pick("Sandbox", items, selected)
	if err != nil {
		return api.Sandbox{}, err
	}
	return list[i], nil
}

func selectedName(explicit string) (string, error) {
	if explicit != "" {
		return explicit, nil
	}
	if name := os.Getenv(sandboxEnv); name != "" {
		return name, nil
	}
	cfg, err := client.LoadConfig()
	return cfg.Sandbox, err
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
		return api.Sandbox{}, errors.New("you have no sandboxes yet: run bat new")
	case isTTY(os.Stdin) && isTTY(os.Stderr):
		sb, err := chooseSandbox(ctx, c, "")
		if err == nil {
			info("tip: run %s to stop being asked", cyan("bat use "+sb.Name))
		}
		return sb, err
	}
	return api.Sandbox{}, errors.New("no sandbox selected: run bat use <sandbox> or pass --sandbox")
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
