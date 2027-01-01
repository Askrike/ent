package server

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
)

func askingPlaceholder(id, pane string, startedAt time.Time) string {
	b, _ := json.Marshal(map[string]any{
		"id": id, "firstPrompt": "fix the tests", "startedAt": startedAt, "starting": true,
		"running": true, "working": false, "waiting": true, "tmux": pane,
		"waitingFor": "Detected a custom API key in your environment",
	})
	return string(b)
}

func TestSessionAskingAtStartupIsListedAsWaitingForAsLongAsItAsks(t *testing.T) {
	longAgo := time.Now().Add(-9 * time.Hour)
	out := strings.Join([]string{"", "live\n", "starting\n" + askingPlaceholder(sid, "%7", longAgo) + "\n"}, recordSeparator)
	sessions := parseSessionListing(out, api.Sandbox{ID: "sb1", Name: "home"})
	if len(sessions) != 1 {
		t.Fatalf("a session stuck on a startup question must not vanish after two minutes: got %+v", sessions)
	}
	s := sessions[0]
	if !s.Running || s.Working || !s.Waiting || !s.Starting || s.Tmux != "%7" || s.WaitingFor != "Detected a custom API key in your environment" || s.FirstPrompt != "fix the tests" {
		t.Fatalf("got %+v", s)
	}
}

func TestResumedSessionAskingAtStartupIsWaiting(t *testing.T) {
	out := strings.Join([]string{
		"",
		"file 10 1796660000 -home-user-app/" + sid + ".jsonl\n" + `{"type":"user","message":{"content":"hi"}}` + "\n",
		"live\n",
		"starting\n" + askingPlaceholder(sid, "%3", time.Now()) + "\n",
	}, recordSeparator)
	sessions := parseSessionListing(out, api.Sandbox{ID: "sb1", Name: "home"})
	if len(sessions) != 1 {
		t.Fatalf("got %+v", sessions)
	}
	if s := sessions[0]; !s.Running || s.Working || !s.Waiting || s.Tmux != "%3" {
		t.Fatalf("a resumed Claude asking before it starts shows the question: got %+v", s)
	}
}

func TestStartupQuestionWithoutAPaneIsNotWaiting(t *testing.T) {
	out := strings.Join([]string{"", "live\n", "starting\n" + askingPlaceholder(sid, "ent-x", time.Now().Add(-time.Hour)) + "\n"}, recordSeparator)
	if sessions := parseSessionListing(out, api.Sandbox{ID: "sb1", Name: "home"}); len(sessions) != 0 {
		t.Fatalf("got %+v", sessions)
	}
}

func TestParseLiveStatusesIncludesStartupQuestions(t *testing.T) {
	out := `{"pid":1,"sessionId":"d6a6c74a-d4da-43ea-9a2e-d181a7994429","status":"busy","tmux":"ent-d6a6c74a:@35.%35"}
` + askingPlaceholder(sid, "%7", time.Now()) + "\n" + askingPlaceholder("../../etc", "%8", time.Now()) + "\n"
	got := parseLiveStatuses(out)
	if len(got) != 2 || got[0].startup || !got[1].startup {
		t.Fatalf("got %+v", got)
	}
	if q := got[1]; q.SessionID != sid || q.Status != "waiting" || q.Tmux != "%7" || q.WaitingFor != "Detected a custom API key in your environment" {
		t.Fatalf("got %+v", q)
	}
}

func TestStartupQuestionsParseIntoAnswerableCards(t *testing.T) {
	for file, want := range map[string]struct{ title, selected, other string }{
		"testdata/startup-api-key.ansi":    {"Detected a custom API key in your environment", "No (recommended)", "Yes"},
		"testdata/startup-trust.ansi":      {"Accessing workspace:", "No, exit", "Yes, I trust this folder"},
		"testdata/startup-mcp-server.ansi": {"New MCP server found in this project: us-echo", "Continue without using this MCP server", "Use this MCP server"},
	} {
		screen, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		p := colourScreenPrompt(string(screen))
		if p.Title != want.title || len(p.Options) < 2 || strings.Contains(p.Question, "\x1b") {
			t.Fatalf("%s: got %+v", file, p)
		}
		labels := map[string]bool{}
		for _, o := range p.Options {
			labels[o.Label] = o.Selected
		}
		if !labels[want.selected] || labels[want.other] {
			t.Fatalf("%s: got %+v", file, p.Options)
		}
	}
}

type startupTmux struct {
	t    *testing.T
	home string
}

func newStartupTmux(t *testing.T) startupTmux {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	sockets, err := os.MkdirTemp("", "tmux")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(sockets) })
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_TMPDIR", sockets)
	t.Cleanup(func() { exec.Command("tmux", "kill-server").Run() })
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".cache", "ent", "sessions"), 0o755); err != nil {
		t.Fatal(err)
	}
	return startupTmux{t: t, home: home}
}

func (x startupTmux) pane(session string) string {
	x.t.Helper()
	out, err := exec.Command("tmux", "new-session", "-d", "-P", "-F", "#{pane_id}", "-s", session, "sleep 60").Output()
	if err != nil {
		x.t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func (x startupTmux) placeholder(id, content string) {
	x.t.Helper()
	if err := os.WriteFile(filepath.Join(x.home, ".cache", "ent", "sessions", id+".starting"), []byte(content), 0o600); err != nil {
		x.t.Fatal(err)
	}
}

func TestStartupQuestionScriptsTrustOnlyThePaneOfTheSessionsOwnTmuxSession(t *testing.T) {
	x := newStartupTmux(t)
	other := "99999999-0000-4000-8000-000000000000"
	own := x.pane("ent-" + sid[:8])
	foreign := x.pane("ent-" + other[:8])
	x.placeholder(sid, askingPlaceholder(sid, own, time.Now()))
	x.placeholder(other, askingPlaceholder(other, own, time.Now()))
	x.placeholder("77777777-0000-4000-8000-000000000000", `{"id":"77777777-0000-4000-8000-000000000000","firstPrompt":"still loading"}`)

	out, err := runScript(t, x.home, startupQuestionsScript)
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Split(strings.TrimSpace(string(out)), "\n"); len(lines) != 1 || !strings.Contains(lines[0], `"id":"`+sid+`"`) {
		t.Fatalf("only the question in its own session's pane is listed, a leftover pointing at another pane is not: got %q", out)
	}
	if out, _ := runScript(t, x.home, startupQuestionPaneScript(sid)); strings.TrimSpace(string(out)) != own {
		t.Fatalf("got %q, want %q", out, own)
	}
	if out, _ := runScript(t, x.home, startupQuestionPaneScript(other)); strings.TrimSpace(string(out)) != "" {
		t.Fatalf("a pane of another session is never answered into: got %q (foreign pane %s)", out, foreign)
	}
	exec.Command("tmux", "kill-session", "-t", "=ent-"+sid[:8]).Run()
	if out, _ := runScript(t, x.home, startupQuestionsScript); strings.TrimSpace(string(out)) != "" {
		t.Fatalf("once Claude's pane is gone, nothing is waiting: got %q", out)
	}
}

func TestResumeLeavesASessionThatIsStillStartingAlone(t *testing.T) {
	x := newStartupTmux(t)
	x.pane("ent-" + sid[:8])
	cmd := exec.Command("bash", "-c", sessionResumeScript(sid, "hello", "", ""))
	cmd.Env = append(os.Environ(), "HOME="+x.home)
	err := cmd.Run()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != exitSessionRunning {
		t.Fatalf("a message for a Claude still asking its startup question must wait, not start a second Claude: got %v", err)
	}
}

func TestSessionScriptsAnswerAndWatchClaudesStartup(t *testing.T) {
	for name, script := range map[string]string{
		"start":  sessionStartScript(sid, "/home/user", "hi", launchOptions{}, []byte("{}")),
		"resume": sessionResumeScript(sid, "hi", "", ""),
	} {
		prepare := strings.Index(script, "ent-agent session prepare")
		watch := strings.Index(script, "ent-agent session await-start "+sid)
		launch := strings.Index(script, "claude ")
		if prepare < 0 || watch < 0 || prepare > launch || watch > launch {
			t.Fatalf("%s: the API key question is answered and the startup watched before Claude runs:\n%s", name, script)
		}
		if !strings.Contains(script, `|| { sleep 90; rm -f "$state/`+sid+`.starting"; }`) {
			t.Fatalf("%s: an older ent-agent still clears the placeholder", name)
		}
	}
}

func TestSessionListingAndPushScriptsReportAStartupQuestion(t *testing.T) {
	x := newStartupTmux(t)
	pane := x.pane("ent-" + sid[:8])
	x.placeholder(sid, askingPlaceholder(sid, pane, time.Now().Add(-time.Hour)))
	out, err := runScript(t, x.home, sessionListScript)
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	sessions := parseSessionListing(string(out), api.Sandbox{ID: "sb1", Name: "home"})
	if len(sessions) != 1 || !sessions[0].Waiting || sessions[0].Tmux != pane {
		t.Fatalf("got %+v", sessions)
	}
	out, err = runScript(t, x.home, liveSessionsScript)
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if found := parseLiveStatuses(string(out)); len(found) != 1 || !found[0].startup || found[0].Tmux != pane {
		t.Fatalf("got %+v", found)
	}
}

func TestStoppingASessionAskingAtStartupClosesOnlyItsOwnTmuxSession(t *testing.T) {
	x := newStartupTmux(t)
	other := "99999999-0000-4000-8000-000000000000"
	own := x.pane("ent-" + sid[:8])
	x.pane("ent-" + other[:8])
	x.placeholder(sid, askingPlaceholder(sid, own, time.Now()))
	x.placeholder(other, askingPlaceholder(other, own, time.Now()))

	if out, err := runScript(t, x.home, stopSessionScript(other)); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if exec.Command("tmux", "has-session", "-t", "=ent-"+sid[:8]).Run() != nil {
		t.Fatal("a placeholder pointing at another session's pane must not close it")
	}
	if out, err := runScript(t, x.home, archiveSessionScript(sid)); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if exec.Command("tmux", "has-session", "-t", "=ent-"+sid[:8]).Run() == nil {
		t.Fatal("archiving a session stuck on its startup question leaves its Claude asking")
	}
	if exec.Command("tmux", "has-session", "-t", "=ent-"+other[:8]).Run() != nil {
		t.Fatal("another session's tmux session was closed")
	}
	if _, err := os.Stat(filepath.Join(x.home, ".cache", "ent", "sessions", sid+".starting")); !os.IsNotExist(err) {
		t.Fatalf("the question's placeholder is left behind: %v", err)
	}
	if out, _ := runScript(t, x.home, startupQuestionsScript); strings.Contains(string(out), sid) {
		t.Fatalf("still listed as asking: %s", out)
	}
}
