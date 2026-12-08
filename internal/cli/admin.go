package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/client"
	"github.com/anforsm/bat.dev/internal/version"
	"github.com/anforsm/bat.dev/internal/worker"
)

func apiExec(script string) api.ExecRequest {
	return api.ExecRequest{Command: script, Timeout: 60}
}

func adminCommands() []*cobra.Command {
	return []*cobra.Command{loginCmd(), dashboardLinkCmd(), logoutCmd(), statusCmd(), workerCmd(), usersCmd(), configCmd(), envCmd(), updateCmd(), versionCmd()}
}

func normalizeURL(u string) string {
	u = strings.TrimRight(strings.TrimSpace(u), "/")
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		u = "https://" + u
	}
	return u
}

func loginCmd() *cobra.Command {
	var token string
	cmd := &cobra.Command{
		Use:     "login [url]",
		GroupID: "admin",
		Short:   "Log the CLI in to a båt server",
		Example: "  bat login bat.example.com\n  bat login https://bat.example.com --token bat_...",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, _ := client.LoadConfig()
			if len(args) == 1 {
				cfg.URL = normalizeURL(args[0])
			}
			if cfg.URL == "" {
				return errors.New("pass the URL of your båt server, e.g. bat login bat.example.com")
			}
			ctx := cmd.Context()
			var status api.Status
			if err := client.Public(ctx, cfg.URL, http.MethodGet, "/api/v1/status", nil, &status); err != nil {
				return fmt.Errorf("could not reach %s: %w", cfg.URL, err)
			}
			if status.SetupRequired {
				return fmt.Errorf("%s is not set up yet: open it in a browser, create the GitHub App and sign in first", cfg.URL)
			}
			if token == "" {
				host, _ := os.Hostname()
				var dc api.DeviceCode
				if err := client.Public(ctx, cfg.URL, http.MethodPost, "/api/v1/auth/device", map[string]string{"name": "CLI on " + host}, &dc); err != nil {
					return err
				}
				fmt.Fprintf(os.Stderr, "Confirm the code %s in your browser:\n  %s\n", bold(dc.UserCode), cyan(dc.VerifyURL))
				openBrowser(dc.VerifyURL)
				deadline := time.Now().Add(10 * time.Minute)
				for {
					if time.Now().After(deadline) {
						return errors.New("login timed out")
					}
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-time.After(time.Duration(dc.IntervalMS) * time.Millisecond):
					}
					var poll api.DevicePoll
					if err := client.Public(ctx, cfg.URL, http.MethodPost, "/api/v1/auth/device/poll", map[string]string{"code": dc.Code}, &poll); err != nil {
						return err
					}
					if poll.Status == "approved" {
						token = poll.Token
						break
					}
					if poll.Status == "expired" {
						return errors.New("the login code expired; run bat login again")
					}
				}
			}
			cfg.Token = token
			c, err := client.New(cfg)
			if err != nil {
				return err
			}
			if _, err := c.ListNodes(ctx); err != nil {
				return err
			}
			if err := client.SaveConfig(cfg); err != nil {
				return err
			}
			success("logged in to %s", bold(cfg.URL))
			return nil
		},
	}
	cmd.Flags().StringVar(&token, "token", "", "use an API token instead of the browser flow")
	return cmd
}

func logoutCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "logout",
		GroupID: "admin",
		Short:   "Forget the stored credentials",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, _ := client.LoadConfig()
			cfg.Token = ""
			if err := client.SaveConfig(cfg); err != nil {
				return err
			}
			success("logged out")
			return nil
		},
	}
}

func statusCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "status",
		Aliases: []string{"whoami"},
		GroupID: "admin",
		Short:   "Show the server, workers and integrations at a glance",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			st, err := c.Status(ctx)
			if err != nil {
				return err
			}
			nodes, err := c.ListNodes(ctx)
			if err != nil {
				return err
			}
			integ, err := c.Integrations(ctx)
			if err != nil {
				return err
			}
			sbs, err := c.ListSandboxes(ctx)
			if err != nil {
				return err
			}
			out := map[string]any{"server": st, "workers": nodes, "integrations": integ, "sandboxes": len(sbs)}
			return output(out, func() {
				check := func(ok bool) string {
					if ok {
						return green("✓")
					}
					return yellow("○")
				}
				fmt.Printf("%s %s %s\n\n", bold("båt"), c.URL, dim("v"+st.Version))
				online := 0
				for _, n := range nodes {
					if n.Connected {
						online++
					}
				}
				fmt.Printf("  %s workers      %d online of %d\n", check(online > 0), online, len(nodes))
				gh := "not connected (Settings → GitHub)"
				if integ.GitHub.Installed {
					gh = "app installed on " + integ.GitHub.Account
				} else if integ.GitHub.Configured {
					gh = "app created but not installed"
				}
				fmt.Printf("  %s github       %s\n", check(integ.GitHub.Installed), gh)
				cl := "not signed in (bat config claude)"
				if integ.Claude.Configured {
					cl = "signed in " + firstNonEmpty(integ.Claude.Account, integ.Claude.Hint)
					if integ.Claude.ExpiresAt != nil {
						cl += dim(" until " + integ.Claude.ExpiresAt.Local().Format("2 Jan 2006"))
					}
				}
				fmt.Printf("  %s claude code  %s\n", check(integ.Claude.Configured), cl)
				browserState := "off (bat config browser on)"
				if integ.Browser.Enabled {
					browserState = "on, Claude Code can drive Chrome"
				}
				fmt.Printf("  %s browser use  %s\n", check(integ.Browser.Enabled), browserState)
				desktopState := "off (bat config desktop on)"
				if integ.Desktop.Enabled {
					desktopState = "on, Claude Code can control any app"
				}
				fmt.Printf("  %s desktop use  %s\n", check(integ.Desktop.Enabled), desktopState)
				accessState := "off (bat config sandbox-access on)"
				if integ.SandboxAccess.Enabled {
					accessState = "on, sandboxes can create and manage their own sandboxes"
				}
				fmt.Printf("  %s båt access   %s\n", check(integ.SandboxAccess.Enabled), accessState)
				fmt.Printf("  %s sandboxes    %d\n", check(true), len(sbs))
			})
		},
	}
}

func versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Println(version.Version)
		},
	}
}

func workerCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "worker",
		Aliases: []string{"workers", "node"},
		GroupID: "admin",
		Short:   "Manage the servers that run your sandboxes",
	}
	var dataDir string
	addCmd := &cobra.Command{
		Use:   "add",
		Short: "Print the command that registers a new server",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			t, err := c.CreateJoinToken(cmd.Context())
			if err != nil {
				return err
			}
			return output(t, func() {
				fmt.Fprintln(os.Stderr, "Run this on the Linux server you want to add (needs root and KVM):")
				fmt.Println()
				fmt.Println("  " + cyan(t.Command))
				fmt.Println()
				fmt.Fprintln(os.Stderr, dim(fmt.Sprintf("› single use, expires %s", t.ExpiresAt.Local().Format("15:04"))))
			})
		},
	}
	lsCmd := &cobra.Command{
		Use:     "ls",
		Aliases: []string{"list"},
		Short:   "List workers",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			nodes, err := c.ListNodes(cmd.Context())
			if err != nil {
				return err
			}
			return output(nodes, func() {
				if len(nodes) == 0 {
					fmt.Println(dim("No workers yet. Add one with ") + cyan("bat worker add"))
					return
				}
				rows := [][]string{}
				for _, n := range nodes {
					image := string(n.Image.State)
					if n.Image.State == api.ImageBuilding {
						image = fmt.Sprintf("building %d%%", n.Image.Progress)
					}
					rows = append(rows, []string{bold(n.Name), stateColor(string(n.State)), fmt.Sprintf("%d/%d", n.AllocCPUs, n.Info.CPUs), fmt.Sprintf("%.0f/%.0fG", float64(n.AllocMemMB)/1024, float64(n.Info.MemoryMB)/1024), fmt.Sprintf("%dG free", n.Stats.DiskFreeGB), fmt.Sprint(n.Sandboxes), image, n.Info.Version})
				}
				table([]string{"name", "state", "vcpu", "memory", "disk", "sandboxes", "image", "version"}, rows)
			})
		},
	}
	stateCmd := func(use, short string, state api.NodeState) *cobra.Command {
		return &cobra.Command{
			Use:   use + " <worker>",
			Short: short,
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				c, err := mustClient()
				if err != nil {
					return err
				}
				n, err := c.UpdateNode(cmd.Context(), args[0], api.UpdateNodeRequest{State: &state})
				if err != nil {
					return err
				}
				return output(n, func() { success("%s is %s", bold(n.Name), n.State) })
			},
		}
	}
	var force bool
	rmCmd := &cobra.Command{
		Use:   "rm <worker>",
		Short: "Remove a worker from the control plane",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			if err := c.DeleteNode(cmd.Context(), args[0], force); err != nil {
				return err
			}
			return output(map[string]string{"deleted": args[0]}, func() { success("removed %s", args[0]) })
		},
	}
	rmCmd.Flags().BoolVar(&force, "force", false, "also forget its sandboxes")
	rebuildCmd := &cobra.Command{
		Use:   "rebuild-image <worker>",
		Short: "Rebuild the sandbox base image on a worker",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			if err := c.RebuildImage(cmd.Context(), args[0]); err != nil {
				return err
			}
			success("image rebuild started on %s (follow it with bat worker ls)", args[0])
			return nil
		},
	}
	var join worker.JoinOptions
	joinCmd := &cobra.Command{
		Use:   "join",
		Short: "Register this Linux server as a worker (run as root on the server)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if join.URL == "" || join.Token == "" {
				return errors.New("--url and --token are required; get them from 'bat worker add' or the dashboard")
			}
			join.Root = dataDir
			join.URL = normalizeURL(join.URL)
			return worker.Join(cmd.Context(), join)
		},
	}
	joinCmd.Flags().StringVar(&join.URL, "url", "", "URL of the båt server")
	joinCmd.Flags().StringVar(&join.Token, "token", "", "single-use join token")
	joinCmd.Flags().StringVar(&join.Name, "name", "", "worker name (defaults to the hostname)")
	joinCmd.Flags().StringVar(&join.Subnet, "subnet", "", "private IPv4 subnet for sandboxes (default "+worker.DefaultSubnet+")")
	joinCmd.Flags().BoolVar(&join.NoUnit, "no-systemd", false, "do not install and start the systemd service")
	runCmd := &cobra.Command{
		Use:   "run",
		Short: "Run the worker daemon in the foreground (systemd does this for you)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return worker.Run(cmd.Context(), dataDir)
		},
	}
	var purge, yes bool
	leaveCmd := &cobra.Command{
		Use:   "leave",
		Short: "Unregister this server, stop the service and delete its sandboxes",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !yes && !confirm("This deletes every sandbox on this server. Continue?") {
				return errors.New("aborted (pass --yes to skip the confirmation)")
			}
			return worker.Leave(cmd.Context(), dataDir, purge)
		},
	}
	leaveCmd.Flags().BoolVar(&purge, "purge", false, "also delete images and downloads in the data directory")
	leaveCmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	cmd.PersistentFlags().StringVar(&dataDir, "data", worker.DefaultDataDir, "worker data directory")
	cmd.AddCommand(addCmd, lsCmd, stateCmd("drain", "Stop placing new sandboxes on a worker", api.NodeDraining), stateCmd("resume", "Allow new sandboxes on a worker again", api.NodeOnline), rmCmd, rebuildCmd, joinCmd, runCmd, leaveCmd)
	return cmd
}

func readSecret(prompt string) (string, error) {
	if isTTY(os.Stdin) {
		fmt.Fprint(os.Stderr, prompt)
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		return strings.TrimSpace(string(b)), err
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func hasClaude() bool {
	_, err := exec.LookPath("claude")
	return err == nil
}

func configCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "config",
		GroupID: "admin",
		Short:   "Configure the credentials sandboxes receive",
	}
	var paste, setupToken bool
	claude := &cobra.Command{
		Use:     "claude [token]",
		Short:   "Sign sandboxes in to your Claude subscription",
		Long:    "Opens claude.ai in your browser so you can approve access with the account sandboxes should use, then asks for the code Claude shows you.\nThe server stores a one-year token and every sandbox gets it as CLAUDE_CODE_OAUTH_TOKEN, so Claude Code is signed in to your Pro/Max subscription by default.\nYou can also pass a token from 'claude setup-token' directly.",
		Example: "  bat config claude\n  bat config claude --paste\n  bat config claude sk-ant-oat01-…",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			token := ""
			switch {
			case len(args) == 1:
				token = args[0]
			case setupToken:
				if !hasClaude() {
					return errors.New("Claude Code is not installed on this machine; run 'bat config claude' without --setup-token")
				}
				info("running 'claude setup-token' (sign in with the account sandboxes should use)")
				if token, err = runSetupToken(); err != nil {
					return fmt.Errorf("%w; run it yourself and pass the token: bat config claude <token>", err)
				}
			case !paste:
				return claudeBrowserLogin(cmd.Context(), c)
			default:
				if token, err = readSecret("Paste the token from 'claude setup-token': "); err != nil {
					return err
				}
			}
			if err := c.SetClaudeToken(cmd.Context(), token); err != nil {
				return err
			}
			success("Claude token saved; running sandboxes are being updated")
			return nil
		},
	}
	claude.Flags().BoolVar(&paste, "paste", false, "paste a token from 'claude setup-token' instead of signing in through the browser")
	claude.Flags().BoolVar(&setupToken, "setup-token", false, "run 'claude setup-token' locally and upload the token it prints")
	var ident api.GitIdentity
	git := &cobra.Command{
		Use:   "git",
		Short: "Set the git author name and email used in sandboxes",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			if err := c.SetGitIdentity(cmd.Context(), ident); err != nil {
				return err
			}
			success("git identity saved")
			return nil
		},
	}
	git.Flags().StringVar(&ident.Name, "name", "", "author name")
	git.Flags().StringVar(&ident.Email, "email", "", "author email")
	var ghToken string
	var ghTokenStdin bool
	github := &cobra.Command{
		Use:   "github",
		Short: "Connect GitHub (opens the dashboard; the GitHub App is created in one click)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			integ, err := c.Integrations(cmd.Context())
			if err != nil {
				return err
			}
			if ghToken != "" || ghTokenStdin {
				token := ghToken
				if ghTokenStdin {
					if token, err = readSecret("GitHub personal access token: "); err != nil {
						return err
					}
				}
				g, err := c.SetGitHubToken(cmd.Context(), token)
				if err != nil {
					return err
				}
				success("sandboxes will use the token of %s", bold(g.Account))
				return nil
			}
			if integ.GitHub.Installed {
				success("GitHub connected (%s) as %s", integ.GitHub.Mode, bold(integ.GitHub.Account))
				return nil
			}
			url := c.URL + "/settings"
			fmt.Println(url)
			openBrowser(url)
			return nil
		},
	}
	github.Flags().StringVar(&ghToken, "token", "", "use a personal access token instead of a GitHub App")
	github.Flags().BoolVar(&ghTokenStdin, "token-stdin", false, "read a personal access token from stdin or a prompt")
	browser := &cobra.Command{
		Use:       "browser <on|off>",
		Short:     "Turn the pre-installed browser tool for Claude Code on or off",
		Long:      "When on, Claude Code in every sandbox gets a 'browser' MCP server (Playwright) that drives the Chrome window on the sandbox desktop, so it can click through sites and web apps like a user. Running sandboxes are updated right away.",
		Args:      cobra.ExactArgs(1),
		ValidArgs: []string{"on", "off"},
		RunE: func(cmd *cobra.Command, args []string) error {
			on := args[0] == "on"
			if !on && args[0] != "off" {
				return errors.New("use 'on' or 'off'")
			}
			c, err := mustClient()
			if err != nil {
				return err
			}
			if err := c.SetBrowser(cmd.Context(), on); err != nil {
				return err
			}
			success("browser use is %s; running sandboxes are being updated", args[0])
			return nil
		},
	}
	sandboxAccess := &cobra.Command{
		Use:       "sandbox-access <on|off>",
		Short:     "Let sandboxes use båt themselves (CLI, MCP server and skills)",
		Long:      "When on, every sandbox gets the bat CLI, the båt MCP server and the båt skills, with a token of its own. That token can only see and manage the sandboxes this sandbox created (and theirs), never your other sandboxes or settings. Turning it off revokes every sandbox token. Running sandboxes are updated right away.",
		Args:      cobra.ExactArgs(1),
		ValidArgs: []string{"on", "off"},
		RunE: func(cmd *cobra.Command, args []string) error {
			on := args[0] == "on"
			if !on && args[0] != "off" {
				return errors.New("use 'on' or 'off'")
			}
			c, err := mustClient()
			if err != nil {
				return err
			}
			if err := c.SetSandboxAccess(cmd.Context(), on); err != nil {
				return err
			}
			success("sandbox access is %s; running sandboxes are being updated", args[0])
			return nil
		},
	}
	desktop := &cobra.Command{
		Use:       "desktop <on|off>",
		Short:     "Turn the desktop control tool for Claude Code on or off",
		Long:      "When on, Claude Code in every sandbox gets a 'desktop' MCP server that sees the whole desktop and drives it with mouse and keyboard, so it can use any GUI application, not only the browser. Running sandboxes are updated right away.",
		Args:      cobra.ExactArgs(1),
		ValidArgs: []string{"on", "off"},
		RunE: func(cmd *cobra.Command, args []string) error {
			on := args[0] == "on"
			if !on && args[0] != "off" {
				return errors.New("use 'on' or 'off'")
			}
			c, err := mustClient()
			if err != nil {
				return err
			}
			if err := c.SetDesktop(cmd.Context(), on); err != nil {
				return err
			}
			success("desktop use is %s; running sandboxes are being updated", args[0])
			return nil
		},
	}
	cmd.AddCommand(claude, git, github, browser, desktop, sandboxAccess)
	return cmd
}

func envCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "env",
		GroupID: "admin",
		Short:   "Manage environment variables given to every sandbox",
	}
	ls := &cobra.Command{
		Use:  "ls",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			vars, err := c.ListEnv(cmd.Context())
			if err != nil {
				return err
			}
			return output(vars, func() {
				rows := [][]string{}
				for _, v := range vars {
					val := v.Value
					if v.Secret {
						val = dim("•••••• (secret)")
					}
					rows = append(rows, []string{bold(v.Key), val})
				}
				table([]string{"key", "value"}, rows)
			})
		},
	}
	var plain bool
	set := &cobra.Command{
		Use:     "set KEY=VALUE...",
		Example: "  bat env set OPENAI_API_KEY=sk-...\n  bat env set --plain NODE_ENV=development",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			vars, err := parseEnv(args)
			if err != nil {
				return err
			}
			if err := c.SetEnv(cmd.Context(), vars, !plain); err != nil {
				return err
			}
			success("saved %d variable(s)", len(vars))
			return nil
		},
	}
	set.Flags().BoolVar(&plain, "plain", false, "store as a non-secret (value visible in the dashboard)")
	rm := &cobra.Command{
		Use:  "rm KEY...",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			for _, k := range args {
				if err := c.DeleteEnv(cmd.Context(), k); err != nil {
					return err
				}
			}
			success("removed %d variable(s)", len(args))
			return nil
		},
	}
	cmd.AddCommand(ls, set, rm)
	return cmd
}

func claudeBrowserLogin(ctx context.Context, c *client.Client) error {
	start, err := c.StartClaudeLogin(ctx)
	if err != nil {
		return err
	}
	info("sign in with the Claude account sandboxes should use, then approve access")
	if openBrowser(start.URL) != nil || !isTTY(os.Stdout) {
		fmt.Printf("\n  %s\n\n", start.URL)
	} else {
		fmt.Printf("  %s\n\n", dim("If the browser did not open: "+start.URL))
	}
	code, err := readSecret("Paste the code Claude shows you: ")
	if err != nil {
		return err
	}
	if code == "" {
		return errors.New("no code entered")
	}
	integ, err := c.CompleteClaudeLogin(ctx, start.State, code)
	if err != nil {
		return err
	}
	who := ""
	if integ.Account != "" {
		who = " as " + bold(integ.Account)
	}
	success("Claude Code signed in%s; running sandboxes are being updated", who)
	return nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func dashboardLinkCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "dashboard-link",
		GroupID: "admin",
		Short:   "Print a one-time URL that signs a browser in to the dashboard",
		Long:    "Creates a single-use link, valid for one minute, that signs whichever browser opens it in to the dashboard with full account access. It needs no password: the token of an admin sandbox, or your own login, is the credential.",
		Example: "  bat dashboard-link",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			link, err := c.CreateLoginLink(cmd.Context())
			if err != nil {
				return err
			}
			return output(link, func() { fmt.Println(link.URL) })
		},
	}
}
