package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"

	"github.com/mdlayher/vsock"

	"github.com/anforsm/bat.dev/internal/agent"
	"github.com/anforsm/bat.dev/internal/agentproto"
	"github.com/anforsm/bat.dev/internal/desktop"
	"github.com/anforsm/bat.dev/internal/sandboxtools"
	"github.com/anforsm/bat.dev/internal/selfupdate"
	"github.com/anforsm/bat.dev/internal/version"
)

func main() {
	name := filepath.Base(os.Args[0])
	args := os.Args[1:]
	switch name {
	case "expose":
		args = append([]string{"expose"}, args...)
	case "bat-android":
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
			fmt.Fprintln(os.Stderr, "bat-agent init:", err)
			os.Exit(1)
		}
	case "git-credential":
		agent.GitCredential(args[1:], os.Stdin, os.Stdout)
	case "expose":
		expose(args[1:])
	case "desktop-mcp":
		if err := desktop.ServeLocal(context.Background()); err != nil {
			fmt.Fprintln(os.Stderr, "bat-agent desktop-mcp:", err)
			os.Exit(1)
		}
	case "devtools-mcp":
		if err := sandboxtools.ServeDevToolsMCP(args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, "bat-agent devtools-mcp:", err)
			os.Exit(1)
		}
	case "android":
		if err := sandboxtools.Android(args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, "bat-android:", err)
			os.Exit(1)
		}
	case "version":
		fmt.Println(version.Version)
	case selfupdate.InstallCommand:
		installUpdate(args[1:])
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: bat-agent serve [--tcp addr] | init | git-credential get | expose <port> [--public] | desktop-mcp | devtools-mcp | android <command> | version | "+selfupdate.InstallCommand+" --version <v> --sha256 <sum> <binary>")
	os.Exit(2)
}

func serve(args []string) {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	a := agent.New()
	go agent.GrowRootFS()
	go agent.EnsureSSHHostKeys()
	go a.RefreshGitHubLoop()
	if changed, err := selfupdate.EnsureLoadAgent(selfupdate.LoadAgentPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("could not update the boot loader script", "path", selfupdate.LoadAgentPath, "err", err)
	} else if changed {
		slog.Info("updated the boot loader script", "path", selfupdate.LoadAgentPath)
	}
	var ln net.Listener
	var err error
	if len(args) == 2 && args[0] == "--tcp" {
		ln, err = net.Listen("tcp", args[1])
	} else {
		ln, err = vsock.Listen(agentproto.VsockPort, nil)
	}
	if err != nil {
		slog.Error("listen failed", "err", err)
		os.Exit(1)
	}
	slog.Info("bat-agent listening", "addr", ln.Addr().String(), "version", version.Version)
	if err := a.Serve(ln); err != nil {
		slog.Error("serve failed", "err", err)
		os.Exit(1)
	}
}

func expose(args []string) {
	public := false
	port := 0
	for _, a := range args {
		if a == "--public" {
			public = true
			continue
		}
		if n, err := strconv.Atoi(a); err == nil {
			port = n
		}
	}
	if port == 0 {
		fmt.Fprintln(os.Stderr, "usage: expose <port> [--public]")
		os.Exit(2)
	}
	p, err := agent.Expose(port, public)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	fmt.Println(p.URL)
}

func installUpdate(args []string) {
	in, err := selfupdate.ParseInstallArgs(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if err := in.Run(version.Version, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "bat-agent "+selfupdate.InstallCommand+":", err)
		os.Exit(1)
	}
}
