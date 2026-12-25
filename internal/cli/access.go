package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/client"
	"github.com/Askrike/ent/internal/desktop"
	"github.com/Askrike/ent/internal/resume"
	"github.com/Askrike/ent/internal/tunnel"
)

func accessCommands() []*cobra.Command {
	return []*cobra.Command{sshCmd(), execCmd(), claudeCmd(), sessionsCmd(), routineCmd(), pushCmd(), pullCmd(), hostCmd(), unhostCmd(), forwardCmd(), desktopCmd(), openCmd(), sshConfigCmd(), signinCmd()}
}

func runRemote(ctx context.Context, c *client.Client, sandbox string, ex agentproto.Exec, interactive bool) (int, error) {
	stdinTTY := isTTY(os.Stdin)
	onTerminal := interactive && stdinTTY && isTTY(os.Stdout)
	resize := make(chan agentproto.Resize, 1)
	var notice *linkNotice
	var watch func(up bool)
	if onTerminal {
		notice = &linkNotice{sandbox: sandbox, resize: resize}
		watch = notice.changed
		defer notice.stop()
	}
	conn, err := c.ConnectWatching(ctx, sandbox, watch)
	if err != nil {
		return -1, err
	}
	var stdin *leaveWhileDown
	defer func() {
		if stdin == nil || !stdin.left.Load() {
			conn.Close()
		}
	}()
	restore := func() {}
	eio := agentproto.ExecIO{Stdout: os.Stdout, Stderr: os.Stderr}
	if onTerminal {
		ex.TTY = true
		ex.Term = os.Getenv("TERM")
		if ex.Term == "" {
			ex.Term = "xterm-256color"
		}
		if cols, rows, err := term.GetSize(int(os.Stdout.Fd())); err == nil {
			ex.Rows, ex.Cols = rows, cols
		}
		state, err := term.MakeRaw(int(os.Stdin.Fd()))
		if err == nil {
			restore = func() { term.Restore(int(os.Stdin.Fd()), state) }
			defer restore()
		}
		winch, stopWatching := watchTerminalResize()
		defer stopWatching()
		go func() {
			for range winch {
				if cols, rows, err := term.GetSize(int(os.Stdout.Fd())); err == nil {
					select {
					case resize <- agentproto.Resize{Rows: rows, Cols: cols}:
					default:
					}
				}
			}
		}()
		eio.Resize = resize
		stdin = &leaveWhileDown{r: os.Stdin, notice: notice, leave: func() { go conn.Close() }}
		eio.Stdin = stdin
	} else if !stdinTTY {
		eio.Stdin = os.Stdin
	}
	go func() {
		<-ctx.Done()
		conn.Close()
	}()
	code, err := agentproto.RunExec(conn, ex, eio)
	if stdin != nil && stdin.left.Load() {
		restore()
		leaveRemoteScreen()
		info("left while the connection to %s was down; what runs there keeps running", sandbox)
		return interruptedExitCode, errLeftWhileDown
	}
	return code, err
}

var errLeftWhileDown = errors.New("left while the connection was down")

const maxReattaches = 5

func runReattaching(ctx context.Context, c *client.Client, sandbox string, first, reattach agentproto.Exec) (int, error) {
	code, err := runRemote(ctx, c, sandbox, first, true)
	for attempt := 0; attempt < maxReattaches && streamLost(err) && ctx.Err() == nil; attempt++ {
		info("the connection to %s was replaced, reattaching", sandbox)
		code, err = runRemote(ctx, c, sandbox, reattach, true)
	}
	return code, err
}

func streamLost(err error) bool {
	return err != nil && (errors.Is(err, resume.ErrExpired) || strings.Contains(err.Error(), resume.ErrExpired.Error()))
}

func exitWith(code int, err error) error {
	if err != nil {
		return err
	}
	if code != 0 {
		return exitError(code)
	}
	return nil
}

func sshCmd() *cobra.Command {
	var stdio, root bool
	cmd := &cobra.Command{
		Use:               "ssh [sandbox] [command...]",
		Aliases:           []string{"shell"},
		SuggestFor:        []string{"sh", "console"},
		GroupID:           "access",
		Short:             "Open a shell in a sandbox",
		Example:           "  ent ssh\n  ent ssh mossy-oak\n  ent ssh mossy-oak htop\n  ent ssh-config mossy-oak >> ~/.ssh/config   # once, installs your key\n  ssh ent-mossy-oak",
		Args:              cobra.ArbitraryArgs,
		ValidArgsFunction: completeSandboxThenFiles,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			if len(args) == 0 {
				sb, err := resolveSandbox(cmd.Context(), c, "")
				if err != nil {
					return withSandboxHint(err, "pass the sandbox name")
				}
				args = []string{sb.Name}
			}
			if stdio {
				return stdioTunnel(cmd.Context(), c, args[0], 22)
			}
			ex := agentproto.Exec{Cwd: ""}
			if root {
				ex.User = "root"
			}
			if len(args) > 1 {
				ex.Shell = strings.Join(args[1:], " ")
			}
			if err := waitWhileBooting(cmd.Context(), c, args[0]); err != nil {
				return err
			}
			return exitWith(runRemote(cmd.Context(), c, args[0], ex, true))
		},
	}
	cmd.Flags().BoolVar(&stdio, "stdio", false, "proxy the sandbox's SSH port over stdin/stdout (for ssh ProxyCommand, VS Code, Cursor)")
	cmd.Flags().BoolVar(&root, "root", false, "open the shell as root")
	return cmd
}

func stdioTunnel(ctx context.Context, c *client.Client, sandbox string, port int) error {
	conn, err := c.Connect(ctx, sandbox)
	if err != nil {
		return err
	}
	ac, _, err := agentproto.Handshake(conn, agentproto.Request{Op: agentproto.OpTCP, Port: port})
	if err != nil {
		conn.Close()
		return err
	}
	tunnel.Pipe(ac, stdioConn{})
	return nil
}

type stdioConn struct{}

func (stdioConn) Read(p []byte) (int, error)  { return os.Stdin.Read(p) }
func (stdioConn) Write(p []byte) (int, error) { return os.Stdout.Write(p) }
func (stdioConn) Close() error                { return os.Stdout.Close() }

func execCmd() *cobra.Command {
	var cwd string
	var env []string
	var tty, root bool
	cmd := &cobra.Command{
		Use:        "exec [sandbox] -- <command...>",
		Aliases:    []string{"x"},
		SuggestFor: []string{"run", "cmd"},
		GroupID:    "access",
		Short:      "Run a command in a sandbox and stream its output",
		Example:    "  ent exec -- npm test\n  ent exec mossy-oak -- npm test\n  ent exec mossy-oak -- 'npm test && npm run build'\n  ent exec mossy-oak -- bash -lc 'echo $HOME'\n  ent exec mossy-oak --cwd web -- git status\n  ent exec mossy-oak -- sh -c 'nohup npm start >log 2>&1 &'   # returns at once\n  echo hi | ent exec mossy-oak -- cat",
		Args: func(cmd *cobra.Command, args []string) error {
			if cmd.ArgsLenAtDash() == 0 {
				return cobra.MinimumNArgs(1)(cmd, args)
			}
			return cobra.MinimumNArgs(2)(cmd, args)
		},
		ValidArgsFunction: completeSandboxThenFiles,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			if cmd.ArgsLenAtDash() == 0 {
				sb, err := resolveSandbox(cmd.Context(), c, "")
				if err != nil {
					return withSandboxHint(err, "pass the sandbox name before --")
				}
				args = append([]string{sb.Name}, args...)
			}
			envMap, err := parseEnv(env)
			if err != nil {
				return err
			}
			ex := agentproto.Exec{Shell: commandLine(args[1:]), Cwd: cwd, Env: envMap}
			if root {
				ex.User = "root"
			}
			if err := waitWhileBooting(cmd.Context(), c, args[0]); err != nil {
				return err
			}
			return exitWith(runRemote(cmd.Context(), c, args[0], ex, tty))
		},
	}
	cmd.Flags().StringVar(&cwd, "cwd", "", "working directory (relative paths are relative to /home/user)")
	cmd.Flags().StringArrayVarP(&env, "env", "e", nil, "extra environment variable KEY=VALUE")
	cmd.Flags().BoolVarP(&tty, "tty", "t", false, "allocate a terminal")
	cmd.Flags().BoolVar(&root, "root", false, "run as root")
	return cmd
}

func booting(state api.SandboxState) bool {
	return state == api.SandboxPending || state == api.SandboxCreating || state == api.SandboxStarting
}

func waitWhileBooting(ctx context.Context, c *client.Client, sandbox string) error {
	sb, err := c.GetSandbox(ctx, sandbox)
	if err != nil {
		return nil
	}
	if sb.State == api.SandboxStopping {
		info("waiting for %s to finish stopping, in case it is restarting…", bold(sb.Name))
		if sb, err = waitWhile(ctx, c, sb, func(state api.SandboxState) bool { return state == api.SandboxStopping }); err != nil {
			return err
		}
	}
	if !booting(sb.State) {
		return nil
	}
	info("waiting for %s to finish starting…", bold(sb.Name))
	_, err = waitWhile(ctx, c, sb, booting)
	return err
}

func waitWhile(ctx context.Context, c *client.Client, sb api.Sandbox, pending func(api.SandboxState) bool) (api.Sandbox, error) {
	var err error
	for pending(sb.State) {
		select {
		case <-ctx.Done():
			return sb, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
		if sb, err = c.GetSandbox(ctx, sb.ID); err != nil {
			return sb, err
		}
	}
	return sb, nil
}

func shellQuote(v string) string {
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

func hostCmd() *cobra.Command {
	var public, tcp bool
	cmd := &cobra.Command{
		Use:        "host <sandbox> [port]",
		Aliases:    []string{"expose"},
		SuggestFor: []string{"ports", "port", "preview", "url"},
		GroupID:    "access",
		Short:      "Get an HTTPS URL for a port in a sandbox",
		Long: "Prints an HTTPS URL for a port in a sandbox. Without a port it lists the ports that something listens on " +
			"inside the sandbox and, in a terminal, lets you pick one.",
		Example:           "  ent host mossy-oak 3000\n  ent host mossy-oak 8080 --public\n  ent host mossy-oak 25565 --tcp   # public host:port for a game server or database\n  ent host mossy-oak",
		Args:              cobra.RangeArgs(1, 2),
		ValidArgsFunction: completeSandbox,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			sandbox, portArg := args[0], ""
			if len(args) == 2 {
				portArg = args[1]
			} else if _, err := strconv.Atoi(args[0]); err == nil {
				portArg = args[0]
				if sandbox, err = defaultSandbox(cmd, nil); err != nil {
					return err
				}
			}
			if portArg == "" {
				return hostListening(cmd, c, sandbox, public)
			}
			port, err := parsePort(portArg)
			if err != nil {
				return err
			}
			if tcp {
				return hostTCPAndPrint(cmd, c, sandbox, port, public)
			}
			return hostAndPrint(cmd, c, sandbox, port, public)
		},
	}
	cmd.Flags().BoolVar(&public, "public", false, "make the URL reachable by anyone, without a token")
	cmd.Flags().BoolVar(&tcp, "tcp", false, "print a public host:port address for raw TCP instead, for services that do not speak HTTP; anyone with it can connect")
	return cmd
}

func hostAndPrint(cmd *cobra.Command, c *client.Client, sandbox string, port int, public bool) error {
	wasPublic := !public && hostedPublicly(cmd, c, sandbox, port)
	p, err := c.HostPort(cmd.Context(), sandbox, port, public)
	if err != nil {
		return err
	}
	return output(p, func() {
		vis := "private link, valid 7 days"
		if public {
			vis = "public"
		}
		fmt.Println(p.URL)
		fmt.Fprintln(os.Stderr, dim("› "+vis))
		if wasPublic {
			fmt.Fprintln(os.Stderr, yellow(fmt.Sprintf("› port %d was public and is private now, so its plain URL no longer opens for others; ent host %s %d --public opens it again", port, sandbox, port)))
		}
		warnAboutListener(cmd, c, sandbox, port, "link")
	})
}

func hostTCPAndPrint(cmd *cobra.Command, c *client.Client, sandbox string, port int, public bool) error {
	p, err := c.Share(cmd.Context(), sandbox, api.HostPortRequest{Port: port, Public: public, TCP: true})
	if err != nil {
		return err
	}
	return output(p, func() {
		fmt.Println(p.TCPAddress)
		fmt.Fprintln(os.Stderr, dim(fmt.Sprintf("› public TCP: anyone with this address reaches port %d, so protect the service itself", port)))
		warnAboutListener(cmd, c, sandbox, port, "address")
	})
}

func hostedPublicly(cmd *cobra.Command, c *client.Client, sandbox string, port int) bool {
	sb, err := c.GetSandbox(cmd.Context(), sandbox)
	if err != nil {
		return false
	}
	for _, p := range sb.Ports {
		if p.Port == port {
			return p.Public
		}
	}
	return false
}

func warnAboutListener(cmd *cobra.Command, c *client.Client, sandbox string, port int, what string) {
	listening, err := c.ListeningPorts(cmd.Context(), sandbox)
	if err != nil {
		return
	}
	if api.ServesHomeFolder(listening, port) {
		fmt.Fprintln(os.Stderr, yellow(homeFolderWarning))
		return
	}
	for _, p := range listening {
		if p.Port == port {
			return
		}
	}
	fmt.Fprintln(os.Stderr, dim(fmt.Sprintf("› nothing listens on port %d yet; the %s works once a server does", port, what)))
}

const homeFolderWarning = "› this server shares your home folder, including ~/.claude with your Claude login; serve a project folder instead, for example python3 -m http.server -d dist"

func listeningLabel(p api.ListeningPort) string {
	label := strconv.Itoa(p.Port)
	if p.Process != "" {
		label += "  " + p.Process
	}
	if p.ServesHome {
		label += "  " + yellow("serves your home folder")
	}
	return label
}

func hostListening(cmd *cobra.Command, c *client.Client, sandbox string, public bool) error {
	listening, err := c.ListeningPorts(cmd.Context(), sandbox)
	if err != nil {
		return err
	}
	if wantJSON() {
		printJSON(listening)
		return nil
	}
	if len(listening) == 0 {
		return fmt.Errorf("nothing is listening in %s yet: start a server there, then run ent host %s <port>", sandbox, sandbox)
	}
	if !isTTY(os.Stdin) || !isTTY(os.Stderr) {
		rows := make([][]string, len(listening))
		for i, p := range listening {
			rows[i] = []string{strconv.Itoa(p.Port), p.Process, p.Address}
		}
		table([]string{"PORT", "PROCESS", "ADDRESS"}, rows)
		return nil
	}
	items := make([]string, len(listening))
	for i, p := range listening {
		items[i] = listeningLabel(p)
	}
	i, err := pick("Host which port of "+sandbox+"?", items, 0)
	if err != nil {
		return err
	}
	return hostAndPrint(cmd, c, sandbox, listening[i].Port, public)
}

func unhostCmd() *cobra.Command {
	return &cobra.Command{
		Use:               "unhost <sandbox> <port>",
		GroupID:           "access",
		Short:             "Stop publishing a port",
		Args:              cobra.ExactArgs(2),
		ValidArgsFunction: completeSandbox,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			port, err := parsePort(args[1])
			if err != nil {
				return err
			}
			wasHosted := true
			if sb, err := c.GetSandbox(cmd.Context(), args[0]); err == nil {
				wasHosted = slices.ContainsFunc(sb.Ports, func(p api.Port) bool { return p.Port == port })
			}
			if err := c.UnhostPort(cmd.Context(), args[0], port); err != nil {
				return err
			}
			return output(map[string]int{"unhosted": port}, func() {
				if wasHosted {
					success("port %d is no longer published", port)
				} else {
					fmt.Fprintln(os.Stderr, dim(fmt.Sprintf("› port %d was not published", port)))
				}
			})
		},
	}
}

func forwardCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:               "forward <sandbox> <port>[:<local-port>]",
		Aliases:           []string{"port-forward"},
		GroupID:           "access",
		Short:             "Forward a sandbox port to localhost",
		Example:           "  ent forward mossy-oak 3000\n  ent forward mossy-oak 5432:15432\n  ent forward mossy-oak 5901   # then point a VNC viewer at localhost:5901",
		Args:              cobra.ExactArgs(2),
		ValidArgsFunction: completeSandbox,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			remoteStr, localStr, ok := strings.Cut(args[1], ":")
			if !ok {
				localStr = remoteStr
			}
			remote, err := parsePort(remoteStr)
			if err != nil {
				return err
			}
			if local, err := strconv.Atoi(localStr); err != nil || local < 0 || local > 65535 {
				return fmt.Errorf("local port %q is not a port number: use a number from 1 to 65535, or 0 for any free one", localStr)
			}
			if _, err := c.GetSandbox(cmd.Context(), args[0]); err != nil {
				return err
			}
			ln, err := net.Listen("tcp", "127.0.0.1:"+localStr)
			if errors.Is(err, syscall.EADDRINUSE) {
				return fmt.Errorf("localhost:%s is already in use on this computer: pick another local port, or let ent pick a free one with ent forward %s %d:0", localStr, args[0], remote)
			}
			if err != nil {
				return err
			}
			defer ln.Close()
			go func() {
				<-cmd.Context().Done()
				ln.Close()
			}()
			fmt.Fprintf(os.Stderr, "%s forwarding %s → %s:%d %s\n", green("✓"), cyan("localhost:"+strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)), args[0], remote, dim("(ctrl-c to stop)"))
			for {
				lc, err := ln.Accept()
				if err != nil {
					if cmd.Context().Err() != nil {
						return nil
					}
					return err
				}
				go func() {
					conn, err := c.Connect(cmd.Context(), args[0])
					if err != nil {
						fmt.Fprintln(os.Stderr, red("error: ")+err.Error())
						lc.Close()
						return
					}
					ac, _, err := agentproto.Handshake(conn, agentproto.Request{Op: agentproto.OpTCP, Port: remote})
					if err != nil {
						fmt.Fprintln(os.Stderr, red("error: ")+err.Error())
						conn.Close()
						lc.Close()
						return
					}
					tunnel.Pipe(lc, ac)
				}()
			}
		},
	}
	return cmd
}

func desktopCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:               "desktop <sandbox>",
		Aliases:           []string{"browser"},
		GroupID:           "access",
		Short:             "Open a sandbox's desktop in your browser, or control it",
		Long:              "Without a subcommand, opens the sandbox's desktop (XFCE + Chrome) in your browser.\nThe subcommands screenshot, click, type, key, scroll, drag, launch, windows and focus drive any GUI application on that desktop.",
		Example:           "  ent desktop mossy-oak\n  ent desktop launch mossy-oak zed\n  ent desktop screenshot mossy-oak -o shot.png\n  ent desktop click mossy-oak 960 540\n  ent desktop type mossy-oak 'hello'\n  ent desktop key mossy-oak ctrl+s",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeSandbox,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			sb, err := c.GetSandbox(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			url := c.URL + "/sandboxes/" + sb.ID + "?tab=desktop"
			return output(map[string]string{"url": url}, func() {
				fmt.Println(url)
				openBrowser(url)
			})
		},
	}
	cmd.AddCommand(desktopScreenshotCmd(), desktopClickCmd(), desktopTypeCmd(), desktopKeyCmd(), desktopScrollCmd(), desktopDragCmd(), desktopLaunchCmd(), desktopWindowsCmd(), desktopFocusCmd())
	return cmd
}

func remoteDesktop(cmd *cobra.Command, sandbox string) (desktop.Desktop, error) {
	c, err := mustClient()
	if err != nil {
		return desktop.Desktop{}, err
	}
	sb, err := c.GetSandbox(cmd.Context(), sandbox)
	if err != nil {
		return desktop.Desktop{}, err
	}
	return desktop.Desktop{Run: desktop.RemoteRunner(c, sb.ID)}, nil
}

func atoiArgs(args []string) ([]int, error) {
	out := make([]int, len(args))
	for i, a := range args {
		n, err := strconv.Atoi(a)
		if err != nil {
			return nil, fmt.Errorf("%q is not a number", a)
		}
		out[i] = n
	}
	return out, nil
}

func desktopAction(use, short string, args cobra.PositionalArgs, run func(ctx context.Context, d desktop.Desktop, args []string) (string, error)) *cobra.Command {
	return &cobra.Command{
		Use:               use,
		Short:             short,
		Args:              args,
		ValidArgsFunction: completeSandbox,
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := remoteDesktop(cmd, args[0])
			if err != nil {
				return err
			}
			message, err := run(cmd.Context(), d, args[1:])
			if err != nil {
				return err
			}
			return output(map[string]string{"result": message}, func() { fmt.Println(green("✓"), message) })
		},
	}
}

func desktopScreenshotCmd() *cobra.Command {
	var out string
	cmd := &cobra.Command{
		Use:               "screenshot <sandbox>",
		Short:             "Save a screenshot of the sandbox desktop as a PNG",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeSandbox,
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := remoteDesktop(cmd, args[0])
			if err != nil {
				return err
			}
			png, err := d.Screenshot(cmd.Context())
			if err != nil {
				return err
			}
			if out == "" {
				out = fmt.Sprintf("%s-%s.png", args[0], time.Now().Format("20060102-150405"))
			}
			if err := os.WriteFile(out, png, 0o644); err != nil {
				return err
			}
			abs, _ := filepath.Abs(out)
			return output(map[string]any{"path": abs, "bytes": len(png)}, func() { fmt.Println(abs) })
		},
	}
	cmd.Flags().StringVarP(&out, "output", "o", "", "file to write (default <sandbox>-<time>.png)")
	return cmd
}

func desktopClickCmd() *cobra.Command {
	var button string
	var count int
	cmd := desktopAction("click <sandbox> <x> <y>", "Click at a point on the desktop", cobra.ExactArgs(3),
		func(ctx context.Context, d desktop.Desktop, args []string) (string, error) {
			n, err := atoiArgs(args)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("clicked %d,%d", n[0], n[1]), d.Click(ctx, n[0], n[1], button, count)
		})
	cmd.Flags().StringVar(&button, "button", "left", "left, middle or right")
	cmd.Flags().IntVar(&count, "count", 1, "1 click, 2 double click, 3 triple click")
	return cmd
}

func desktopTypeCmd() *cobra.Command {
	return desktopAction("type <sandbox> <text>", "Type text into the focused window", cobra.ExactArgs(2),
		func(ctx context.Context, d desktop.Desktop, args []string) (string, error) {
			return fmt.Sprintf("typed %d characters", len([]rune(args[0]))), d.Type(ctx, args[0])
		})
}

func desktopKeyCmd() *cobra.Command {
	return desktopAction("key <sandbox> <key>...", "Press keys or shortcuts such as Return, ctrl+s or alt+Tab", cobra.MinimumNArgs(2),
		func(ctx context.Context, d desktop.Desktop, args []string) (string, error) {
			return "pressed " + strings.Join(args, " "), d.Key(ctx, args)
		})
}

func desktopScrollCmd() *cobra.Command {
	var amount int
	cmd := desktopAction("scroll <sandbox> <x> <y> <up|down|left|right>", "Scroll the mouse wheel at a point", cobra.ExactArgs(4),
		func(ctx context.Context, d desktop.Desktop, args []string) (string, error) {
			n, err := atoiArgs(args[:2])
			if err != nil {
				return "", err
			}
			return "scrolled " + args[2], d.Scroll(ctx, n[0], n[1], args[2], amount)
		})
	cmd.Flags().IntVar(&amount, "amount", 3, "wheel notches")
	return cmd
}

func desktopDragCmd() *cobra.Command {
	return desktopAction("drag <sandbox> <x1> <y1> <x2> <y2>", "Drag with the left button from one point to another", cobra.ExactArgs(5),
		func(ctx context.Context, d desktop.Desktop, args []string) (string, error) {
			n, err := atoiArgs(args)
			if err != nil {
				return "", err
			}
			return "dragged", d.Drag(ctx, n[0], n[1], n[2], n[3])
		})
}

func desktopLaunchCmd() *cobra.Command {
	return desktopAction("launch <sandbox> <command>...", "Start a GUI application on the desktop", cobra.MinimumNArgs(2),
		func(ctx context.Context, d desktop.Desktop, args []string) (string, error) {
			command := strings.Join(args, " ")
			return "launched " + command, d.Launch(ctx, command)
		})
}

func desktopFocusCmd() *cobra.Command {
	return desktopAction("focus <sandbox> <window-id-or-title>", "Raise a window and give it keyboard focus", cobra.ExactArgs(2),
		func(ctx context.Context, d desktop.Desktop, args []string) (string, error) {
			return "focused " + args[0], d.Focus(ctx, args[0])
		})
}

func desktopWindowsCmd() *cobra.Command {
	return &cobra.Command{
		Use:               "windows <sandbox>",
		Short:             "List open windows",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeSandbox,
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := remoteDesktop(cmd, args[0])
			if err != nil {
				return err
			}
			windows, err := d.Windows(cmd.Context())
			if err != nil {
				return err
			}
			return output(windows, func() {
				for _, w := range windows {
					fmt.Printf("%s  %dx%d+%d+%d  %s\n", w.ID, w.Width, w.Height, w.X, w.Y, w.Title)
				}
			})
		},
	}
}

func openCmd() *cobra.Command {
	return &cobra.Command{
		Use:               "open [sandbox] [port]",
		GroupID:           "access",
		Short:             "Open the dashboard, a sandbox or a port in your browser",
		Long:              "Without arguments, opens the dashboard. With a sandbox, opens its page. With a sandbox and a port, opens that port through a fresh private link valid for 7 days, without publishing the port (ent host does that).\nWhen the output is piped it prints the URL as JSON instead.",
		Example:           "  ent open\n  ent open mossy-oak\n  ent open mossy-oak 3000",
		Args:              cobra.MaximumNArgs(2),
		ValidArgsFunction: completeSandbox,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			url := c.URL
			if len(args) >= 1 {
				sb, err := c.GetSandbox(cmd.Context(), args[0])
				if err != nil {
					return err
				}
				url = c.URL + "/sandboxes/" + sb.ID
				if len(args) == 2 {
					port, err := parsePort(args[1])
					if err != nil {
						return err
					}
					au, err := c.PortURL(cmd.Context(), sb.ID, port)
					if err != nil {
						return err
					}
					url = au.URL
				}
			}
			return output(map[string]string{"url": url}, func() {
				fmt.Println(url)
				openBrowser(url)
			})
		},
	}
}

func sshConfigCmd() *cobra.Command {
	var keyPath string
	cmd := &cobra.Command{
		Use:               "ssh-config <sandbox>",
		GroupID:           "access",
		Short:             "Set a sandbox up for SSH from VS Code, Cursor or ssh",
		Long:              "Installs your SSH public key in the sandbox and prints an OpenSSH config entry for it, for VS Code or Cursor Remote-SSH and plain ssh.",
		Example:           "  ent ssh-config mossy-oak >> ~/.ssh/config\n  code --remote ssh-remote+ent-mossy-oak /home/user",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeSandbox,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			sb, err := c.GetSandbox(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if keyPath == "" {
				home, _ := os.UserHomeDir()
				for _, k := range []string{"id_ed25519.pub", "id_ecdsa.pub", "id_rsa.pub"} {
					p := filepath.Join(home, ".ssh", k)
					if _, err := os.Stat(p); err == nil {
						keyPath = p
						break
					}
				}
			}
			if keyPath == "" {
				return errors.New("no SSH public key found in ~/.ssh; create one with ssh-keygen -t ed25519 or pass --key")
			}
			key, err := os.ReadFile(keyPath)
			if err != nil {
				return err
			}
			k := strings.TrimSpace(string(key))
			script := fmt.Sprintf("mkdir -p ~/.ssh && chmod 700 ~/.ssh && touch ~/.ssh/authorized_keys && chmod 600 ~/.ssh/authorized_keys && (grep -qxF %[1]s ~/.ssh/authorized_keys || echo %[1]s >> ~/.ssh/authorized_keys)", shellQuote(k))
			res, err := c.Exec(cmd.Context(), sb.ID, apiExec(script))
			if err != nil {
				return err
			}
			if res.ExitCode != 0 {
				return fmt.Errorf("installing key failed: %s", res.Stderr)
			}
			exe, _ := os.Executable()
			exe = proxyCommandPath(stableExecutable(exe))
			fmt.Printf("Host ent-%s\n  HostName %s\n  User user\n  ProxyCommand %s ssh --stdio %s\n  StrictHostKeyChecking no\n  UserKnownHostsFile /dev/null\n  LogLevel ERROR\n", sb.Name, sb.Name, exe, sb.ID)
			if isTTY(os.Stdout) {
				fmt.Fprintln(os.Stderr, dim("› append this to ~/.ssh/config, then: ssh ent-"+sb.Name))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&keyPath, "key", "", "public key to install (default: ~/.ssh/id_ed25519.pub)")
	return cmd
}

func proxyCommandPath(exe string) string {
	if strings.ContainsAny(exe, " \t") {
		return `"` + exe + `"`
	}
	return exe
}

func commandLine(args []string) string {
	if len(args) == 1 {
		return args[0]
	}
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = shellQuote(a)
	}
	return strings.Join(quoted, " ")
}

func parsePort(arg string) (int, error) {
	port, err := strconv.Atoi(arg)
	if err != nil || port < 1 || port > 65535 {
		return 0, fmt.Errorf("port %q is not a port number: use a number from 1 to 65535, such as 3000", arg)
	}
	return port, nil
}
