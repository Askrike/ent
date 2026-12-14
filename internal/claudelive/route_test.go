package claudelive

import (
	"testing"
	"time"
)

func TestDecide(t *testing.T) {
	idle := 2 * time.Second
	cases := []struct {
		name   string
		s      Situation
		route  Route
		reason string
	}{
		{"busy waits", Situation{Kind: "person", Status: "busy", BoxRead: true, Channel: true}, RouteWait, ReasonWorking},
		{"background shell waits", Situation{Kind: "routine", Status: "shell", IdleFor: idle, BoxRead: true, Channel: true}, RouteWait, ReasonWorking},
		{"permission prompt waits", Situation{Kind: "routine", Status: "waiting", WaitingFor: "permission prompt", BoxRead: true, Channel: true}, RouteWait, ReasonPermission},
		{"just went idle waits", Situation{Kind: "routine", Status: "idle", IdleFor: 300 * time.Millisecond, BoxRead: true, Channel: true}, RouteWait, ReasonWorking},
		{"person, empty box, detached: paste", Situation{Kind: "person", Status: "idle", IdleFor: idle, BoxRead: true, Channel: true}, RoutePaste, ""},
		{"person, empty box, terminal attached: channel", Situation{Kind: "person", Status: "idle", IdleFor: idle, BoxRead: true, Attached: true, Channel: true}, RouteChannel, ""},
		{"person beside a draft: channel", Situation{Kind: "person", Status: "idle", IdleFor: idle, Draft: "half", BoxRead: true, Channel: true}, RouteChannel, ""},
		{"person, unreadable box: channel", Situation{Kind: "person", Status: "idle", IdleFor: idle, Channel: true}, RouteChannel, ""},
		{"routine with an empty box: channel", Situation{Kind: "routine", Status: "idle", IdleFor: idle, BoxRead: true, Channel: true}, RouteChannel, ""},
		{"slack beside a draft: channel", Situation{Kind: "slack", Status: "idle", IdleFor: idle, Draft: "half", BoxRead: true, Channel: true}, RouteChannel, ""},
		{"no channel, empty box, attached: paste", Situation{Kind: "routine", Status: "idle", IdleFor: idle, BoxRead: true, Attached: true}, RoutePaste, ""},
		{"no channel, draft: wait", Situation{Kind: "person", Status: "idle", IdleFor: idle, Draft: "half", BoxRead: true}, RouteWait, ReasonDraft},
		{"no channel, unreadable box: wait", Situation{Kind: "routine", Status: "idle", IdleFor: idle}, RouteWait, ReasonDraft},
		{"command, terminal attached: paste so Claude Code runs it", Situation{Kind: "person", Status: "idle", IdleFor: idle, BoxRead: true, Attached: true, Channel: true, Command: true}, RoutePaste, ""},
		{"command beside a draft: wait", Situation{Kind: "person", Status: "idle", IdleFor: idle, Draft: "half", BoxRead: true, Attached: true, Channel: true, Command: true}, RouteWait, ReasonDraft},
		{"routine command: paste", Situation{Kind: "routine", Status: "idle", IdleFor: idle, BoxRead: true, Channel: true, Command: true}, RoutePaste, ""},
	}
	for _, c := range cases {
		route, reason := Decide(c.s)
		if route != c.route || reason != c.reason {
			t.Errorf("%s: got %s %q, want %s %q", c.name, route, reason, c.route, c.reason)
		}
	}
}

func TestIsSlashCommand(t *testing.T) {
	for text, want := range map[string]bool{
		"/clear":                   true,
		"/compact keep the plan":   true,
		"  /model haiku":           true,
		"/plugin:review src":       true,
		"/home/user/a.txt explain": false,
		"explain /clear":           false,
		"//comment":                false,
		"/":                        false,
	} {
		if got := IsSlashCommand(text); got != want {
			t.Errorf("%q: got %v", text, got)
		}
	}
}
