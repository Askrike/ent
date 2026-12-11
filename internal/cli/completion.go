package cli

import (
	"context"
	"slices"
	"time"

	"github.com/spf13/cobra"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/client"
)

const completionTimeout = 3 * time.Second

func completionClient() (*client.Client, context.Context, context.CancelFunc, bool) {
	c, err := mustClient()
	if err != nil {
		return nil, nil, nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), completionTimeout)
	return c, ctx, cancel, true
}

func sandboxCompletions(exclude []string) ([]cobra.Completion, cobra.ShellCompDirective) {
	c, ctx, cancel, ok := completionClient()
	if !ok {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	defer cancel()
	list, err := c.ListSandboxes(ctx)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return sandboxChoices(list, exclude), cobra.ShellCompDirectiveNoFileComp
}

func sandboxChoices(list []api.Sandbox, exclude []string) []cobra.Completion {
	var out []cobra.Completion
	for _, s := range list {
		if slices.Contains(exclude, s.Name) || slices.Contains(exclude, s.ID) {
			continue
		}
		out = append(out, cobra.CompletionWithDesc(s.Name, string(s.State)))
	}
	return out
}

func completeSandboxThen(next cobra.CompletionFunc) cobra.CompletionFunc {
	return func(cmd *cobra.Command, args []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
		if len(args) == 0 {
			return sandboxCompletions(nil)
		}
		return next(cmd, args, toComplete)
	}
}

var (
	completeSandbox          = completeSandboxThen(cobra.NoFileCompletions)
	completeSandboxThenFiles = completeSandboxThen(func(*cobra.Command, []string, string) ([]cobra.Completion, cobra.ShellCompDirective) {
		return nil, cobra.ShellCompDirectiveDefault
	})
	completeSandboxThenOnOff = completeSandboxThen(func(_ *cobra.Command, args []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
		if len(args) == 1 {
			return []cobra.Completion{"on", "off"}, cobra.ShellCompDirectiveNoFileComp
		}
		return nil, cobra.ShellCompDirectiveNoFileComp
	})
	completeSandboxThenTools = completeSandboxThen(func(_ *cobra.Command, args []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
		if len(args) == 1 {
			return []cobra.Completion{"on", "off"}, cobra.ShellCompDirectiveNoFileComp
		}
		var rest []cobra.Completion
		for _, id := range api.ToolIDs() {
			if !slices.Contains(args[2:], id) {
				rest = append(rest, id)
			}
		}
		return rest, cobra.ShellCompDirectiveNoFileComp
	})
)

func completeSandboxes(_ *cobra.Command, args []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
	return sandboxCompletions(args)
}

func completeSandboxFlag(*cobra.Command, []string, string) ([]cobra.Completion, cobra.ShellCompDirective) {
	return sandboxCompletions(nil)
}

func completeWorker(_ *cobra.Command, args []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	c, ctx, cancel, ok := completionClient()
	if !ok {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	defer cancel()
	nodes, err := c.ListNodes(ctx)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	var out []cobra.Completion
	for _, n := range nodes {
		out = append(out, cobra.CompletionWithDesc(n.Name, string(n.State)))
	}
	return out, cobra.ShellCompDirectiveNoFileComp
}

func completeWorkerThenGroup(cmd *cobra.Command, args []string, prefix string) ([]cobra.Completion, cobra.ShellCompDirective) {
	if len(args) == 1 && cmd.Name() == "group" {
		return completeGroup(cmd, args, prefix)
	}
	return completeWorker(cmd, args, prefix)
}

func completeGroup(_ *cobra.Command, _ []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
	c, ctx, cancel, ok := completionClient()
	if !ok {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	defer cancel()
	nodes, err := c.ListNodes(ctx)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return workerGroups(nodes), cobra.ShellCompDirectiveNoFileComp
}

func workerGroups(nodes []api.Node) []string {
	var groups []string
	for _, n := range nodes {
		if !slices.Contains(groups, n.Group) {
			groups = append(groups, n.Group)
		}
	}
	return groups
}

func completeUser(_ *cobra.Command, args []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	c, ctx, cancel, ok := completionClient()
	if !ok {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	defer cancel()
	users, err := c.ListUsers(ctx)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	var out []cobra.Completion
	for _, u := range users {
		out = append(out, u.Login)
	}
	return out, cobra.ShellCompDirectiveNoFileComp
}
