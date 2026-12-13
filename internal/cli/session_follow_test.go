package cli

import (
	"testing"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
)

func TestFollowerMovesToTheSessionAClearStartedInTheSamePane(t *testing.T) {
	start := time.Date(2026, 12, 13, 4, 0, 0, 0, time.UTC)
	f := &sessionFollower{current: "old"}
	f.see([]api.ClaudeSession{{ID: "old", Running: true, Tmux: "%6", StartedAt: start}, {ID: "elsewhere", Running: true, Tmux: "%2", StartedAt: start.Add(time.Minute)}})
	f.see([]api.ClaudeSession{{ID: "old"}, {ID: "elsewhere", Running: true, Tmux: "%2", StartedAt: start.Add(time.Minute)}, {ID: "cleared", Running: true, Tmux: "%6", StartedAt: start.Add(2 * time.Minute)}})
	if f.current != "cleared" {
		t.Fatalf("followed %q", f.current)
	}
	f.see([]api.ClaudeSession{{ID: "cleared"}})
	if f.current != "cleared" {
		t.Fatalf("lost the session after it ended: %q", f.current)
	}
}

func TestFollowerStaysWithoutAPane(t *testing.T) {
	f := &sessionFollower{current: "old"}
	f.see([]api.ClaudeSession{{ID: "other", Running: true, Tmux: "%1", StartedAt: time.Now()}})
	if f.current != "old" {
		t.Fatalf("followed %q", f.current)
	}
}
