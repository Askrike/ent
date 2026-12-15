package claudelive

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

type fakeMachine struct {
	t   *testing.T
	env Env
}

func newFakeMachine(t *testing.T) *fakeMachine {
	dir := t.TempDir()
	env := Env{Home: filepath.Join(dir, "home"), Proc: filepath.Join(dir, "proc")}
	for _, d := range []string{env.sessionsDir(), env.Proc} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return &fakeMachine{t: t, env: env}
}

func (m *fakeMachine) write(path, content string) {
	m.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		m.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		m.t.Fatal(err)
	}
}

func (m *fakeMachine) process(pid, ppid int, comm string) {
	dir := filepath.Join(m.env.Proc, fmt.Sprint(pid))
	m.write(filepath.Join(dir, "stat"), fmt.Sprintf("%d (%s) S %d 1 1 0 -1", pid, comm, ppid))
	m.write(filepath.Join(dir, "comm"), comm+"\n")
	m.write(filepath.Join(dir, "cmdline"), comm+"\x00--channels\x00plugin:ent@ent\x00")
}

func (m *fakeMachine) session(pid int, body string) {
	m.write(m.env.SessionFile(pid), body)
}

func TestClaudeAncestorWalksToTheSessionOwner(t *testing.T) {
	m := newFakeMachine(t)
	m.process(100, 1, "tmux: server")
	m.process(200, 100, "claude")
	m.process(300, 200, "sh")
	m.process(400, 300, "ent-agent")
	m.session(200, `{"pid":200,"sessionId":"abc"}`)
	if got := m.env.ClaudeAncestor(400); got != 200 {
		t.Fatalf("from the hook: got %d, want 200", got)
	}
	if got := m.env.ClaudeAncestor(200); got != 200 {
		t.Fatalf("from claude itself: got %d", got)
	}
	if got := m.env.ClaudeAncestor(100); got != 0 {
		t.Fatalf("outside claude: got %d", got)
	}
}

func TestClaudeAncestorFallsBackToTheProcessName(t *testing.T) {
	m := newFakeMachine(t)
	m.process(200, 1, "claude")
	m.process(300, 200, "ent-agent")
	if got := m.env.ClaudeAncestor(300); got != 200 {
		t.Fatalf("got %d, want 200 before the session file exists", got)
	}
}

func TestClaudeAncestorSurvivesParenthesesInNames(t *testing.T) {
	m := newFakeMachine(t)
	m.process(200, 1, "claude")
	m.write(filepath.Join(m.env.Proc, "300", "stat"), "300 (odd) name)) S 200 1 1")
	m.session(200, `{"pid":200,"sessionId":"abc"}`)
	if got := m.env.ClaudeAncestor(300); got != 200 {
		t.Fatalf("got %d", got)
	}
}

func TestFindLiveSkipsDeadProcesses(t *testing.T) {
	m := newFakeMachine(t)
	m.session(10, `{"pid":10,"sessionId":"same"}`)
	m.session(20, `{"pid":20,"sessionId":"same","status":"idle","tmux":"ent-1234:@3.%7"}`)
	m.process(20, 1, "claude")
	s, ok := m.env.FindLive("same")
	if !ok || s.PID != 20 {
		t.Fatalf("got %+v %v", s, ok)
	}
	if s.Pane() != "%7" || s.TmuxSession() != "ent-1234" {
		t.Fatalf("pane %q session %q", s.Pane(), s.TmuxSession())
	}
	if _, ok := m.env.FindLive("other"); ok {
		t.Fatal("found a session that isn't there")
	}
}
