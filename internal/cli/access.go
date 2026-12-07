package cli

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/anforsm/bat.dev/internal/agentproto"
	"github.com/anforsm/bat.dev/internal/client"
	"github.com/anforsm/bat.dev/internal/desktop"
	"github.com/anforsm/bat.dev/internal/tunnel"
)

func accessCommands() []*cobra.Command {
	return []*cobra.Command{sshCmd(), execCmd(), claudeCmd(), promptCmd(), pushCmd(), pullCmd(), hostCmd(), unhostCmd(), forwardCmd(), desktopCmd(), openCmd(), sshConfigCmd()}
}

func runRemote(ctx context.Context, c *client.Client, sandbox string, ex agentproto.Exec, interactive bool) (int, error) {
	conn, err := c.Connect(ctx, sandbox)
	if err != nil {
		return -1, err
	}
	defer conn.Close()
	eio := agentproto.ExecIO{Stdout: os.Stdout, Stderr: os.Stderr}
	stdinTTY := isTTY(os.Stdin)
	if interactive && stdinTTY && isTTY(os.Stdout) {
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
			defer term.Restore(int(os.Stdin.Fd()), state)
		}
		resize := make(chan agentproto.Resize, 1)
		winch := make(chan os.Signal, 1)
		signal.Notify(winch, syscall.SIGWINCH)
		defer signal.Stop(winch)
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
		eio.Stdin = os.Stdin
	} else if !stdinTTY {
		eio.Stdin = os.Stdin
	}
	go func() {
		<-ctx.Done()
		conn.Close()
	}()
	return agentproto.RunExec(conn, ex, eio)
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
		Use:               "ssh <sandbox> [command...]",
		Aliases:           []string{"shell"},
		GroupID:           "access",
		Short:             "Open a shell in a sandbox",
		Example:           "  bat ssh salty-sloop\n  bat ssh salty-sloop htop\n  ssh -o ProxyCommand='bat ssh --stdio %h' user@salty-sloop",
		Args:              cobra.MinimumNArgs(1),
		ValidArgsFunction: completeSandboxes,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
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
		Use:               "exec <sandbox> -- <command...>",
		Aliases:           []string{"x"},
		GroupID:           "access",
		Short:             "Run a command in a sandbox and stream its output",
		Example:           "  bat exec salty-sloop -- npm test\n  bat exec salty-sloop -- 'npm test && npm run build'\n  bat exec salty-sloop -- bash -lc 'echo $HOME'\n  bat exec salty-sloop --cwd mumis -- git status\n  echo hi | bat exec salty-sloop -- cat",
		Args:              cobra.MinimumNArgs(2),
		ValidArgsFunction: completeSandboxes,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			envMap, err := parseEnv(env)
			if err != nil {
				return err
			}
			ex := agentproto.Exec{Shell: commandLine(args[1:]), Cwd: cwd, Env: envMap}
			if root {
				ex.User = "root"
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

func claudeCmd() *cobra.Command {
	var cwd string
	cmd := &cobra.Command{
		Use:               "claude <sandbox> [claude args...]",
		GroupID:           "access",
		Short:             "Start Claude Code interactively inside a sandbox",
		Example:           "  bat claude salty-sloop\n  bat claude salty-sloop --cwd mumis\n  bat claude salty-sloop -- --resume",
		Args:              cobra.MinimumNArgs(1),
		ValidArgsFunction: completeSandboxes,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			argv := append([]string{"claude", "--permission-mode", "auto"}, args[1:]...)
			return exitWith(runRemote(cmd.Context(), c, args[0], agentproto.Exec{Cmd: argv, Cwd: cwd}, true))
		},
	}
	cmd.Flags().StringVar(&cwd, "cwd", "", "directory to start in (relative to /home/user)")
	return cmd
}

func promptCmd() *cobra.Command {
	var cwd, model string
	var cont, raw bool
	cmd := &cobra.Command{
		Use:               "prompt <sandbox> <prompt...>",
		GroupID:           "access",
		Short:             "Give Claude Code a task inside a sandbox and stream what it does",
		Example:           "  bat prompt salty-sloop \"fix the failing tests in mumis and open a PR\"\n  bat prompt salty-sloop --continue \"now add a changelog entry\"",
		Args:              cobra.MinimumNArgs(2),
		ValidArgsFunction: completeSandboxes,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			text := strings.Join(args[1:], " ")
			if text == "-" {
				b, err := io.ReadAll(os.Stdin)
				if err != nil {
					return err
				}
				text = string(b)
			}
			argv := []string{"claude", "-p", text, "--output-format", "stream-json", "--verbose", "--permission-mode", "auto"}
			if cont {
				argv = append(argv, "--continue")
			}
			if model != "" {
				argv = append(argv, "--model", model)
			}
			conn, err := c.Connect(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			defer conn.Close()
			go func() {
				<-cmd.Context().Done()
				conn.Close()
			}()
			pr, pw := io.Pipe()
			done := make(chan struct{})
			go func() {
				defer close(done)
				renderStream(pr, raw || wantJSON())
			}()
			code, err := agentproto.RunExec(conn, agentproto.Exec{Cmd: argv, Cwd: cwd}, agentproto.ExecIO{Stdout: pw, Stderr: os.Stderr})
			pw.Close()
			<-done
			return exitWith(code, err)
		},
	}
	cmd.Flags().StringVar(&cwd, "cwd", "", "directory to run in (relative to /home/user)")
	cmd.Flags().StringVar(&model, "model", "", "Claude model to use")
	cmd.Flags().BoolVarP(&cont, "continue", "c", false, "continue the most recent conversation in that directory")
	cmd.Flags().BoolVar(&raw, "raw", false, "print Claude's raw stream-json events")
	return cmd
}

func renderStream(r io.Reader, raw bool) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if raw {
			os.Stdout.Write(append(line, '\n'))
			continue
		}
		var ev struct {
			Type    string `json:"type"`
			Subtype string `json:"subtype"`
			Message struct {
				Content []struct {
					Type  string          `json:"type"`
					Text  string          `json:"text"`
					Name  string          `json:"name"`
					Input json.RawMessage `json:"input"`
				} `json:"content"`
			} `json:"message"`
			Result     string  `json:"result"`
			Cost       float64 `json:"total_cost_usd"`
			DurationMS int     `json:"duration_ms"`
			NumTurns   int     `json:"num_turns"`
			IsError    bool    `json:"is_error"`
			APIError   string  `json:"api_error"`
			Model      string  `json:"model"`
			Cwd        string  `json:"cwd"`
		}
		if json.Unmarshal(line, &ev) != nil {
			fmt.Println(string(line))
			continue
		}
		switch ev.Type {
		case "system":
			if ev.Subtype == "init" {
				fmt.Fprintln(os.Stderr, dim(fmt.Sprintf("› claude · %s · %s", ev.Model, ev.Cwd)))
			}
		case "assistant":
			for _, part := range ev.Message.Content {
				switch part.Type {
				case "text":
					if strings.TrimSpace(part.Text) != "" {
						fmt.Println(part.Text)
					}
				case "tool_use":
					fmt.Println(cyan("⏺ ") + bold(part.Name) + dim("("+summarizeInput(part.Input)+")"))
				}
			}
		case "result":
			status := green("done")
			if ev.IsError {
				status = red("failed")
				if ev.Result != "" {
					fmt.Fprintln(os.Stderr, red(ev.Result))
				}
				if ev.APIError == "no_credential" || strings.Contains(ev.Result, "Not logged in") {
					fmt.Fprintln(os.Stderr, yellow("› Claude has no credentials in this sandbox: run 'bat config claude' to sign sandboxes in"))
				}
			}
			fmt.Fprintln(os.Stderr, dim(fmt.Sprintf("› %s in %.1fs · %d turns", status, float64(ev.DurationMS)/1000, ev.NumTurns)))
		}
	}
}

func summarizeInput(raw json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	for _, k := range []string{"command", "file_path", "path", "pattern", "url", "description", "prompt"} {
		if v, ok := m[k].(string); ok {
			v = strings.ReplaceAll(v, "\n", " ")
			if len(v) > 80 {
				v = v[:77] + "..."
			}
			return v
		}
	}
	return ""
}

func gitFiles(dir string) ([]string, bool) {
	out, err := exec.Command("git", "-C", dir, "ls-files", "-z", "--cached", "--others", "--exclude-standard").Output()
	if err != nil {
		return nil, false
	}
	var files []string
	for _, f := range strings.Split(string(out), "\x00") {
		if f != "" {
			files = append(files, f)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		filepath.WalkDir(filepath.Join(dir, ".git"), func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				rel, _ := filepath.Rel(dir, p)
				files = append(files, rel)
			}
			return nil
		})
	}
	return files, true
}

func walkFiles(dir string) []string {
	var files []string
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && (d.Name() == "node_modules" || d.Name() == ".venv" || d.Name() == "target") && p != dir {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			files = append(files, rel)
		}
		return nil
	})
	return files
}

func writeTar(w io.Writer, dir string, files []string) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	for _, rel := range files {
		p := filepath.Join(dir, rel)
		st, err := os.Lstat(p)
		if err != nil {
			continue
		}
		link := ""
		if st.Mode()&os.ModeSymlink != 0 {
			link, _ = os.Readlink(p)
		} else if !st.Mode().IsRegular() {
			continue
		}
		hdr, err := tar.FileInfoHeader(st, link)
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(rel)
		hdr.Uid, hdr.Gid, hdr.Uname, hdr.Gname = 0, 0, "", ""
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if st.Mode().IsRegular() {
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			_, err = io.Copy(tw, f)
			f.Close()
			if err != nil {
				return err
			}
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

func pushCmd() *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:               "push <sandbox> <local-path> [remote-path]",
		GroupID:           "access",
		Short:             "Copy a local file or directory into a sandbox (git-tracked files by default)",
		Example:           "  bat push salty-sloop .\n  bat push salty-sloop ./site www\n  bat push salty-sloop .env app/.env",
		Args:              cobra.RangeArgs(2, 3),
		ValidArgsFunction: completeSandboxes,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			local, err := filepath.Abs(args[1])
			if err != nil {
				return err
			}
			st, err := os.Stat(local)
			if err != nil {
				return err
			}
			remote := filepath.Base(local)
			if len(args) == 3 {
				remote = args[2]
			}
			if st.Mode().IsRegular() {
				return pushFile(cmd.Context(), c, args[0], local, remote, st.Mode().Perm())
			}
			if !st.IsDir() {
				return fmt.Errorf("%s is not a file or directory", args[1])
			}
			files, isGit := gitFiles(local)
			if all || !isGit {
				files = walkFiles(local)
			}
			pr, pw := io.Pipe()
			go func() {
				pw.CloseWithError(writeTar(pw, local, files))
			}()
			conn, err := c.Connect(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			defer conn.Close()
			script := fmt.Sprintf("mkdir -p %[1]s && tar -xzf - -C %[1]s", shellQuote(remote))
			code, err := agentproto.RunExec(conn, agentproto.Exec{Shell: script}, agentproto.ExecIO{Stdin: pr, Stdout: os.Stdout, Stderr: os.Stderr})
			if err == nil && code == 0 && !wantJSON() {
				success("pushed %d files to %s:~/%s", len(files), args[0], remote)
			}
			if wantJSON() && err == nil && code == 0 {
				printJSON(map[string]any{"files": len(files), "remote": remote})
			}
			return exitWith(code, err)
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "copy every file, not only git-tracked ones")
	return cmd
}

func shellQuote(v string) string {
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

func pullCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:               "pull <sandbox> <remote-path> [local-dir]",
		GroupID:           "access",
		Short:             "Copy a file or directory out of a sandbox",
		Example:           "  bat pull salty-sloop mumis/dist ./dist\n  bat pull salty-sloop /var/log/syslog .",
		Args:              cobra.RangeArgs(2, 3),
		ValidArgsFunction: completeSandboxes,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			dest := "."
			if len(args) == 3 {
				dest = args[2]
			}
			if err := os.MkdirAll(dest, 0o755); err != nil {
				return err
			}
			remote := strings.TrimRight(args[1], "/")
			script := fmt.Sprintf("cd \"$(dirname %[1]s)\" && tar -czf - \"$(basename %[1]s)\"", shellQuote(remote))
			conn, err := c.Connect(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			defer conn.Close()
			pr, pw := io.Pipe()
			extractErr := make(chan error, 1)
			count := 0
			go func() {
				n, err := extractTar(pr, dest)
				count = n
				io.Copy(io.Discard, pr)
				extractErr <- err
			}()
			code, err := agentproto.RunExec(conn, agentproto.Exec{Shell: script}, agentproto.ExecIO{Stdout: pw, Stderr: os.Stderr})
			pw.Close()
			xerr := <-extractErr
			if err == nil && code == 0 && xerr != nil {
				err = xerr
			}
			if err == nil && code == 0 && !wantJSON() {
				success("pulled %d files into %s", count, dest)
			}
			return exitWith(code, err)
		},
	}
	return cmd
}

func extractTar(r io.Reader, dest string) (int, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return 0, err
	}
	tr := tar.NewReader(gz)
	root, _ := filepath.Abs(dest)
	n := 0
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return n, nil
		}
		if err != nil {
			return n, err
		}
		target := filepath.Join(root, filepath.FromSlash(hdr.Name))
		if target != root && !strings.HasPrefix(target, root+string(os.PathSeparator)) {
			return n, fmt.Errorf("refusing to extract %s outside %s", hdr.Name, dest)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			os.MkdirAll(target, 0o755)
		case tar.TypeReg:
			os.MkdirAll(filepath.Dir(target), 0o755)
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode)&0o777)
			if err != nil {
				return n, err
			}
			if _, err := io.Copy(f, tr); err != nil {
				f.Close()
				return n, err
			}
			f.Close()
			n++
		case tar.TypeSymlink:
			os.MkdirAll(filepath.Dir(target), 0o755)
			os.Remove(target)
			os.Symlink(hdr.Linkname, target)
		}
	}
}

func hostCmd() *cobra.Command {
	var public bool
	cmd := &cobra.Command{
		Use:               "host <sandbox> <port>",
		Aliases:           []string{"expose"},
		GroupID:           "access",
		Short:             "Get an HTTPS URL for a port in a sandbox",
		Example:           "  bat host salty-sloop 3000\n  bat host salty-sloop 8080 --public",
		Args:              cobra.ExactArgs(2),
		ValidArgsFunction: completeSandboxes,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			port, err := strconv.Atoi(args[1])
			if err != nil {
				return fmt.Errorf("invalid port %q", args[1])
			}
			p, err := c.HostPort(cmd.Context(), args[0], port, public)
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
			})
		},
	}
	cmd.Flags().BoolVar(&public, "public", false, "make the URL reachable by anyone, without a token")
	return cmd
}

func unhostCmd() *cobra.Command {
	return &cobra.Command{
		Use:               "unhost <sandbox> <port>",
		GroupID:           "access",
		Short:             "Stop publishing a port",
		Args:              cobra.ExactArgs(2),
		ValidArgsFunction: completeSandboxes,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			port, err := strconv.Atoi(args[1])
			if err != nil {
				return fmt.Errorf("invalid port %q", args[1])
			}
			if err := c.UnhostPort(cmd.Context(), args[0], port); err != nil {
				return err
			}
			return output(map[string]int{"unhosted": port}, func() { success("port %d is no longer published", port) })
		},
	}
}

func forwardCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:               "forward <sandbox> <port>[:<local-port>]",
		Aliases:           []string{"port-forward"},
		GroupID:           "access",
		Short:             "Forward a sandbox port to localhost",
		Example:           "  bat forward salty-sloop 3000\n  bat forward salty-sloop 5432:15432\n  bat forward salty-sloop 5901   # then point a VNC viewer at localhost:5901",
		Args:              cobra.ExactArgs(2),
		ValidArgsFunction: completeSandboxes,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			remoteStr, localStr, ok := strings.Cut(args[1], ":")
			if !ok {
				localStr = remoteStr
			}
			remote, err := strconv.Atoi(remoteStr)
			if err != nil {
				return fmt.Errorf("invalid port %q", remoteStr)
			}
			ln, err := net.Listen("tcp", "127.0.0.1:"+localStr)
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

func openBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}

func desktopCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:               "desktop <sandbox>",
		Aliases:           []string{"browser"},
		GroupID:           "access",
		Short:             "Open a sandbox's desktop in your browser, or control it",
		Long:              "Without a subcommand, opens the sandbox's desktop (XFCE + Chrome) in your browser.\nThe subcommands screenshot, click, type, key, scroll, drag, launch, windows and focus drive any GUI application on that desktop.",
		Example:           "  bat desktop salty-sloop\n  bat desktop launch salty-sloop zed\n  bat desktop screenshot salty-sloop -o shot.png\n  bat desktop click salty-sloop 960 540\n  bat desktop type salty-sloop 'hello'\n  bat desktop key salty-sloop ctrl+s",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeSandboxes,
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
		ValidArgsFunction: completeSandboxes,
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
		ValidArgsFunction: completeSandboxes,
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
		ValidArgsFunction: completeSandboxes,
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
		Short:             "Open the dashboard, a sandbox, or a sandbox port in your browser",
		Args:              cobra.MaximumNArgs(2),
		ValidArgsFunction: completeSandboxes,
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
					port, err := strconv.Atoi(args[1])
					if err != nil {
						return fmt.Errorf("invalid port %q", args[1])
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
		Short:             "Print an OpenSSH config entry (for VS Code / Cursor Remote-SSH) and install your public key",
		Example:           "  bat ssh-config salty-sloop >> ~/.ssh/config\n  code --remote ssh-remote+bat-salty-sloop /home/user",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeSandboxes,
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
			fmt.Printf("Host bat-%s\n  HostName %s\n  User user\n  ProxyCommand %s ssh --stdio %s\n  StrictHostKeyChecking no\n  UserKnownHostsFile /dev/null\n  LogLevel ERROR\n", sb.Name, sb.Name, exe, sb.ID)
			if isTTY(os.Stdout) {
				fmt.Fprintln(os.Stderr, dim("› append this to ~/.ssh/config, then: ssh bat-"+sb.Name))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&keyPath, "key", "", "public key to install (default: ~/.ssh/id_ed25519.pub)")
	return cmd
}

func pushFile(ctx context.Context, c *client.Client, sandbox, local, remote string, mode os.FileMode) error {
	f, err := os.Open(local)
	if err != nil {
		return err
	}
	defer f.Close()
	conn, err := c.Connect(ctx, sandbox)
	if err != nil {
		return err
	}
	defer conn.Close()
	script := fmt.Sprintf("mkdir -p \"$(dirname %[1]s)\" && cat > %[1]s && chmod %[2]o %[1]s", shellQuote(remote), mode)
	code, err := agentproto.RunExec(conn, agentproto.Exec{Shell: script}, agentproto.ExecIO{Stdin: f, Stdout: os.Stdout, Stderr: os.Stderr})
	if err == nil && code == 0 {
		if wantJSON() {
			printJSON(map[string]any{"files": 1, "remote": remote})
		} else {
			success("pushed %s to %s:~/%s", filepath.Base(local), sandbox, strings.TrimPrefix(remote, "~/"))
		}
	}
	return exitWith(code, err)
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
