package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/client"
)

const templatePollInterval = 2 * time.Second

func templateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "template",
		Aliases: []string{"templates"},
		GroupID: "sandbox",
		Short:   "Save sandboxes as templates that new sandboxes and routine runs start from",
		Long: "A template is a frozen copy of a sandbox's disk. New sandboxes ('bat new --from <template>') and routine runs ('bat routine create --template') start from it, so changing the sandbox afterwards never changes what they get.\n" +
			"Saving again under the same name makes a new version; sandboxes made from older versions keep their own copy.\n" +
			"An optional --setup command runs once as user 'user' after each new sandbox's first boot, for example to pull the latest code.",
		Example: "  bat template save web web-stack --setup 'cd ~/app && git pull && npm ci'\n" +
			"  bat new --from web-stack\n" +
			"  bat template ls\n" +
			"  bat template rm web-stack",
	}
	cmd.AddCommand(templateSaveCmd(), templateListCmd(), templateRemoveCmd())
	return cmd
}

func templateSaveCmd() *cobra.Command {
	var setup string
	var noWait bool
	cmd := &cobra.Command{
		Use:   "save <sandbox> <name>",
		Short: "Save a sandbox's disk as a template, or as a new version of one",
		Long: "Copies the sandbox's disk into a template on the same worker. The copy never boots and needs no memory, only disk.\n" +
			"Saving a running sandbox pauses writes to its disk while it is copied; nothing in it restarts.\n" +
			"Saving under an existing name makes the next version; the old version is kept until the new copy is done, and stays if the copy fails.\n" +
			"Without --setup a new version keeps the previous setup command; --setup '' removes it.",
		Example:           "  bat template save web web-stack\n  bat template save web web-stack --setup 'cd ~/app && git pull && npm ci'",
		Args:              cobra.ExactArgs(2),
		ValidArgsFunction: completeSandbox,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			req := api.SaveTemplateRequest{Sandbox: args[0], Name: args[1]}
			if cmd.Flags().Changed("setup") {
				req.Setup = &setup
			}
			ctx := cmd.Context()
			tpl, err := c.SaveTemplate(ctx, req)
			if err != nil {
				return err
			}
			if noWait {
				return output(tpl, func() { info("saving %s from %s", bold(tpl.Name), args[0]) })
			}
			if !wantJSON() {
				info("copying %s into template %s on %s", bold(args[0]), bold(tpl.Name), tpl.NodeName)
			}
			before := tpl.Version
			tpl, err = c.WaitForTemplate(ctx, tpl, templatePollInterval)
			if err != nil {
				return err
			}
			if tpl.Version == before {
				if wantJSON() {
					printJSON(tpl)
				}
				return fmt.Errorf("saving %s failed: %s", tpl.Name, firstNonEmpty(tpl.Error, "unknown error"))
			}
			return output(tpl, func() {
				success("saved %s version %d", bold(tpl.Name), tpl.Version)
				fmt.Printf("  %s  %s\n", cyan("bat new --from "+tpl.Name), dim("create a sandbox from it"))
			})
		},
	}
	cmd.Flags().StringVar(&setup, "setup", "", "shell command run once as user 'user' after each new sandbox's first boot")
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "return immediately instead of waiting for the copy")
	return cmd
}

func templateState(t api.Template) string {
	switch t.State {
	case api.TemplateSaving:
		return yellow("saving")
	case api.TemplateFailed:
		return red("failed")
	}
	if t.Error != "" {
		return yellow("ready, last save failed")
	}
	return green("ready")
}

func templateVersion(t api.Template) string {
	if t.Version == 0 {
		return "-"
	}
	return fmt.Sprintf("v%d", t.Version)
}

func templateListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "ls",
		Aliases: []string{"list"},
		Short:   "List your templates",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			list, err := c.ListTemplates(cmd.Context())
			if err != nil {
				return err
			}
			return output(list, func() {
				if len(list) == 0 {
					info("no templates yet; save one with %s", cyan("bat template save <sandbox> <name>"))
					return
				}
				rows := make([][]string, len(list))
				for i, t := range list {
					size := "-"
					if t.DiskGB > 0 {
						size = fmt.Sprintf("%d/%sG/%dG", t.CPUs, gb(t.MemoryMB), t.DiskGB)
					}
					rows[i] = []string{bold(t.Name), templateVersion(t), templateState(t), firstNonEmpty(t.SourceName, "-"), firstNonEmpty(t.NodeName, "-"), size, ago(t.UpdatedAt), clip(firstNonEmpty(t.Setup, "-"), 40)}
				}
				table([]string{"name", "version", "state", "source", "worker", "cpu/mem/disk", "updated", "setup"}, rows)
			})
		},
	}
}

func templateRemoveCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:               "rm <template>",
		Aliases:           []string{"delete"},
		Short:             "Delete a template and its disk copy",
		Long:              "Deletes the template and the disk copy behind it. Sandboxes already made from it are separate copies and stay.",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeTemplate,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			tpl, err := c.GetTemplate(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if err := confirm(yes, fmt.Sprintf("Delete template %s?", tpl.Name)); err != nil {
				return err
			}
			if err := c.DeleteTemplate(cmd.Context(), tpl.ID); err != nil {
				return err
			}
			return output(map[string]string{"deleted": tpl.Name}, func() { success("deleted template %s", bold(tpl.Name)) })
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}

func completeTemplate(_ *cobra.Command, args []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return templateCompletions()
}

func completeTemplateFlag(*cobra.Command, []string, string) ([]cobra.Completion, cobra.ShellCompDirective) {
	return templateCompletions()
}

func templateCompletions() ([]cobra.Completion, cobra.ShellCompDirective) {
	c, ctx, cancel, ok := completionClient()
	if !ok {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	defer cancel()
	list, err := c.ListTemplates(ctx)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	var out []cobra.Completion
	for _, t := range list {
		out = append(out, cobra.CompletionWithDesc(t.Name, templateVersion(t)))
	}
	return out, cobra.ShellCompDirectiveNoFileComp
}

func waitForSetup(ctx context.Context, c *client.Client, sb api.Sandbox) (api.Sandbox, error) {
	if sb.Setup == nil {
		return sb, nil
	}
	announced := false
	for !sb.Setup.State.Finished() {
		if !announced && !wantJSON() {
			info("running the template's setup: %s", dim(clip(sb.Setup.Command, 80)))
			announced = true
		}
		select {
		case <-ctx.Done():
			return sb, ctx.Err()
		case <-time.After(templatePollInterval):
		}
		next, err := c.GetSandbox(ctx, sb.ID)
		if err != nil {
			return sb, err
		}
		if next.Setup == nil {
			return next, nil
		}
		sb = next
	}
	return sb, nil
}

func setupFailed(sb api.Sandbox) error {
	if sb.Setup == nil || sb.Setup.State != api.SetupFailed {
		return nil
	}
	log := strings.TrimSpace(sb.Setup.Log)
	if log == "" {
		log = "no output"
	}
	return errors.New("the template's setup command failed in " + sb.Name + ":\n" + log)
}

func indent(text, prefix string) string {
	return prefix + strings.ReplaceAll(strings.TrimRight(text, "\n"), "\n", "\n"+prefix)
}
