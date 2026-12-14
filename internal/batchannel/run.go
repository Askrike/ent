package batchannel

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/Askrike/ent/internal/claudelive"
	"github.com/Askrike/ent/internal/metadata"
	"github.com/Askrike/ent/internal/secretredact"
)

func Run() error {
	env := claudelive.DefaultEnv()
	parent := os.Getppid()
	pid := env.ClaudeAncestor(parent)
	if pid == 0 {
		pid = parent
	}
	if holder, err := secretredact.Hold(secretredact.Dir()); err == nil {
		defer holder.Close()
	}
	s := &Server{Env: env, ClaudePID: pid, Post: metadata.RequestContext, Out: os.Stdout}
	ln, err := s.Listen()
	if err != nil {
		fmt.Fprintln(os.Stderr, "bat channel: no socket for pushes:", err)
	} else {
		socket := env.ChannelSocket(pid)
		defer os.Remove(socket)
		defer ln.Close()
		go s.AcceptPushes(ln)
		signals := make(chan os.Signal, 1)
		signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
		go func() {
			<-signals
			ln.Close()
			os.Remove(socket)
			os.Exit(0)
		}()
	}
	return s.Serve(context.Background(), os.Stdin)
}
