package cli

import (
	"context"
	"sync"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/client"
)

const sessionFollowEvery = 10 * time.Second

type sessionFollower struct {
	mu      sync.Mutex
	current string
	pane    string
	since   time.Time
}

func followSession(ctx context.Context, c *client.Client, sandbox, id string) (func() string, func()) {
	ctx, cancel := context.WithCancel(ctx)
	f := &sessionFollower{current: id}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(sessionFollowEvery):
			}
			listCtx, stop := context.WithTimeout(ctx, 5*time.Second)
			sessions, err := c.ListSessions(listCtx, sandbox)
			stop()
			if err == nil {
				f.see(sessions)
			}
		}
	}()
	return func() string {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.current
		}, func() {
			cancel()
			<-done
		}
}

func (f *sessionFollower) see(sessions []api.ClaudeSession) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range sessions {
		if s.ID == f.current && s.Running && s.Tmux != "" {
			f.pane, f.since = s.Tmux, s.StartedAt
			return
		}
	}
	if f.pane == "" {
		return
	}
	for _, s := range sessions {
		if s.Running && s.Tmux == f.pane && s.StartedAt.After(f.since) {
			f.current, f.since = s.ID, s.StartedAt
		}
	}
}
