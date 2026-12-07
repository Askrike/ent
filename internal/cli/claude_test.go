package cli

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
)

func TestFindSession(t *testing.T) {
	sessions := []api.ClaudeSession{{ID: "aaaa1111-0000"}, {ID: "aaaa2222-0000"}, {ID: "bbbb3333-0000"}}
	if s, err := findSession(sessions, "bbbb"); err != nil || s.ID != "bbbb3333-0000" {
		t.Fatalf("unique prefix: %v %v", s, err)
	}
	if _, err := findSession(sessions, "aaaa"); err == nil || !strings.Contains(err.Error(), "2 sessions") {
		t.Fatalf("ambiguous prefix: %v", err)
	}
	if _, err := findSession(sessions, "cccc"); err == nil {
		t.Fatal("unknown prefix should fail")
	}
}

func TestSessionStatus(t *testing.T) {
	cases := map[string]api.ClaudeSession{
		"◐ waiting": {Running: true, Waiting: true},
		"● working": {Running: true, Working: true},
		"○ idle":    {Running: true},
		"  ended":   {},
	}
	for want, s := range cases {
		if got := sessionStatus(s); got != want {
			t.Errorf("%+v: got %q want %q", s, got, want)
		}
	}
}

func TestSessionLabel(t *testing.T) {
	s := api.ClaudeSession{Title: "Fix login", Cwd: "/home/user/app", UpdatedAt: time.Now(), SandboxName: "salty-sloop", Running: true}
	label := sessionLabel(s, true)
	for _, part := range []string{"Fix login", "~/app", "salty-sloop", "idle"} {
		if !strings.Contains(label, part) {
			t.Errorf("label %q is missing %q", label, part)
		}
	}
	if strings.Contains(sessionLabel(s, false), "salty-sloop") {
		t.Error("sandbox name shown without --all")
	}
}

func TestInTmuxQuotesClaudeArgs(t *testing.T) {
	argv := inTmux("0123456789ab-cdef", []string{"--session-id", "x", "it's a prompt"})
	if argv[0] != "tmux" || argv[4] != "bat-01234567" {
		t.Fatalf("unexpected tmux argv: %v", argv)
	}
	script := argv[5]
	want := `bash -l -c 'exec '\''claude'\'' '\''--permission-mode'\'' '\''auto'\'' '\''--session-id'\'' '\''x'\'' '\''it'\''\'\'''\''s a prompt'\'''`
	if script != want {
		t.Fatalf("script\n got %s\nwant %s", script, want)
	}
}

func TestSplitKeys(t *testing.T) {
	got := splitKeys([]byte("\x1b[B\x1b[B\rq\x1bOA\x1b"))
	want := []string{"\x1b[B", "\x1b[B", "\r", "q", "\x1bOA", "\x1b"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestShortDir(t *testing.T) {
	for in, want := range map[string]string{"/home/user": "~", "/home/user/app": "~/app", "/srv/x": "/srv/x", "": ""} {
		if got := shortDir(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}
