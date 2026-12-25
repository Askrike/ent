package cli

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/client"
	"github.com/Askrike/ent/internal/metadata"
)

func mustClient() (*client.Client, error) {
	c, err := client.FromEnv()
	if err == nil {
		c.Source = "cli"
		if isTTY(os.Stderr) {
			c.StillWaiting = stillWaitingNotice(c.URL)
		}
	}
	return c, err
}

func parseEnv(pairs []string) (map[string]string, error) {
	out := map[string]string{}
	for _, p := range pairs {
		k, v, ok := strings.Cut(p, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("invalid env %q, expected KEY=VALUE", p)
		}
		out[k] = v
	}
	return out, nil
}

func sandboxCommands() []*cobra.Command {
	return []*cobra.Command{newCmd(), forkCmd(), templateCmd(), listCmd(), sizesCmd(), infoCmd(), lifecycleCmd("start", "Start a stopped sandbox"), lifecycleCmd("stop", "Shut a sandbox down (its disk is kept)"), lifecycleCmd("restart", "Reboot a sandbox"), moveCmd(), backupCmd(), restoreCmd(), useCmd(), rmCmd(), renameCmd(), toolsCmd(), autoStopCmd()}
}

func newCmd() *cobra.Command {
	var req api.CreateSandboxRequest
	var env, without []string
	var noWait bool
	cmd := &cobra.Command{
		Use:     "new [name]",
		Aliases: []string{"create"},
		GroupID: "sandbox",
		Short:   "Create a sandbox",
		Long:    "Creates a sandbox and makes it this terminal's current one. Pick its size with --size (ent sizes lists them) or set --cpus, --memory and --disk yourself.\nWith --from it starts as a copy of a saved template's disk, the same size unless you pass one, and when the template has a setup command ent waits for it and shows its result.\nent places it on the worker with the most free memory in the default group; --group or --worker pick another, and a template's copy goes to its template's group.",
		Example: "  ent new\n  ent new my-app --size large --repo acme/web\n  ent new -e DEBUG=1 --worker hetzner-1\n  ent new trainer --group gpu\n  ent create --from web-stack pr-42\n  ent new agent-1 --clean --size medium --auto-stop 30m",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			if len(args) == 1 {
				req.Name = args[0]
			}
			if req.Env, err = parseEnv(env); err != nil {
				return err
			}
			if req.Tools, err = toolChanges(without, false); err != nil {
				return err
			}
			ctx := cmd.Context()
			sb, err := c.CreateSandbox(ctx, req)
			if err != nil {
				return err
			}
			setCurrentSandbox(sb.Name)
			if !wantJSON() {
				from := ""
				if sb.Template != "" {
					from = fmt.Sprintf(" from template %s v%d", sb.Template, sb.TemplateVersion)
				}
				info("creating %s%s on %s (%d vCPU, %s GB RAM, %d GB disk)", bold(sb.Name), from, sb.NodeName, sb.CPUs, gb(sb.MemoryMB), sb.DiskGB)
				if sb.MemoryMB < api.DesktopMemoryMB {
					info(yellow("%s"), api.DesktopMemoryHint)
				}
			}
			return waitUntilRunning(ctx, c, sb, noWait)
		},
	}
	f := cmd.Flags()
	f.StringVarP(&req.Size, "size", "s", "", "small, medium or large; ent sizes shows what each one has and costs")
	f.IntVar(&req.CPUs, "cpus", 0, "override vCPUs")
	f.IntVar(&req.MemoryMB, "memory", 0, "override memory in MB")
	f.IntVar(&req.DiskGB, "disk", 0, "override disk size in GB")
	f.StringArrayVarP(&req.Repos, "repo", "r", nil, "GitHub repository to clone into the home directory (repeatable)")
	f.StringArrayVarP(&env, "env", "e", nil, "environment variable KEY=VALUE (repeatable)")
	f.StringVarP(&req.Node, "worker", "w", "", "place the sandbox on this worker")
	f.StringVarP(&req.Group, "group", "g", "", "place the sandbox on a worker in this group instead of the "+api.DefaultGroup+" group")
	f.StringVar(&req.From, "from", "", "start from this template instead of the base image")
	f.StringArrayVar(&without, "without", nil, "leave out a tool: "+strings.Join(api.ToolIDs(), ", ")+" (repeatable)")
	f.BoolVar(&req.Clean, "clean", false, "give it none of your credentials: no Claude sign-in, GitHub access, environment variables, apps or saved logins; forks and templates of it stay clean")
	f.StringVar(&req.AutoStop, "auto-stop", "", "stop it after this long idle, such as 30m, 2h or 3d, or never; default: your setting, else the server's")
	cmd.RegisterFlagCompletionFunc("auto-stop", cobra.FixedCompletions([]cobra.Completion{"never", "30m", "1h", "4h", "1d"}, cobra.ShellCompDirectiveNoFileComp))
	cmd.RegisterFlagCompletionFunc("from", completeTemplateFlag)
	cmd.RegisterFlagCompletionFunc("without", cobra.FixedCompletions(api.ToolIDs(), cobra.ShellCompDirectiveNoFileComp))
	cmd.RegisterFlagCompletionFunc("size", cobra.FixedCompletions([]cobra.Completion{"small", "medium", "large"}, cobra.ShellCompDirectiveNoFileComp))
	cmd.RegisterFlagCompletionFunc("worker", completeWorker)
	cmd.RegisterFlagCompletionFunc("group", completeGroup)
	f.BoolVar(&noWait, "no-wait", false, "return immediately instead of waiting until it is running")
	return cmd
}

func output(v any, human func()) error {
	if wantJSON() {
		printJSON(v)
		return nil
	}
	human()
	return nil
}

func listCmd() *cobra.Command {
	return &cobra.Command{
		Use:        "ls",
		Aliases:    []string{"list"},
		SuggestFor: []string{"sandboxes", "ps"},
		GroupID:    "sandbox",
		Short:      "List sandboxes",
		Args:       cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			list, err := c.ListSandboxes(cmd.Context())
			if err != nil {
				return err
			}
			return output(list, func() {
				if len(list) == 0 {
					fmt.Println(dim("No sandboxes yet. Create one with ") + cyan("ent new"))
					return
				}
				current, _ := currentSandbox()
				rows := [][]string{}
				for _, s := range list {
					uptime := "-"
					if s.State == api.SandboxRunning && s.StartedAt != nil && !s.WorkerOffline {
						uptime = uptimeSince(*s.StartedAt)
					}
					ports := []string{}
					for _, p := range s.Ports {
						ports = append(ports, fmt.Sprint(p.Port))
					}
					name := bold(s.Name)
					if s.Name == current {
						name += dim(" (current)")
					}
					if s.Access != "" {
						name += dim(" (shared by " + s.Owner + ", " + roleLabel(s.Access) + ")")
					}
					rows = append(rows, []string{name, sandboxState(s), s.NodeName, fmt.Sprintf("%d/%sG/%dG", s.CPUs, gb(s.MemoryMB), s.DiskGB), uptime, strings.Join(ports, ",")})
				}
				table([]string{"name", "state", "worker", "cpu/mem/disk", "uptime", "ports"}, rows)
			})
		},
	}
}

func sizesCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "sizes",
		GroupID: "sandbox",
		Short:   "List sandbox sizes and what they cost",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			sizes, err := c.ListSizes(cmd.Context())
			if err != nil {
				return err
			}
			return output(sizes, func() { printSizes(sizes) })
		},
	}
}

func printSizes(sizes []api.Size) {
	priced := slices.ContainsFunc(sizes, func(s api.Size) bool { return s.Price != "" })
	header := []string{"size", "vcpu", "memory", "disk"}
	if priced {
		header = append(header, "price")
	}
	rows := [][]string{}
	for _, s := range sizes {
		name := bold(s.Name)
		if s.Default {
			name += dim(" (default)")
		}
		row := []string{name, fmt.Sprint(s.CPUs), gb(s.MemoryMB) + " GB", fmt.Sprintf("%d GB", s.DiskGB)}
		if priced {
			row = append(row, cmp.Or(s.Price, "-"))
		}
		rows = append(rows, row)
	}
	table(header, rows)
}

func infoCmd() *cobra.Command {
	return &cobra.Command{
		Use:               "info <sandbox>",
		Aliases:           []string{"get"},
		GroupID:           "sandbox",
		Short:             "Show details about a sandbox",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeSandbox,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			s, err := sandboxDetails(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}
			return output(s, func() {
				kv := func(k, v string) { fmt.Printf("  %s %s\n", dim(fmt.Sprintf("%-10s", k)), v) }
				fmt.Println(bold(s.Name) + "  " + sandboxState(s))
				if s.WorkerOffline {
					fmt.Println("  " + yellow(fmt.Sprintf("worker %s is offline, so this sandbox cannot be reached until it reconnects (ent worker ls)", s.NodeName)))
				}
				kv("id", s.ID)
				kv("dashboard", c.URL+"/sandboxes/"+s.ID)
				kv("worker", s.NodeName)
				kv("size", fmt.Sprintf("%s · %d vCPU · %s GB RAM · %d GB disk", s.Size, s.CPUs, gb(s.MemoryMB), s.DiskGB))
				if s.IP != "" {
					kv("ip", s.IP)
				}
				kv("created", s.CreatedAt.Local().Format("2006-01-02 15:04")+" "+dim("("+ago(s.CreatedAt)+")"))
				if s.Template != "" {
					kv("template", fmt.Sprintf("%s v%d", s.Template, s.TemplateVersion))
				}
				if f := s.ForkedFrom; f != nil {
					if f.Deleted {
						kv("fork of", f.Name+" "+dim("(deleted)"))
					} else {
						kv("fork of", f.Name)
					}
				}
				if s.Setup != nil {
					kv("setup", string(s.Setup.State)+" "+dim(clip(s.Setup.Command, 60)))
					if s.Setup.State == api.SetupFailed && s.Setup.Log != "" {
						fmt.Println(indent(s.Setup.Log, "    "))
					}
				}
				if len(s.Repos) > 0 {
					kv("repos", strings.Join(s.Repos, ", "))
				}
				if s.Clean {
					kv("clean", "yes "+dim("(none of your credentials, environment, apps or logins)"))
				}
				kv("tools", toolSummary(s.Tools))
				kv("auto-stop", autoStopSummary(s))
				if s.StopReason != "" && s.State == api.SandboxStopped {
					kv("stopped", s.StopReason)
				}
				if s.DeleteAt != nil {
					line := "deleted on " + s.DeleteAt.Local().Format("2 Jan 2006 15:04") + " unless started"
					if s.DeleteWarning {
						line = yellow(line)
					}
					kv("retention", line)
				}
				for _, p := range s.Ports {
					vis := "private"
					if p.Public {
						vis = "public"
					}
					kv(fmt.Sprintf("port %d", p.Port), p.URL+" "+dim(vis))
					if p.TCPAddress != "" {
						kv(fmt.Sprintf("tcp %d", p.Port), p.TCPAddress+" "+dim("public TCP"))
					}
				}
				if s.Error != "" {
					kv("error", red(s.Error))
				}
			})
		},
	}
}

func sandboxDetails(ctx context.Context, c *client.Client, name string) (api.Sandbox, error) {
	if isThisSandbox(name) {
		var s api.Sandbox
		if err := metadata.RequestContext(ctx, http.MethodGet, "/v1/self", nil, &s); err == nil {
			return s, nil
		}
	}
	return c.GetSandbox(ctx, name)
}

func isThisSandbox(name string) bool {
	if os.Getenv("ENT_SANDBOX_TOKEN") == "" || name == "" {
		return false
	}
	return name == os.Getenv("ENT_SANDBOX_NAME") || name == os.Getenv("ENT_SANDBOX_ID")
}

func lifecycleCmd(action, short string) *cobra.Command {
	var force, noWait bool
	cmd := &cobra.Command{
		Use:               action + " <sandbox>...",
		GroupID:           "sandbox",
		Short:             short,
		Args:              cobra.MinimumNArgs(1),
		ValidArgsFunction: completeSandboxes,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			want := api.SandboxRunning
			if action == "stop" {
				want = api.SandboxStopped
			}
			var results []api.Sandbox
			for _, id := range args {
				sb, err := c.SandboxAction(cmd.Context(), id, action, force)
				if err != nil {
					return err
				}
				if !noWait {
					sb, err = c.WaitForState(cmd.Context(), sb.ID, want, printTransition(want))
					if err != nil {
						return err
					}
				}
				results = append(results, sb)
				if !wantJSON() {
					success("%s is %s", bold(sb.Name), sb.State)
				}
			}
			if wantJSON() {
				printJSON(results)
			}
			return nil
		},
	}
	if action == "stop" {
		cmd.Flags().BoolVar(&force, "force", false, "power off immediately instead of shutting down cleanly")
	}
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "do not wait for the operation to finish")
	return cmd
}

func confirm(yes bool, prompt string) error {
	if yes {
		return nil
	}
	if !isTTY(os.Stdin) {
		return errors.New("not confirmed: stdin is not a terminal, so pass --yes")
	}
	fmt.Fprint(os.Stderr, prompt+" [y/N] ")
	line, err := readInterruptibly(func() (string, error) { return bufio.NewReader(os.Stdin).ReadString('\n') })
	if errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, dim("nothing changed"))
		return err
	}
	line = strings.ToLower(strings.TrimSpace(line))
	if line == "y" || line == "yes" {
		return nil
	}
	fmt.Fprintln(os.Stderr, dim("nothing changed"))
	return errPickCancelled
}

func rmCmd() *cobra.Command {
	var yes, force bool
	cmd := &cobra.Command{
		Use:               "rm <sandbox>...",
		Annotations:       map[string]string{explicitSandbox: "true"},
		Aliases:           []string{"delete"},
		GroupID:           "sandbox",
		Short:             "Delete sandboxes and their disks",
		Args:              cobra.MinimumNArgs(1),
		ValidArgsFunction: completeSandboxes,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			targets := make([]api.Sandbox, len(args))
			names := make([]string, len(args))
			for i, ref := range args {
				if targets[i], err = c.GetSandbox(cmd.Context(), ref); err != nil {
					return err
				}
				names[i] = targets[i].Name
			}
			if err := confirm(yes, fmt.Sprintf("Delete %s? This destroys the disk.", strings.Join(names, ", "))); err != nil {
				return err
			}
			for _, sb := range targets {
				if err := c.DeleteSandbox(cmd.Context(), sb.ID, force); err != nil {
					return err
				}
				ctx, cancel := context.WithTimeout(cmd.Context(), 3*time.Minute)
				for {
					if _, err := c.GetSandbox(ctx, sb.ID); client.IsNotFound(err) {
						break
					} else if ctx.Err() != nil {
						break
					}
					time.Sleep(time.Second)
				}
				cancel()
				replaceCurrentSandbox(sb.Name, "")
				if !wantJSON() {
					success("deleted %s", bold(sb.Name))
				}
			}
			if wantJSON() {
				printJSON(map[string]any{"deleted": names})
			}
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	cmd.Flags().BoolVar(&force, "force", false, "remove the record even if the worker is unreachable")
	return cmd
}

func stoppedWaiting(ctx context.Context, what string) {
	if ctx.Err() != nil && !jsonOutput {
		fmt.Fprintf(os.Stderr, "\n%s\n", dim("› stopped waiting; "+what))
	}
}

func waitUntilRunning(ctx context.Context, c *client.Client, sb api.Sandbox, noWait bool) error {
	if noWait {
		return output(sb, func() {})
	}
	start := time.Now()
	name := sb.Name
	sb, err := c.WaitForState(ctx, sb.ID, api.SandboxRunning, printTransition(api.SandboxRunning))
	if err != nil {
		stoppedWaiting(ctx, fmt.Sprintf("%s keeps starting without you (ent ls shows it, ent rm %s deletes it)", name, name))
		return err
	}
	if sb.Setup != nil {
		if !wantJSON() {
			success("%s is running %s", bold(sb.Name), dim(fmt.Sprintf("(%.1fs)", time.Since(start).Seconds())))
		}
		if sb, err = waitForSetup(ctx, c, sb); err != nil {
			return err
		}
		if err := setupFailed(sb); err != nil {
			if wantJSON() {
				printJSON(sb)
			}
			return err
		}
	}
	return output(sb, func() {
		if sb.Setup != nil {
			success("setup finished %s", dim(fmt.Sprintf("(%.1fs)", time.Since(start).Seconds())))
		} else {
			success("%s is running %s", bold(sb.Name), dim(fmt.Sprintf("(%.1fs)", time.Since(start).Seconds())))
		}
		fmt.Println()
		nextSteps([][2]string{
			{"ent ssh", "open a shell in it (it is current in this terminal)"},
			{"ent claude", "start Claude Code in it"},
			{"ent desktop " + sb.Name, "open the desktop in your browser"},
		})
	})
}

func printTransition(want api.SandboxState) func(api.Sandbox) {
	var last api.SandboxState
	progressShown := false
	return func(s api.Sandbox) {
		if wantJSON() {
			return
		}
		if s.State == last {
			if s.CopiedBytes > 0 && colorOn() {
				fmt.Fprintf(os.Stderr, "\r\x1b[K%s%s copied", dim("› "), formatCopied(s.CopiedBytes))
				progressShown = true
			}
			return
		}
		last = s.State
		if progressShown {
			fmt.Fprint(os.Stderr, "\r\x1b[K")
			progressShown = false
		}
		if s.State == want {
			return
		}
		if s.State == api.SandboxMoving {
			info("moving from %s to another worker", s.NodeName)
			return
		}
		info("%s", s.State)
	}
}

func moveCmd() *cobra.Command {
	var req api.MoveSandboxRequest
	var noWait bool
	cmd := &cobra.Command{
		Use:               "move <sandbox>",
		GroupID:           "sandbox",
		Short:             "Move a stopped sandbox to another worker",
		Long:              "Copies a stopped sandbox's disk to another worker and removes it from the old one. Without --worker it goes to the worker in the same group with the most free memory. Starting a sandbox whose worker is full or draining moves it the same way.",
		Example:           "  ent move my-app\n  ent move my-app --worker hetzner-2",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeSandbox,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			sb, err := c.MoveSandbox(ctx, args[0], req)
			if err != nil {
				return err
			}
			if noWait {
				return output(sb, func() { info("moving %s from %s", bold(sb.Name), sb.NodeName) })
			}
			from := sb.NodeName
			start := time.Now()
			if !wantJSON() {
				info("moving %s from %s; large disks take a few minutes", bold(sb.Name), from)
			}
			sb, err = waitForMove(ctx, c, sb.ID)
			if err != nil {
				return err
			}
			if sb.Error != "" {
				return errors.New(sb.Error)
			}
			return output(sb, func() {
				success("%s moved from %s to %s %s", bold(sb.Name), from, sb.NodeName, dim("("+time.Since(start).Round(time.Second).String()+")"))
			})
		},
	}
	cmd.Flags().StringVarP(&req.Node, "worker", "w", "", "move it to this worker")
	cmd.RegisterFlagCompletionFunc("worker", completeWorker)
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "return immediately instead of waiting until it has moved")
	return cmd
}

func waitForMove(ctx context.Context, c *client.Client, id string) (api.Sandbox, error) {
	live := !wantJSON() && colorOn()
	shown := false
	for {
		sb, err := c.GetSandbox(ctx, id)
		if err != nil {
			return sb, err
		}
		if sb.State != api.SandboxMoving {
			if shown {
				fmt.Fprint(os.Stderr, "\r\x1b[K")
			}
			return sb, nil
		}
		if live && sb.CopiedBytes > 0 {
			fmt.Fprintf(os.Stderr, "\r\x1b[K%s%s copied", dim("› "), formatCopied(sb.CopiedBytes))
			shown = true
		}
		select {
		case <-ctx.Done():
			return sb, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func formatCopied(n int64) string {
	if n < 1<<30 {
		return fmt.Sprintf("%d MB", n>>20)
	}
	return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
}

func forkCmd() *cobra.Command {
	var noWait bool
	cmd := &cobra.Command{
		Use:               "fork <sandbox> [name]",
		GroupID:           "sandbox",
		Short:             "Create a copy of a sandbox, disk and all",
		Long:              "Copies a sandbox's disk into a new sandbox on the same worker, or for a stopped sandbox on another worker in its group when that one is full, with the same size, repositories and environment variables. The copy boots fresh: files, installed packages, git checkouts and Claude Code history carry over, running processes do not.\nForking a running sandbox pauses writes to its disk while it is copied, a minute or more with several GB of data; nothing in it is restarted. Stop it first to avoid the pause.",
		Example:           "  ent fork my-app\n  ent fork my-app try-postgres-17\n  for i in 1 2 3; do ent fork my-app --no-wait; done",
		Args:              cobra.RangeArgs(1, 2),
		ValidArgsFunction: completeSandboxes,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			var req api.ForkSandboxRequest
			if len(args) == 2 {
				req.Name = args[1]
			}
			ctx := cmd.Context()
			sb, err := c.ForkSandbox(ctx, args[0], req)
			if err != nil {
				return err
			}
			setCurrentSandbox(sb.Name)
			if !wantJSON() {
				info("forking %s into %s on %s", bold(args[0]), bold(sb.Name), sb.NodeName)
			}
			return waitUntilRunning(ctx, c, sb, noWait)
		},
	}
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "return immediately instead of waiting until it is running")
	return cmd
}

func renameCmd() *cobra.Command {
	return &cobra.Command{
		Use:               "rename <sandbox> <new-name>",
		GroupID:           "sandbox",
		Short:             "Rename a sandbox",
		Args:              cobra.ExactArgs(2),
		ValidArgsFunction: completeSandbox,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			sb, err := c.RenameSandbox(cmd.Context(), args[0], args[1])
			if err != nil {
				return err
			}
			replaceCurrentSandbox(args[0], sb.Name)
			return output(sb, func() { success("renamed to %s", bold(sb.Name)) })
		},
	}
}

func toolsCmd() *cobra.Command {
	return &cobra.Command{
		Use:               "tools <sandbox> [on|off <tool>...]",
		GroupID:           "sandbox",
		Short:             "Show or change the tools Claude Code gets in a sandbox",
		Long:              "Every sandbox starts with every tool on. Turning one off removes its MCP server and its instructions from Claude Code in that sandbox; turning it on adds them back. Running sandboxes are updated right away, and forks and templates keep the tools of the sandbox they copy.\n\nTools:\n" + toolList(),
		Example:           "  ent tools my-app\n  ent tools my-app off android desktop\n  ent tools on android",
		ValidArgsFunction: completeSandboxThenTools,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 || (len(args) >= 3 && (args[1] == "on" || args[1] == "off")) {
				return nil
			}
			return errors.New("use ent tools <sandbox>, or ent tools <sandbox> on|off <tool>...")
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			var sb api.Sandbox
			if len(args) == 1 {
				sb, err = c.GetSandbox(cmd.Context(), args[0])
			} else {
				var changes map[string]bool
				if changes, err = toolChanges(args[2:], args[1] == "on"); err != nil {
					return err
				}
				sb, err = c.SetSandboxTools(cmd.Context(), args[0], changes)
			}
			if err != nil {
				return err
			}
			return output(sb, func() {
				fmt.Println(bold(sb.Name) + " tools")
				for _, t := range api.Tools {
					fmt.Printf("  %s %-16s %s\n", check(sb.Tools[t.ID]), t.ID, dim(t.Name))
				}
			})
		},
	}
}

func toolChanges(ids []string, enabled bool) (map[string]bool, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	changes := map[string]bool{}
	for _, id := range ids {
		for _, part := range strings.Split(id, ",") {
			part = strings.TrimSpace(part)
			if !api.ValidTool(part) {
				return nil, fmt.Errorf("unknown tool %q; tools are %s", part, strings.Join(api.ToolIDs(), ", "))
			}
			changes[part] = enabled
		}
	}
	return changes, nil
}

func toolList() string {
	var b strings.Builder
	for _, t := range api.Tools {
		fmt.Fprintf(&b, "  %-10s %s\n", t.ID, t.Description)
	}
	return b.String()
}

func toolSummary(tools map[string]bool) string {
	var on, off []string
	for _, t := range api.Tools {
		if tools[t.ID] {
			on = append(on, t.ID)
		} else {
			off = append(off, t.ID)
		}
	}
	summary := strings.Join(on, ", ")
	if len(on) == 0 {
		summary = "none"
	}
	if len(off) > 0 {
		summary += dim(" (off: " + strings.Join(off, ", ") + ")")
	}
	return summary
}

func autoStopSummary(s api.Sandbox) string {
	after := api.FormatAutoStop(time.Duration(s.AutoStopSeconds) * time.Second)
	if s.AutoStopSeconds > 0 {
		after = "after " + api.HumanDuration(time.Duration(s.AutoStopSeconds)*time.Second) + " idle"
	}
	switch s.AutoStopFrom {
	case api.AutoStopFromUser:
		after += dim(" (your default)")
	case api.AutoStopFromServer:
		after += dim(" (server default)")
	}
	if s.IdleSince != nil {
		after += dim(", idle for " + api.HumanDuration(time.Since(*s.IdleSince)))
	}
	return after
}

func autoStopSentence(s api.Sandbox) string {
	summary := autoStopSummary(s)
	if s.AutoStopSeconds > 0 {
		return "stops " + summary
	}
	return "never stops by itself" + strings.TrimPrefix(summary, api.FormatAutoStop(0))
}

func autoStopCmd() *cobra.Command {
	return &cobra.Command{
		Use:               "auto-stop <sandbox> [<duration>|never|default]",
		GroupID:           "sandbox",
		Short:             "Show or set how long a sandbox may sit idle before it stops",
		Long:              "A sandbox counts as idle when no Claude session in it is working or has a timer or cron job waiting, nobody typed in a terminal or used the desktop (an open but untouched one does not count), nothing called its exec, file or session API, its previews got no traffic, no routine ran in it and its CPU stayed under 10%. After the idle time it is stopped cleanly, like ent stop, and starts again as usual. Durations go from 5m to 30d; never turns it off, and default follows your setting in the dashboard, else the server's.",
		Example:           "  ent auto-stop my-app\n  ent auto-stop my-app 2h\n  ent auto-stop my-app never\n  ent auto-stop my-app default",
		Args:              cobra.RangeArgs(1, 2),
		ValidArgsFunction: completeSandbox,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			var sb api.Sandbox
			if len(args) == 1 {
				sb, err = c.GetSandbox(cmd.Context(), args[0])
			} else {
				sb, err = c.SetSandboxAutoStop(cmd.Context(), args[0], args[1])
			}
			if err != nil {
				return err
			}
			return output(sb, func() {
				fmt.Printf("%s %s\n", bold(sb.Name), autoStopSentence(sb))
			})
		},
	}
}

func adminCmd() *cobra.Command {
	return &cobra.Command{
		Use:               "admin <sandbox> <on|off>",
		Short:             "Make a sandbox an admin sandbox",
		Long:              "An admin sandbox gets a token with full account access instead of one limited to the sandboxes it created, so the agent inside can use the whole dashboard, settings included. Only turn it on for a sandbox you trust.",
		Args:              cobra.ExactArgs(2),
		ValidArgsFunction: completeSandboxThenOnOff,
		RunE: func(cmd *cobra.Command, args []string) error {
			on := args[1] == "on"
			if !on && args[1] != "off" {
				return errors.New("use 'on' or 'off'")
			}
			c, err := mustClient()
			if err != nil {
				return err
			}
			sb, err := c.SetSandboxAdmin(cmd.Context(), args[0], on)
			if err != nil {
				return err
			}
			return output(sb, func() {
				success("%s is %s an admin sandbox", bold(sb.Name), map[bool]string{true: "now", false: "no longer"}[sb.Admin])
			})
		},
	}
}

func sandboxState(s api.Sandbox) string {
	if workerOfflineState(s) {
		return red(sandboxStateText(s))
	}
	return stateColor(string(s.State))
}

func sandboxStateText(s api.Sandbox) string {
	if workerOfflineState(s) {
		return "worker offline"
	}
	return string(s.State)
}

func workerOfflineState(s api.Sandbox) bool {
	return s.WorkerOffline && s.State != api.SandboxStopped && s.State != api.SandboxError
}

func nextSteps(steps [][2]string) {
	width := 0
	for _, step := range steps {
		width = max(width, len(step[0]))
	}
	for _, step := range steps {
		fmt.Printf("  %s%s  %s\n", cyan(step[0]), strings.Repeat(" ", width-len(step[0])), dim(step[1]))
	}
}
