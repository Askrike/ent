package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Askrike/ent/internal/acp"
	"github.com/Askrike/ent/internal/appsmcp"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Askrike/ent/internal/agent"
	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/channel"
	"github.com/Askrike/ent/internal/claudelive"
	"github.com/Askrike/ent/internal/claudeplugin"
	"github.com/Askrike/ent/internal/desktop"
	"github.com/Askrike/ent/internal/sandboxtools"
	"github.com/Askrike/ent/internal/secretredact"
	"github.com/Askrike/ent/internal/selfupdate"
	"github.com/Askrike/ent/internal/version"
)

func main() {
	if agent.IsHandoverLauncher() {
		if err := agent.LaunchHandover(); err != nil {
			fmt.Fprintln(os.Stderr, "ent-agent: could not start the new agent:", err)
			os.Exit(1)
		}
		return
	}
	name := filepath.Base(os.Args[0])
	args := os.Args[1:]
	switch name {
	case "expose":
		args = append([]string{"expose"}, args...)
	case "share":
		args = append([]string{"share"}, args...)
	case "ent-android":
		args = append([]string{"android"}, args...)
	}
	if len(args) == 0 {
		usage()
	}
	switch args[0] {
	case "serve":
		serve(args[1:])
	case "init":
		if err := agent.Init(); err != nil {
			fmt.Fprintln(os.Stderr, "ent-agent init:", err)
			os.Exit(1)
		}
	case selfupdate.SignalHandoverCommand:
		if err := selfupdate.SignalHandover(args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, "ent-agent:", err)
			os.Exit(1)
		}
	case "git-credential":
		agent.GitCredential(args[1:], os.Stdin, os.Stdout)
	case "expose":
		expose(args[1:])
	case "share":
		share(args[1:])
	case "desktop-mcp":
		if err := desktop.ServeLocal(context.Background()); err != nil {
			fmt.Fprintln(os.Stderr, "ent-agent desktop-mcp:", err)
			os.Exit(1)
		}
	case "apps-mcp":
		if err := appsmcp.Run(); err != nil {
			fmt.Fprintln(os.Stderr, "ent-agent apps-mcp:", err)
			os.Exit(1)
		}
	case "devtools-mcp":
		if err := sandboxtools.ServeDevToolsMCP(args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, "ent-agent devtools-mcp:", err)
			os.Exit(1)
		}
	case "browser-mcp":
		if err := sandboxtools.ServeBrowserMCP(args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, "ent-agent browser-mcp:", err)
			os.Exit(1)
		}
	case "redact-run":
		redactRun(args[1:])
	case "android":
		if err := sandboxtools.Android(args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, "ent-android:", err)
			os.Exit(1)
		}
	case "hook":
		channel.RunHook(os.Stdin, os.Getppid())
	case "channel":
		if err := channel.Run(); err != nil {
			fmt.Fprintln(os.Stderr, "ent-agent channel:", err)
			os.Exit(1)
		}
	case "channel-flag":
		if flag := claudeplugin.AwaitChannelFlag(claudelive.DefaultEnv().Home, claudeplugin.ManagedSettings, pluginInstallGrace(), 250*time.Millisecond); flag != "" {
			fmt.Println(flag)
		}
	case "session":
		session(args[1:])
	case "acp":
		acpCommand(args[1:])
	case "version":
		fmt.Println(version.Version)
	case selfupdate.InstallCommand:
		installUpdate(args[1:])
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: ent-agent serve [--tcp addr] | init | git-credential get | expose <port> [--public] | share <file> | desktop-mcp | browser-mcp | devtools-mcp | redact-run [--files dir] <command> [args] | android <command> | hook | channel | channel-flag | session deliver | session status <file> | session prepare | session await-start <id> | acp <command> | version | "+selfupdate.InstallCommand+" --version <v> --sha256 <sum> <binary>")
	os.Exit(2)
}

func redactRun(args []string) {
	var fileDirs []string
	for len(args) >= 2 && args[0] == "--files" {
		fileDirs = append(fileDirs, args[1])
		args = args[2:]
	}
	if len(args) == 0 {
		usage()
	}
	if err := secretredact.RunRedacted(args[0], args[1:], fileDirs); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(127)
	}
}

func serve(args []string) {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	if dir := os.Getenv("ENT_AGENT_DRAIN_DIR"); dir != "" {
		agent.DrainDir = dir
	}
	a := agent.New()
	inherited, err := agent.InheritListener()
	if err != nil {
		slog.Error("could not take over the listener", "err", err)
		os.Exit(1)
	}
	var ln *agent.Listener
	switch {
	case inherited != nil:
		ln = inherited.Listener
	case len(args) == 2 && args[0] == "--tcp":
		ln, err = agent.ListenTCP(args[1])
	default:
		ln, err = agent.ListenVsock(agentproto.VsockPort)
	}
	if err != nil {
		slog.Error("listen failed", "err", err)
		os.Exit(1)
	}
	go agent.GrowRootFS()
	go agent.EnsureSSHHostKeys()
	go a.RefreshGitHubLoop()
	go a.RecordUsageLoop()
	if agent.ManagesBootFiles() {
		ensureBootFiles()
		agent.LinkAgentCommands()
		go func() {
			if err := agent.AnswerClaudeAutocompactOffer(); err != nil {
				slog.Warn("could not mark Claude's autocompact offer as answered", "err", err)
			}
		}()
	}
	handedOver := make(chan struct{})
	go handOverOnHangup(a, ln, handedOver)
	if inherited != nil {
		if err := inherited.Ready(); err != nil {
			slog.Error("could not take over from the previous agent", "err", err)
			os.Exit(1)
		}
	} else {
		agent.NotifyStarted()
	}
	slog.Info("ent-agent listening", "addr", ln.Addr().String(), "version", version.Version, "inherited", inherited != nil)
	err = a.Serve(ln)
	select {
	case <-handedOver:
		slog.Info("draining open streams before exiting", "streams", a.OpenStreams())
		a.Drain()
		slog.Info("drained, exiting")
		os.Exit(0)
	default:
	}
	slog.Error("serve failed", "err", err)
	os.Exit(1)
}

func ensureBootFiles() {
	if changed, err := selfupdate.EnsureLoadAgent(selfupdate.LoadAgentPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("could not update the boot loader script", "path", selfupdate.LoadAgentPath, "err", err)
	} else if changed {
		slog.Info("updated the boot loader script", "path", selfupdate.LoadAgentPath)
	}
	if changed, err := selfupdate.EnsureUnitDropIn(); err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("could not update the agent unit", "err", err)
	} else if changed {
		slog.Info("updated the agent unit for graceful handover")
	}
	if changed, err := agent.EnsurePaneOOMPolicy(); err != nil {
		slog.Warn("could not keep tmux panes alive after an OOM kill", "err", err)
	} else if changed {
		slog.Info("tmux panes now survive OOM kills of their processes")
	}
}

func handOverOnHangup(a *agent.Agent, ln *agent.Listener, handedOver chan struct{}) {
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	if err := selfupdate.MarkHandoverReady(os.Getpid()); err != nil {
		slog.Warn("could not mark this agent ready for handover", "err", err)
	}
	for range hup {
		slog.Info("starting the new agent and handing over the listener")
		pid, err := a.Handover(ln, os.Args[1:])
		if err != nil {
			slog.Error("handover failed, keeping this agent", "err", err)
			continue
		}
		slog.Info("the new agent took over", "pid", pid)
		signal.Ignore(syscall.SIGHUP)
		close(handedOver)
		ln.Close()
		return
	}
}

const exposeUsage = `usage: expose <port> [--public] [--tcp]
       expose <port> --stop

Prints an HTTPS link to a port of this sandbox. Without --public the link is private: it carries a signed token that works for 7 days. With --public the plain URL opens for anyone, no sign-in needed.
A port is either private or public, so give the user one link. Running expose again with the other setting switches the port and stops earlier private links from working.
With --stop the port is no longer shared: every link and address to it stops working at once, and the server on it keeps running. The dashboard's Ports tab does the same.
With --tcp it prints a public host:port address instead, for anything that does not speak HTTP: game servers such as Minecraft, databases, SSH. Raw TCP carries no token, so anyone who has the address can connect; protect the service itself (a whitelist, a password). Running expose again keeps the same address.`

func expose(args []string) {
	public, tcp, stop := false, false, false
	port := 0
	for _, a := range args {
		if a == "-h" || a == "--help" || a == "help" {
			fmt.Println(exposeUsage)
			return
		}
		if a == "--public" {
			public = true
			continue
		}
		if a == "--tcp" {
			tcp = true
			continue
		}
		if a == "--stop" {
			stop = true
			continue
		}
		if n, err := strconv.Atoi(a); err == nil {
			port = n
		}
	}
	if port == 0 {
		fmt.Fprintln(os.Stderr, exposeUsage)
		os.Exit(2)
	}
	if stop && (public || tcp) {
		fmt.Fprintln(os.Stderr, "error: --stop takes no --public or --tcp: it stops every link and address to the port")
		os.Exit(2)
	}
	if stop {
		if err := agent.Unexpose(port); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		fmt.Printf("Port %d is no longer shared: its links stop working now. The server on it keeps running.\n", port)
		return
	}
	p, err := agent.Expose(api.HostPortRequest{Port: port, Public: public, TCP: tcp})
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	if tcp {
		fmt.Println(p.TCPAddress)
		fmt.Fprintf(os.Stderr, "Public TCP address: anyone who has it can connect to port %d, so protect the service itself. Clients that assume a default port (Minecraft uses 25565) need the :port part only when it differs.\n", port)
		return
	}
	fmt.Println(p.URL)
	if public {
		fmt.Fprintln(os.Stderr, "Public link: anyone can open it, no sign-in needed.")
	} else {
		fmt.Fprintln(os.Stderr, "Private link: it opens without signing in, on any device, for 7 days, for anyone who has the whole link. Give the user the link exactly as printed.")
	}
	if agent.ServesHomeFolder(port) {
		fmt.Fprintf(os.Stderr, "Warning: the server on port %d shares the whole home folder, including ~/.claude with the Claude login. Serve a project folder instead, for example python3 -m http.server %d -d dist, and tell the user.\n", port, port)
	}
}

const shareUsage = "usage: share <file>\n\nPrints a link that downloads the file: in the dashboard it shows as a file card, in a browser it opens a page with a preview and a Download button, and curl -fLOJ <link> saves it from any terminal. No sign-in is needed, so anyone with the link can download the file for 7 days. Archive folders first with tar czf."

func share(args []string) {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help") {
		fmt.Println(shareUsage)
		return
	}
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		fmt.Fprintln(os.Stderr, shareUsage)
		os.Exit(2)
	}
	file, err := filepath.Abs(args[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	link, err := agent.ShareFile(file)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	fmt.Println(link.URL)
}

func installUpdate(args []string) {
	in, err := selfupdate.ParseInstallArgs(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if err := in.Run(version.Version, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "ent-agent "+selfupdate.InstallCommand+":", err)
		os.Exit(1)
	}
}

func session(args []string) {
	if len(args) == 1 && args[0] == "prepare" {
		if err := agent.AnswerClaudeAPIKeyQuestion(os.Getenv(claudelive.APIKeyVar), claudelive.SignedIn(claudelive.DefaultEnv().Home)); err != nil {
			fmt.Fprintln(os.Stderr, "ent-agent session prepare:", err)
			os.Exit(1)
		}
		return
	}
	if len(args) == 2 && args[0] == "await-start" {
		pane := os.Getenv("TMUX_PANE")
		if !acp.ValidSessionID(args[1]) || pane == "" {
			fmt.Fprintln(os.Stderr, "usage: ent-agent session await-start <session id>, inside the session's tmux pane")
			os.Exit(2)
		}
		signal.Ignore(syscall.SIGHUP)
		claudelive.NewStartWatch(args[1], pane).Run()
		return
	}
	if len(args) == 2 && args[0] == "status" {
		line, err := claudelive.DefaultEnv().SessionLine(args[1])
		if err != nil {
			fmt.Fprintln(os.Stderr, "ent-agent session status:", err)
			os.Exit(1)
		}
		fmt.Println(string(acp.DefaultPaths().Overlay(line)))
		return
	}
	if len(args) != 1 || args[0] != "deliver" {
		fmt.Fprintln(os.Stderr, "usage: ent-agent session deliver < request.json | session status <session.json> | session prepare | session await-start <session id>")
		os.Exit(2)
	}
	var req api.DeliverRequest
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		fmt.Fprintln(os.Stderr, "ent-agent session deliver: invalid request:", err)
		os.Exit(2)
	}
	if err := claudelive.ValidateDeliver(req); err != nil {
		fmt.Fprintln(os.Stderr, "ent-agent session deliver:", err)
		os.Exit(2)
	}
	if res, ok := acp.DefaultPaths().Deliver(req); ok {
		json.NewEncoder(os.Stdout).Encode(res)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	json.NewEncoder(os.Stdout).Encode(claudelive.NewDeliverer().Deliver(ctx, req))
}

func pluginInstallGrace() time.Duration {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(b))
	if len(fields) == 0 {
		return 0
	}
	up, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || up > 180 {
		return 0
	}
	return 20 * time.Second
}
