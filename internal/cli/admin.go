package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/client"
	"github.com/Askrike/ent/internal/version"
	"github.com/Askrike/ent/internal/worker"
)

func apiExec(script string) api.ExecRequest {
	return api.ExecRequest{Command: script, Timeout: 60}
}

func adminCommands() []*cobra.Command {
	return []*cobra.Command{loginCmd(), setupCmd(), dashboardLinkCmd(), logoutCmd(), tokensCmd(), statusCmd(), workerCmd(), usersCmd(), consoleCmd(), configCmd(), envCmd(), updateCmd(), versionCmd()}
}

func normalizeURL(u string) string {
	u = strings.TrimRight(strings.TrimSpace(u), "/")
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		u = "https://" + u
	}
	return u
}

func serverOrigin(u string) string {
	parsed, err := url.Parse(u)
	if err != nil || parsed.Host == "" {
		return u
	}
	return parsed.Scheme + "://" + parsed.Host
}

func loginCmd() *cobra.Command {
	var token string
	cmd := &cobra.Command{
		Use:     "login [url]",
		GroupID: "admin",
		Short:   "Log the CLI in to an ent server",
		Example: "  ent login ent.example.com\n  ent login https://ent.example.com --token ent_...",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, _ := client.LoadConfig()
			previous := cfg
			if len(args) == 1 {
				cfg.URL = normalizeURL(args[0])
			}
			if cfg.URL == "" {
				return errors.New("pass the URL of your ent server, e.g. ent login ent.example.com")
			}
			ctx := cmd.Context()
			var status api.Status
			err := client.Public(ctx, cfg.URL, http.MethodGet, "/api/v1/status", nil, &status)
			if origin := serverOrigin(cfg.URL); err != nil && origin != cfg.URL && client.Public(ctx, origin, http.MethodGet, "/api/v1/status", nil, &status) == nil {
				cfg.URL, err = origin, nil
			}
			if err != nil {
				return notAnEntServer(cfg.URL, err)
			}
			if status.SetupRequired {
				return fmt.Errorf("%s is not set up yet: open it in a browser, create the GitHub App and sign in first", cfg.URL)
			}
			if token == "" {
				host, _ := os.Hostname()
				var dc api.DeviceCode
				if err := client.Public(ctx, cfg.URL, http.MethodPost, "/api/v1/auth/device", map[string]string{"name": loginTokenNamePrefix + host}, &dc); err != nil {
					return err
				}
				fmt.Fprintf(os.Stderr, "\n%s Sign in with GitHub in your browser, then type the code %s there\n", bold("›"), bold(dc.UserCode))
				fmt.Fprintf(os.Stderr, "  %s\n  %s\n", dim("Browser didn't open? Go to"), cyan(dc.VerifyURL))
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
						if passingTrouble(err) {
							continue
						}
						return err
					}
					if poll.Status == "approved" {
						token = poll.Token
						break
					}
					if poll.Status == "expired" {
						return errors.New("the login code expired; run ent login again")
					}
				}
			}
			cfg.Token = token
			c, err := client.New(cfg)
			if err != nil {
				return err
			}
			if _, err := c.ListNodes(ctx); err != nil {
				return rejectedToken(cfg.URL, cmd.Flags().Changed("token"), err)
			}
			me, _ := c.Me(ctx)
			if replacesLoginToken(previous, cfg) {
				revokeLoginToken(ctx, previous)
			}
			if err := client.SaveConfig(cfg); err != nil {
				return err
			}
			if me.Login != "" {
				success("logged in to %s as %s", bold(cfg.URL), bold("@"+me.Login))
			} else {
				success("logged in to %s", bold(cfg.URL))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&token, "token", "", "use an API token instead of the browser flow")
	return cmd
}

func rejectedToken(address string, given bool, err error) error {
	var refusal *client.APIError
	if !given || !errors.As(err, &refusal) || refusal.Status != http.StatusUnauthorized {
		return err
	}
	return fmt.Errorf("%s does not accept this token: it may be mistyped, revoked or expired. Check it, or run ent login %s without --token to sign in with your browser", address, address)
}

func notAnEntServer(address string, err error) error {
	var unreachable *client.UnreachableError
	if errors.As(err, &unreachable) {
		return err
	}
	var refusal *client.APIError
	if errors.As(err, &refusal) && refusal.Status >= http.StatusInternalServerError {
		return fmt.Errorf("%s answered with an error (%s): it may be restarting, so try again in a minute", address, refusal.Message)
	}
	if errors.As(err, &refusal) && refusal.Status != http.StatusUnauthorized && refusal.Status != http.StatusForbidden {
		return fmt.Errorf("%s is not an ent server: check the address, it is the one your ent dashboard opens at", address)
	}
	return fmt.Errorf("could not reach %s: %w", address, err)
}

func logoutCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "logout",
		GroupID: "admin",
		Short:   "Sign the CLI out and revoke the token ent login made",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, _ := client.LoadConfig()
			if cfg.Token == "" {
				info("%s", notSignedInToLogOut(cfg.URL))
				return nil
			}
			kept := revokeLoginToken(cmd.Context(), cfg)
			cfg.Token = ""
			if err := client.SaveConfig(cfg); err != nil {
				return err
			}
			success("logged out")
			switch {
			case kept.ID != "":
				fmt.Fprintln(os.Stderr, dim(fmt.Sprintf("  the API token %q you logged in with still works: ent tokens revoke %s revokes it", kept.Name, kept.ID)))
			case kept.Prefix != "":
				fmt.Fprintln(os.Stderr, dim("  the limited API token you logged in with still works: revoke it in the dashboard's Settings, or with ent tokens revoke NAME from a full-access login"))
			}
			if os.Getenv("ENT_SANDBOX_TOKEN") != "" {
				fmt.Fprintln(os.Stderr, dim("  ent keeps working here with this sandbox's own access."))
			}
			return nil
		},
	}
}

func notSignedInToLogOut(server string) string {
	if server == "" {
		return "not signed in, so there is nothing to log out of"
	}
	return "not signed in to " + server + ", so there is nothing to log out of"
}

func replacesLoginToken(previous, next client.Config) bool {
	return previous.Token != "" && previous.Token != next.Token && serverOrigin(previous.URL) == serverOrigin(next.URL)
}

const loginTokenNamePrefix = "CLI on "

func revokeLoginToken(ctx context.Context, cfg client.Config) api.APIToken {
	if cfg.URL == "" || len(cfg.Token) < 10 {
		return api.APIToken{}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	c, err := client.New(cfg)
	if err != nil {
		return api.APIToken{}
	}
	tokens, err := c.ListAPITokens(ctx)
	var refusal *client.APIError
	if errors.As(err, &refusal) && refusal.Status == http.StatusForbidden {
		return api.APIToken{Prefix: cfg.Token[:10]}
	}
	if err != nil {
		return api.APIToken{}
	}
	for _, t := range tokens {
		if t.Prefix != cfg.Token[:10] {
			continue
		}
		if strings.HasPrefix(t.Name, loginTokenNamePrefix) {
			c.DeleteAPIToken(ctx, t.ID)
			return api.APIToken{}
		}
		return t
	}
	return api.APIToken{}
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
			limited := forbidden(err)
			if err != nil && !limited {
				return err
			}
			sbs, err := c.ListEverySandbox(ctx)
			if err != nil {
				return err
			}
			visible := len(sbs)
			if !jsonOutput && isTTY(os.Stdout) {
				if yours, err := c.ListSandboxes(ctx); err == nil {
					visible = len(yours)
				}
			}
			out := map[string]any{"server": st, "cli": version.Version, "workers": nodes, "integrations": integ, "sandboxes": len(sbs)}
			if limited {
				delete(out, "integrations")
			}
			return output(out, func() {
				fmt.Printf("%s %s %s\n\n", bold("ent"), c.URL, dim(versionLabel(st.Version)))
				if outdated(st.Version) {
					fmt.Printf("  %s cli          %s, server runs %s (ent update)\n", yellow("!"), versionLabel(version.Version), versionLabel(st.Version))
				} else {
					fmt.Printf("  %s cli          %s\n", green("✓"), versionLabel(version.Version))
				}
				online := 0
				var offline []string
				for _, n := range nodes {
					if n.Connected {
						online++
					} else {
						offline = append(offline, n.Name)
					}
				}
				switch {
				case online > 0 && len(offline) > 0:
					fmt.Printf("  %s workers      %d online of %d, offline: %s\n", yellow("!"), online, len(nodes), strings.Join(offline, ", "))
				default:
					fmt.Printf("  %s workers      %d online of %d\n", check(online > 0), online, len(nodes))
				}
				if roomiest, ok := roomiestWorker(nodes); ok {
					fmt.Printf("  %s\n", capacityLine(roomiest, nodes))
				}
				if limited {
					fmt.Printf("  %s token        limited permissions, so GitHub, Claude Code and ent access are not shown\n", dim("-"))
					fmt.Printf("  %s sandboxes    %s\n", check(true), sandboxCount(visible, len(sbs)))
					return
				}
				gh := "not connected (Settings → GitHub)"
				if integ.GitHub.Installed {
					gh = "app installed on " + integ.GitHub.Account
				} else if integ.GitHub.Configured {
					gh = "app created but not installed"
				}
				fmt.Printf("  %s github       %s\n", check(integ.GitHub.Installed), gh)
				cl := "not signed in (ent config claude)"
				if integ.Claude.Configured {
					cl = "signed in " + firstNonEmpty(integ.Claude.Label, integ.Claude.Account, integ.Claude.Hint)
					if integ.Claude.ExpiresAt != nil {
						cl += dim(" until " + integ.Claude.ExpiresAt.Local().Format("2 Jan 2006"))
					}
				}
				fmt.Printf("  %s claude code  %s\n", check(integ.Claude.Configured), cl)
				accessState := "off (ent config sandbox-access on)"
				if integ.SandboxAccess.Enabled {
					accessState = "on, sandboxes can create and manage their own sandboxes"
				}
				fmt.Printf("  %s ent access   %s\n", check(integ.SandboxAccess.Enabled), accessState)
				fmt.Printf("  %s sandboxes    %s\n", check(true), sandboxCount(visible, len(sbs)))
			})
		},
	}
}

func sandboxCount(yours, onServer int) string {
	if onServer > yours {
		return fmt.Sprintf("%d %s", yours, dim(fmt.Sprintf("(%d on the whole server)", onServer)))
	}
	return fmt.Sprint(onServer)
}

var semverWithoutV = regexp.MustCompile(`^[0-9]+\.[0-9]+`)

func forbidden(err error) bool {
	var refusal *client.APIError
	return errors.As(err, &refusal) && refusal.Status == http.StatusForbidden
}

func versionLabel(v string) string {
	if semverWithoutV.MatchString(v) {
		return "v" + v
	}
	return v
}

func versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			if jsonOutput {
				printJSON(map[string]string{"version": version.Version})
				return
			}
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
					fmt.Println(dim("No workers yet. Add one with ") + cyan("ent worker add"))
					return
				}
				onlyDefaultGroup := !slices.ContainsFunc(nodes, func(n api.Node) bool { return n.Group != "" && n.Group != api.DefaultGroup })
				rows := [][]string{}
				for _, n := range nodes {
					group := n.Group
					if onlyDefaultGroup {
						group = ""
					}
					image := string(n.Image.State)
					if n.Image.State == api.ImageBuilding {
						image = fmt.Sprintf("building %d%%", n.Image.Progress)
					}
					rows = append(rows, []string{bold(n.Name), group, stateColor(string(n.State)), fmt.Sprintf("%d/%d", n.AllocCPUs, n.Info.CPUs), fmt.Sprintf("%s/%sG", gb(n.AllocMemMB), gb(n.Info.MemoryMB)), fmt.Sprintf("%dG free", n.Stats.DiskFreeGB), fmt.Sprint(n.Sandboxes), image, n.Info.Version})
				}
				table(withoutEmptyColumns([]string{"name", "group", "state", "vcpu", "memory", "disk", "sandboxes", "image", "version"}, rows, "group"))
			})
		},
	}
	updateCmd := func(use, short string, update func(args []string) api.UpdateNodeRequest, done func(api.Node) string) *cobra.Command {
		return &cobra.Command{
			Use:               use,
			Short:             short,
			Args:              cobra.ExactArgs(strings.Count(use, "<")),
			ValidArgsFunction: completeWorkerThenGroup,
			RunE: func(cmd *cobra.Command, args []string) error {
				c, err := mustClient()
				if err != nil {
					return err
				}
				n, err := c.UpdateNode(cmd.Context(), args[0], update(args))
				if err != nil {
					return err
				}
				return output(n, func() { success("%s", done(n)) })
			},
		}
	}
	stateCmd := func(verb, short string, state api.NodeState) *cobra.Command {
		return updateCmd(verb+" <worker>", short, func([]string) api.UpdateNodeRequest { return api.UpdateNodeRequest{State: &state} },
			func(n api.Node) string { return fmt.Sprintf("%s is %s", bold(n.Name), n.State) })
	}
	groupCmd := updateCmd("group <worker> <group>", "Put a worker in a group that sandboxes can ask for",
		func(args []string) api.UpdateNodeRequest { return api.UpdateNodeRequest{Group: &args[1]} },
		func(n api.Node) string { return fmt.Sprintf("%s is in group %s", bold(n.Name), bold(n.Group)) })
	var force bool
	rmCmd := &cobra.Command{
		Use:               "rm <worker>",
		ValidArgsFunction: completeWorker,
		Short:             "Remove a worker from the control plane",
		Args:              cobra.ExactArgs(1),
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
		Use:               "rebuild-image <worker>",
		ValidArgsFunction: completeWorker,
		Short:             "Rebuild the sandbox base image on a worker",
		Args:              cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			if err := c.RebuildImage(cmd.Context(), args[0]); err != nil {
				return err
			}
			return output(map[string]string{"rebuilding": args[0]}, func() {
				success("image rebuild started on %s (follow it with ent worker ls)", args[0])
			})
		},
	}
	var join worker.JoinOptions
	joinCmd := &cobra.Command{
		Use:   "join",
		Short: "Register this Linux server as a worker (as root)",
		Long:  "Register this Linux server as a worker (run as root on the server).",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			token, err := joinToken(join.Token, os.Stdin)
			if err != nil {
				return err
			}
			if join.URL == "" || token == "" {
				return errors.New("--url and a join token are required; get them from 'ent worker add' or the dashboard and pass the token in ENT_JOIN_TOKEN")
			}
			join.Token = token
			join.Root = dataDir
			join.URL = normalizeURL(join.URL)
			if err := worker.CheckControlPlaneURL(join.URL, join.InsecureHTTP); err != nil {
				return err
			}
			return worker.Join(cmd.Context(), join)
		},
	}
	joinCmd.Flags().StringVar(&join.URL, "url", "", "URL of the ent server")
	joinCmd.Flags().StringVar(&join.Token, "token", "", "single-use join token; prefer the ENT_JOIN_TOKEN environment variable, or pass - to read it from stdin")
	joinCmd.Flags().BoolVar(&join.InsecureHTTP, "insecure-http", false, "allow a plain http:// server URL that is not on this machine (sends the worker token unencrypted)")
	joinCmd.Flags().StringVar(&join.Name, "name", "", "worker name (defaults to the hostname)")
	joinCmd.Flags().StringVar(&join.Group, "group", "", "worker group; without it the worker joins the "+api.DefaultGroup+" group")
	joinCmd.Flags().StringVar(&join.Subnet, "subnet", "", "private IPv4 subnet for sandboxes (default "+worker.DefaultSubnet+")")
	joinCmd.Flags().BoolVar(&join.NoUnit, "no-systemd", false, "do not install and start the systemd service")
	runCmd := &cobra.Command{
		Use:   "run",
		Short: "Run the worker in the foreground (systemd does this for you)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return worker.Run(cmd.Context(), dataDir)
		},
	}
	installUnitCmd := &cobra.Command{
		Use:   "install-unit",
		Short: "Install or refresh the ent-worker service (as root)",
		Long:  "Write or update the hardened ent-worker systemd service and restart it (run as root on the server).",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return worker.InstallUnit(dataDir)
		},
	}
	var updateSum string
	installUpdateCmd := &cobra.Command{
		Use:    "install-update",
		Short:  "Install the worker build that the worker downloaded from the control plane and restart the service, restoring the old build if the new one does not stay up",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return worker.InstallUpdate(dataDir, updateSum)
		},
	}
	installUpdateCmd.Flags().StringVar(&updateSum, "sha256", "", "sha256 of the downloaded build, as the worker checked it")
	writeUnitsCmd := &cobra.Command{
		Use:   "write-units <dir>",
		Short: "Write the worker's systemd units into a directory, as for NixOS",
		Long:  "Write the ent-worker service and the sandbox slice into a directory, for systems that manage their own units such as NixOS.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return worker.WriteUnits(dataDir, args[0])
		},
	}
	var purge, yes bool
	leaveCmd := &cobra.Command{
		Use:   "leave",
		Short: "Unregister this server and delete its sandboxes",
		Long:  "Unregister this server, stop the service and delete its sandboxes.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := confirm(yes, "This deletes every sandbox on this server. Continue?"); err != nil {
				return err
			}
			return worker.Leave(cmd.Context(), dataDir, purge)
		},
	}
	leaveCmd.Flags().BoolVar(&purge, "purge", false, "also delete images and downloads in the data directory")
	leaveCmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	cmd.PersistentFlags().StringVar(&dataDir, "data", worker.DefaultDataDir, "worker data directory")
	cmd.AddCommand(addCmd, lsCmd, stateCmd("drain", "Stop placing sandboxes on a worker; they move off as they start", api.NodeDraining), stateCmd("resume", "Allow new sandboxes on a worker again", api.NodeOnline), groupCmd, reserveCmd(), rmCmd, rebuildCmd, joinCmd, runCmd, installUnitCmd, installUpdateCmd, writeUnitsCmd, leaveCmd)
	return cmd
}

func joinToken(flag string, stdin io.Reader) (string, error) {
	if flag == "-" {
		line, err := bufio.NewReader(stdin).ReadString('\n')
		if err != nil && line == "" {
			return "", fmt.Errorf("read the join token from stdin: %w", err)
		}
		return strings.TrimSpace(line), nil
	}
	if flag != "" {
		return strings.TrimSpace(flag), nil
	}
	return strings.TrimSpace(os.Getenv("ENT_JOIN_TOKEN")), nil
}

func envToSet(args []string, read func(prompt string) (string, error)) (map[string]string, error) {
	if len(args) != 1 || strings.Contains(args[0], "=") {
		return parseEnv(args)
	}
	value, err := read(fmt.Sprintf("Value for %s (not shown): ", args[0]))
	if errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("no value for %[1]s: type it, pipe it in, or give %[1]s=VALUE", args[0])
	}
	if err != nil {
		return nil, fmt.Errorf("read the value of %s: %w", args[0], err)
	}
	if value == "" {
		return nil, fmt.Errorf("the value was empty, so %[1]s was not saved: type or paste it, or give %[1]s= to save an empty value", args[0])
	}
	return map[string]string{args[0]: value}, nil
}

func readSecret(prompt string) (string, error) {
	if isTTY(os.Stdin) {
		fmt.Fprint(os.Stderr, prompt)
		fd := int(os.Stdin.Fd())
		before, _ := term.GetState(fd)
		typed, err := readInterruptibly(func() (string, error) {
			b, err := term.ReadPassword(fd)
			return string(b), err
		})
		if errors.Is(err, context.Canceled) {
			if before != nil {
				term.Restore(fd, before)
			}
			fmt.Fprintln(os.Stderr, dim("nothing changed"))
			return "", err
		}
		fmt.Fprintln(os.Stderr)
		return strings.TrimSpace(typed), err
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
	claude := claudeConfigCmd()
	var ident api.GitIdentity
	git := &cobra.Command{
		Use:   "git",
		Short: "Set the git author name and email used in sandboxes",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("name") && !cmd.Flags().Changed("email") {
				return errors.New("pass --name, --email or both")
			}
			c, err := mustClient()
			if err != nil {
				return err
			}
			integ, err := c.Integrations(cmd.Context())
			if err != nil {
				return err
			}
			merged := integ.Git
			if cmd.Flags().Changed("name") {
				merged.Name = ident.Name
			}
			if cmd.Flags().Changed("email") {
				merged.Email = ident.Email
			}
			if err := c.SetGitIdentity(cmd.Context(), merged); err != nil {
				return err
			}
			return output(merged, func() { success("sandboxes commit as %s <%s>", merged.Name, merged.Email) })
		},
	}
	git.Flags().StringVar(&ident.Name, "name", "", "author name")
	git.Flags().StringVar(&ident.Email, "email", "", "author email")
	var ghToken string
	var ghTokenStdin bool
	github := &cobra.Command{
		Use:   "github",
		Short: "Connect GitHub in the dashboard, in one click",
		Long:  "Connect GitHub: this opens the dashboard, where the GitHub App is created in one click.",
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
	sandboxAccess := toggleCmd("sandbox-access", "Let sandboxes use ent themselves (CLI, MCP server and skills)", "When on, every sandbox gets the ent CLI, the ent MCP server and the ent skills, with a token of its own. That token can only see and manage the sandboxes this sandbox created (and theirs), never your other sandboxes or settings. Turning it off revokes every sandbox token. Running sandboxes are updated right away.", "sandbox access", (*client.Client).SetSandboxAccess)
	cmd.AddCommand(claude, git, github, sandboxAccess)
	return cmd
}

func toggleCmd(name, short, long, what string, set func(*client.Client, context.Context, bool) error) *cobra.Command {
	return &cobra.Command{
		Use:       name + " <on|off>",
		Short:     short,
		Long:      long,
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
			if err := set(c, cmd.Context(), on); err != nil {
				return err
			}
			return output(map[string]bool{"enabled": on}, func() {
				success("%s is %s; running sandboxes are being updated", what, args[0])
			})
		},
	}
}

func envCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "env",
		GroupID: "admin",
		Short:   "Manage environment variables given to every sandbox",
	}
	ls := &cobra.Command{
		Use:     "ls",
		Aliases: []string{"list"},
		Short:   "List the variables every sandbox gets",
		Args:    cobra.NoArgs,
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
				if len(vars) == 0 {
					fmt.Println(dim("No variables yet. Add one with ") + cyan("ent env set KEY=VALUE"))
					return
				}
				rows := [][]string{}
				for _, v := range vars {
					val := v.Value
					if v.Secret {
						val = dim("•••••• (secret)")
					}
					rows = append(rows, []string{bold(v.Key), val})
				}
				wholeValuesTable([]string{"key", "value"}, rows)
			})
		},
	}
	var plain bool
	set := &cobra.Command{
		Use:     "set KEY[=VALUE]...",
		Short:   "Add or change variables (secret unless --plain)",
		Long:    "Add or change variables (secret unless --plain). Give only KEY to type the value without echo, or pipe it in, so it stays out of your shell history.",
		Example: "  ent env set OPENAI_API_KEY\n  ent env set OPENAI_API_KEY=sk-...\n  ent env set --plain NODE_ENV=development",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			vars, err := envToSet(args, readSecret)
			if err != nil {
				return err
			}
			if err := c.SetEnv(cmd.Context(), vars, !plain); err != nil {
				return err
			}
			keys := slices.Sorted(maps.Keys(vars))
			return output(map[string][]string{"saved": keys}, func() {
				success("saved %s", strings.Join(keys, ", "))
				fmt.Println(dim(envReachesRunningSandboxes))
			})
		},
	}
	set.Flags().BoolVar(&plain, "plain", false, "store as a non-secret (value visible in the dashboard)")
	rm := &cobra.Command{
		Use:     "rm KEY...",
		Aliases: []string{"unset"},
		Short:   "Remove variables",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			vars, err := c.ListEnv(cmd.Context())
			if err != nil {
				return err
			}
			set := map[string]bool{}
			for _, v := range vars {
				set[v.Key] = true
			}
			removed, missing := []string{}, []string{}
			for _, k := range args {
				if !set[k] {
					missing = append(missing, k)
					continue
				}
				if err := c.DeleteEnv(cmd.Context(), k); err != nil {
					return err
				}
				removed = append(removed, k)
			}
			if len(removed) > 0 {
				if err := output(map[string][]string{"removed": removed}, func() {
					success("removed %s", strings.Join(removed, ", "))
					fmt.Println(dim(envReachesRunningSandboxes))
				}); err != nil {
					return err
				}
			}
			if len(missing) > 0 {
				return notSetError(missing)
			}
			return nil
		},
	}
	cmd.AddCommand(ls, set, rm)
	return cmd
}

func notSetError(keys []string) error {
	verb := "is"
	if len(keys) > 1 {
		verb = "are"
	}
	return fmt.Errorf("%s %s not set, so nothing to remove: ent env ls lists the variables you have", strings.Join(keys, ", "), verb)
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
		Example: "  ent dashboard-link",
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

func capacityLine(roomiest api.Node, nodes []api.Node) string {
	free := max(roomiest.FreeMemoryMB(), 0)
	line := fmt.Sprintf("%s memory free on %s", gb(free)+" GB", roomiest.Name)
	smallest := api.Sizes[0]
	if free < smallest.MemoryMB {
		return fmt.Sprintf("%s capacity     %s (a %s sandbox needs %s)", check(false), line, smallest.Name, gb(smallest.MemoryMB)+" GB")
	}
	var shortfalls []string
	for _, n := range nodes {
		if !n.Connected || !n.Schedulable {
			continue
		}
		shortfall := n.Shortfall(smallest)
		if shortfall == "" {
			return fmt.Sprintf("%s capacity     %s", check(true), line)
		}
		shortfalls = append(shortfalls, shortfall)
	}
	return fmt.Sprintf("%s capacity     no worker has room for a %s sandbox: %s", yellow("!"), smallest.Name, strings.Join(shortfalls, "; "))
}

func roomiestWorker(nodes []api.Node) (api.Node, bool) {
	var best api.Node
	found := false
	for _, n := range nodes {
		if !n.Connected || !n.Schedulable {
			continue
		}
		if !found || n.FreeMemoryMB() > best.FreeMemoryMB() {
			best, found = n, true
		}
	}
	return best, found
}

func check(ok bool) string {
	if ok {
		return green("✓")
	}
	return yellow("○")
}

const envReachesRunningSandboxes = "  Running sandboxes get the change within seconds, in new terminals and Claude sessions."

func passingTrouble(err error) bool {
	var unreachable *client.UnreachableError
	var apiErr *client.APIError
	if errors.As(err, &unreachable) {
		return true
	}
	return errors.As(err, &apiErr) && (apiErr.Status == http.StatusBadGateway || apiErr.Status == http.StatusServiceUnavailable || apiErr.Status == http.StatusGatewayTimeout)
}
