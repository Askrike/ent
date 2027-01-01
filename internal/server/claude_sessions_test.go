package server

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const sid = "28186a11-83d9-4667-9de4-dba63abcf8c4"

func TestParseSessionListing(t *testing.T) {
	out := strings.Join([]string{
		"",
		"file 1234 1796660000 -home-user-app/" + sid + ".jsonl\n" +
			`{"type":"user","isMeta":true,"cwd":"/home/user/app","timestamp":"2026-12-07T10:00:00Z","message":{"role":"user","content":"meta"}}` + "\n" +
			`{"type":"user","cwd":"/home/user/app","timestamp":"2026-12-07T10:00:01Z","message":{"role":"user","content":"fix   the\nflaky test"}}` + "\n" +
			`{"type":"ai-title","aiTitle":"Fix flaky test"}` + "\n" +
			`{"type":"last-prompt","lastPrompt":"also run with -race"}` + "\n" +
			`{"type":"assistant","cwd":"/home/user/app/sub","message":{"model":"claude-opus-5-5","content":[{"type":"text","text":"All green."},{"type":"tool_use","id":"t1","name":"Bash","input":{}}]}}` + "\n" +
			`{"type":"assistant","message":{"model":"<synthetic>","content":[{"type":"tool_use","id":"t2","name":"Bash","input":{}}]}}` + "\n" +
			`{"type":"assistant","message":{"model":"<synthetic>","stop_reason":"stop_sequence","content":[{"type":"text","text":"No response requested."}]}}` + "\n",
		"file 10 1796650000 -home-user/not-a-session.jsonl\n",
		"live\n" + `{"pid":1953,"sessionId":"` + sid + `","cwd":"/home/user/app","status":"busy","tmux":"claude:@0.%0"}` + "\n",
	}, recordSeparator)
	sessions := parseSessionListing(out, api.Sandbox{ID: "sb1", Name: "home"})
	if len(sessions) != 1 {
		t.Fatalf("got %d sessions", len(sessions))
	}
	s := sessions[0]
	if s.ID != sid || s.SandboxName != "home" || s.Title != "Fix flaky test" || s.Cwd != "/home/user/app" {
		t.Fatalf("unexpected session %+v", s)
	}
	if s.FirstPrompt != "fix the flaky test" || s.LastPrompt != "also run with -race" || s.LastMessage != "All green." {
		t.Fatalf("unexpected text %+v", s)
	}
	if s.Model != "claude-opus-5-5" || !s.Running || !s.Working || s.Size != 1234 {
		t.Fatalf("unexpected state %+v", s)
	}
	if s.StartedAt.Format("15:04:05") != "10:00:00" {
		t.Fatalf("started at %v", s.StartedAt)
	}
}

func TestSessionIsUpdatedAtItsLastMessageNotItsFileTime(t *testing.T) {
	out := strings.Join([]string{
		"",
		"file 10 1796660000 -home-user-app/" + sid + ".jsonl\n" +
			`{"type":"user","timestamp":"2026-12-07T10:00:00Z","message":{"content":"first"}}` + "\n" +
			`{"type":"assistant","timestamp":"2026-12-07T10:05:00Z","message":{"content":[{"type":"text","text":"done"}]}}` + "\n" +
			`{"type":"user","timestamp":"2026-12-07T10:09:00Z","message":{"content":[{"type":"tool_result","tool_use_id":"t1"}]}}` + "\n" +
			`{"type":"user","isMeta":true,"timestamp":"2026-12-07T10:10:00Z","message":{"content":"meta"}}` + "\n" +
			`{"type":"user","timestamp":"2026-12-07T10:07:00Z","message":{"content":"second"}}` + "\n",
		"file 10 1796650000 -home-user-app/" + strings.Replace(sid, "2", "3", 1) + ".jsonl\n",
	}, recordSeparator)
	sessions := parseSessionListing(out, api.Sandbox{ID: "sb1", Name: "home"})
	if len(sessions) != 2 {
		t.Fatalf("got %d sessions", len(sessions))
	}
	if got := sessions[0].UpdatedAt.Format(time.RFC3339); got != "2026-12-07T10:07:00Z" {
		t.Fatalf("updated at %s", got)
	}
	if got := sessions[1].UpdatedAt.Unix(); got != 1796650000 {
		t.Fatalf("session without messages updated at %d", got)
	}
}

func TestWaitingSessionIsNotWorking(t *testing.T) {
	out := strings.Join([]string{
		"",
		"file 10 1796660000 -home-user-app/" + sid + ".jsonl\n" + `{"type":"user","message":{"content":"hi"}}` + "\n",
		"live\n" + `{"pid":1,"sessionId":"` + sid + `","status":"waiting","waitingFor":"input needed","tmux":"x:@0.%0"}` + "\n",
	}, recordSeparator)
	sessions := parseSessionListing(out, api.Sandbox{ID: "sb1", Name: "home"})
	if len(sessions) != 1 || !sessions[0].Running || sessions[0].Working || !sessions[0].Waiting || sessions[0].WaitingFor != "input needed" {
		t.Fatalf("unexpected session %+v", sessions)
	}
}

func TestTranscriptEvents(t *testing.T) {
	cases := []struct {
		line  string
		kinds []api.SessionEventKind
	}{
		{`{"type":"user","uuid":"u1","message":{"content":"hello"}}`, []api.SessionEventKind{api.SessionUser}},
		{`{"type":"user","uuid":"u2","isMeta":true,"message":{"content":"hidden"}}`, nil},
		{`{"type":"user","uuid":"u3","message":{"content":"<system-reminder>x</system-reminder>"}}`, nil},
		{`{"type":"user","uuid":"u4","message":{"content":[{"type":"text","text":"[Request interrupted by user]"}]}}`, []api.SessionEventKind{api.SessionNotice}},
		{`{"type":"user","uuid":"u5","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"text","text":"ok"}],"is_error":true}]}}`, []api.SessionEventKind{api.SessionToolResult}},
		{`{"type":"assistant","uuid":"a1","message":{"content":[{"type":"thinking","thinking":""},{"type":"text","text":"Done"},{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"ls"}}]}}`, []api.SessionEventKind{api.SessionAssistant, api.SessionToolUse}},
		{`{"type":"assistant","uuid":"a2","isSidechain":true,"message":{"content":[{"type":"text","text":"sub"}]}}`, nil},
		{`{"type":"system","subtype":"compact_boundary","uuid":"s1"}`, []api.SessionEventKind{api.SessionNotice}},
		{`{"type":"user","uuid":"u6","message":{"content":"<command-name>/model</command-name><command-args>opus</command-args>"}}`, []api.SessionEventKind{api.SessionUser}},
		{`{"type":"queue-operation","operation":"enqueue","timestamp":"2026-12-07T10:00:00Z","content":"also fix the footer"}`, []api.SessionEventKind{api.SessionQueued}},
		{`{"type":"queue-operation","operation":"dequeue","timestamp":"2026-12-07T10:00:01Z"}`, []api.SessionEventKind{api.SessionDequeued}},
		{`{"type":"queue-operation","operation":"remove","timestamp":"2026-12-07T10:00:02Z","content":"x"}`, []api.SessionEventKind{api.SessionUnqueued}},
		{`{"type":"queue-operation","operation":"other"}`, nil},
		{`not json`, nil},
	}
	for _, c := range cases {
		events := transcriptEvents([]byte(c.line))
		if len(events) != len(c.kinds) {
			t.Fatalf("%s: got %d events", c.line, len(events))
		}
		for i, e := range events {
			if e.Kind != c.kinds[i] {
				t.Fatalf("%s: event %d is %s", c.line, i, e.Kind)
			}
		}
	}
	tool := transcriptEvents([]byte(`{"type":"user","uuid":"u5","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"boom","is_error":true}]}}`))[0]
	if tool.ToolUseID != "t1" || !tool.IsError || tool.Text != "boom" || tool.ID != "u5:0" {
		t.Fatalf("unexpected tool result %+v", tool)
	}
	queued := transcriptEvents([]byte(`{"type":"queue-operation","operation":"enqueue","timestamp":"2026-12-07T10:00:03Z","content":"<channel source=\"plugin:ent:ent\" msg_id=\"msgabc\" kind=\"person\" sender=\"ann\">\nhi\n</channel>"}`))[0]
	if queued.From == nil || queued.From.MessageID != "msgabc" || queued.From.Kind != "person" || queued.Text != "" {
		t.Fatalf("a queued channel message should carry its message id: %+v", queued)
	}
	cmd := transcriptEvents([]byte(`{"type":"user","uuid":"u6","message":{"content":"<command-name>/model</command-name><command-args>opus</command-args>"}}`))[0]
	if cmd.Text != "/model opus" {
		t.Fatalf("command text %q", cmd.Text)
	}
}

func TestLongToolResultIsTruncated(t *testing.T) {
	long := strings.Repeat("å", sessionToolLimit)
	e := transcriptEvents([]byte(`{"type":"user","uuid":"u","message":{"content":[{"type":"tool_result","tool_use_id":"t","content":"` + long + `"}]}}`))[0]
	if !e.Truncated || len(e.Text) > sessionToolLimit+len("…") || !strings.HasSuffix(e.Text, "…") {
		t.Fatalf("not truncated cleanly: %d bytes", len(e.Text))
	}
}

func TestAbsorbedQueuedPromptBecomesAUserMessage(t *testing.T) {
	human := `{"type":"attachment","uuid":"5121ef79","timestamp":"2026-12-07T19:28:04.853Z","attachment":{"type":"queued_command","prompt":"also say hi afterwards","commandMode":"prompt","origin":{"kind":"human"}}}`
	events := transcriptEvents([]byte(human))
	if len(events) != 1 || events[0].Kind != api.SessionUser || events[0].Text != "also say hi afterwards" || events[0].ID != "5121ef79:0" {
		t.Fatalf("human queued command: %+v", events)
	}
	system := `{"type":"attachment","uuid":"6","attachment":{"type":"queued_command","prompt":"<task-notification>x</task-notification>","commandMode":"task-notification","origin":{"kind":"task-notification"}}}`
	if got := transcriptEvents([]byte(system)); got != nil {
		t.Fatalf("system queued command leaked: %+v", got)
	}
	other := `{"type":"attachment","uuid":"7","attachment":{"type":"hook_success"}}`
	if got := transcriptEvents([]byte(other)); got != nil {
		t.Fatalf("other attachment leaked: %+v", got)
	}
}

func TestQueueEventsHideSystemText(t *testing.T) {
	e := transcriptEvents([]byte(`{"type":"queue-operation","operation":"enqueue","timestamp":"2026-12-07T10:00:00Z","content":"<task-notification>x</task-notification>"}`))[0]
	if e.Text != "" {
		t.Fatalf("system queue text leaked: %q", e.Text)
	}
}

func TestImagesAreForwarded(t *testing.T) {
	user := transcriptEvents([]byte(`{"type":"user","uuid":"abcdef12","message":{"content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAAA"}}]}}`))[0]
	if len(user.Images) != 1 || user.Images[0].MediaType != "image/png" || user.Images[0].Data != "AAAA" || user.Images[0].Ref != "abcdef12:0" || user.Text != "" {
		t.Fatalf("user image %+v", user)
	}
	result := transcriptEvents([]byte(`{"type":"user","uuid":"abcdef12","message":{"content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAAA"}},{"type":"tool_result","tool_use_id":"t","content":[{"type":"text","text":"shot"},{"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":"BBBB"}}]}]}}`))
	if len(result) != 2 || len(result[1].Images) != 1 || result[1].Text != "shot\n[image]" || result[1].Images[0].Ref != "abcdef12:1" {
		t.Fatalf("result image %+v", result)
	}
	huge := strings.Repeat("A", sessionImageLimit+4)
	big := transcriptEvents([]byte(`{"type":"user","uuid":"abcdef12","message":{"content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + huge + `"}}]}}`))[0]
	if len(big.Images) != 1 || big.Images[0].Data != "" || big.Images[0].Size < sessionImageLimit/2 || big.Images[0].Ref != "abcdef12:0" {
		t.Fatalf("oversized image should be a reference: %+v", big.Images)
	}
	if bad := transcriptEvents([]byte(`{"type":"user","uuid":"abcdef12","message":{"content":[{"type":"image","source":{"type":"url","url":"x"}}]}}`))[0]; bad.Text != "[image]" || len(bad.Images) != 0 {
		t.Fatalf("non-base64 image: %+v", bad)
	}
}

func TestBacklogImagesAreSentByReference(t *testing.T) {
	events := transcriptEvents([]byte(`{"type":"user","uuid":"abcdef12","message":{"content":[{"type":"text","text":"look"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAAA"}}]}}`))
	slim := imagesByReference(events)
	if slim[0].Text != "look" || len(slim[1].Images) != 1 {
		t.Fatalf("events %+v", slim)
	}
	if image := slim[1].Images[0]; image.Data != "" || !image.Preview || image.Ref != "abcdef12:0" || image.Size != 3 {
		t.Fatalf("image %+v", image)
	}
	huge := strings.Repeat("A", sessionImageLimit+4)
	big := imagesByReference(transcriptEvents([]byte(`{"type":"user","uuid":"abcdef12","message":{"content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + huge + `"}}]}}`)))
	if image := big[0].Images[0]; image.Preview {
		t.Fatalf("an image too large to preview stays click-to-load: %+v", image)
	}
}

func TestImageRefPattern(t *testing.T) {
	for ref, want := range map[string]bool{"abcdef12-3456:0": true, "abcdef12:12": true, "abc:0": false, "abcdef12:x": false, "abcdef12:0;rm": false, "abcdef12": false} {
		if imageRefPattern.MatchString(ref) != want {
			t.Fatalf("ref %q", ref)
		}
	}
}

func installFakeClaude(t *testing.T, bin, claude string) {
	t.Helper()
	agent := "#!/bin/sh\n[ \"$1\" = channel-flag ] && echo '--channels plugin:ent@ent'\n"
	for name, script := range map[string]string{"claude": claude, "ent-agent": agent} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func runScript(t *testing.T, home, script string) ([]byte, error) {
	t.Helper()
	cmd := exec.Command("bash", "-c", script)
	cmd.Env = append(os.Environ(), "HOME="+home)
	return cmd.Output()
}

func TestSessionImageScriptExtractsTheRightImage(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not installed")
	}
	home := t.TempDir()
	dir := filepath.Join(home, ".claude", "projects", "-work")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	first := base64.StdEncoding.EncodeToString([]byte("first-bytes"))
	second := base64.StdEncoding.EncodeToString([]byte("second-bytes"))
	line := `{"type":"user","uuid":"abcdef12-0000","parentUuid":"fedcba98-1111","message":{"content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + first + `"}},{"type":"tool_result","tool_use_id":"t","content":[{"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":"` + second + `"}}]}]}}`
	other := `{"type":"user","uuid":"fedcba98-1111","message":{"content":"hi"}}`
	if err := os.WriteFile(filepath.Join(dir, "11112222-3333.jsonl"), []byte(other+"\n"+line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runScript(t, home, sessionImageScript("11112222-3333", "abcdef12-0000", "1"))
	if err != nil || string(out) != "image/jpeg\nsecond-bytes" {
		t.Fatalf("got %q err %v", out, err)
	}
	out, err = runScript(t, home, sessionImageScript("11112222-3333", "abcdef12-0000", "0"))
	if err != nil || string(out) != "image/png\nfirst-bytes" {
		t.Fatalf("got %q err %v", out, err)
	}
	if _, err := runScript(t, home, sessionImageScript("11112222-3333", "abcdef12-0000", "2")); err == nil {
		t.Fatal("missing ordinal should fail")
	}
	if _, err := runScript(t, home, sessionImageScript("11112222-3333", "00000000-0000", "0")); err == nil {
		t.Fatal("unknown uuid should fail")
	}
	if _, err := runScript(t, home, sessionImageScript("99999999-9999", "abcdef12-0000", "0")); err == nil {
		t.Fatal("unknown session should fail")
	}
}

func startTmux(t *testing.T, name, command string) string {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	socket := filepath.Join(t.TempDir(), "tmux.sock")
	t.Setenv("TMUX_TMPDIR", filepath.Dir(socket))
	t.Setenv("TMUX", "")
	if out, err := exec.Command("tmux", "-f", "/dev/null", "new-session", "-d", "-s", name, "-x", "100", "-y", "20", command).CombinedOutput(); err != nil {
		t.Skipf("cannot start tmux: %v %s", err, out)
	}
	t.Cleanup(func() { exec.Command("tmux", "kill-server").Run() })
	out, err := exec.Command("tmux", "list-panes", "-t", name, "-F", "#{pane_id}").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func paneText(t *testing.T, pane string) string {
	t.Helper()
	out, err := exec.Command("tmux", "capture-pane", "-p", "-t", pane).Output()
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func waitForPane(t *testing.T, pane, want string) {
	t.Helper()
	for i := 0; i < 40; i++ {
		if strings.Contains(paneText(t, pane), want) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("pane never showed %q:\n%s", want, paneText(t, pane))
}

func TestTmuxPasteTypesMultilineTextAndSubmits(t *testing.T) {
	pane := startTmux(t, "paste", `bash -c 'while IFS= read -r line; do echo "GOT:$line"; done'`)
	time.Sleep(300 * time.Millisecond)
	if out, err := runScript(t, "/tmp", tmuxPasteScript(pane, "hello wörld 'quoted' $HOME")); err != nil {
		t.Fatalf("paste failed: %v %s", err, out)
	}
	waitForPane(t, pane, "GOT:hello wörld 'quoted' $HOME")
}

func TestTmuxKeysReachThePane(t *testing.T) {
	pane := startTmux(t, "keys", `bash -c 'read -rsn1 a; read -rsn1 b; read -rsn3 c; echo "A=$a B=$b C=$(printf %s "$c" | od -An -c | tr -d " ")"; sleep 5'`)
	time.Sleep(300 * time.Millisecond)
	if out, err := runScript(t, "/tmp", tmuxKeysScript(pane, []string{"2", "y", "Right"})); err != nil {
		t.Fatalf("keys failed: %v %s", err, out)
	}
	waitForPane(t, pane, `A=2 B=y C=033[C`)
}

func TestValidKey(t *testing.T) {
	for key, want := range map[string]bool{"Escape": true, "3": true, "y": true, "C-c": false, "a": false, "10": false, "Enter; rm": false} {
		if validKey(key) != want {
			t.Fatalf("validKey(%q) = %v", key, !want)
		}
	}
	if got := tmuxKeysScript("%1", []string{"2", "Enter"}); !strings.Contains(got, "send-keys -t '%1' 2") || !strings.Contains(got, "sleep") {
		t.Fatalf("unexpected script %q", got)
	}
}

func TestTmuxPane(t *testing.T) {
	for in, want := range map[string]string{"claude:@0.%0": "%0", "": "", "x:@1.%12": "%12", "%3;rm": ""} {
		if got := tmuxPane(in); got != want {
			t.Fatalf("tmuxPane(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSessionResumeScriptRelaunchesInTranscriptFolder(t *testing.T) {
	for _, tool := range []string{"python3", "tmux"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not installed")
		}
	}
	home := t.TempDir()
	work := filepath.Join(home, "work")
	bin := filepath.Join(home, "bin")
	projects := filepath.Join(home, ".claude", "projects", "-work")
	for _, dir := range []string{work, bin, projects} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	transcript := `{"type":"user","cwd":"` + work + `","message":{"content":"hi"}}` + "\n"
	if err := os.WriteFile(filepath.Join(projects, sid+".jsonl"), []byte(transcript), 0o600); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(home, "marker")
	stub := "#!/bin/sh\necho \"$PWD $*\" > " + marker + "\n"
	installFakeClaude(t, bin, stub)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("TMUX", "")
	sockets, err := os.MkdirTemp("", "tmux")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(sockets) })
	t.Setenv("TMUX_TMPDIR", sockets)
	t.Cleanup(func() { exec.Command("tmux", "kill-server").Run() })

	if _, err := runScript(t, home, sessionResumeScript(sid, "", "", "")); err != nil {
		t.Fatalf("resume failed: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		got, err := os.ReadFile(marker)
		if err == nil && len(got) > 0 {
			if want := work + " --resume " + sid + " --channels plugin:ent@ent\n"; string(got) != want {
				t.Fatalf("got %q want %q", got, want)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("claude was never launched")
		}
		time.Sleep(100 * time.Millisecond)
	}
	config, err := os.ReadFile(filepath.Join(home, ".claude.json"))
	if err != nil || !strings.Contains(string(config), `"hasTrustDialogAccepted": true`) {
		t.Fatalf("folder not trusted: %v %s", err, config)
	}

	cmd := exec.Command("bash", "-c", sessionResumeScript("99999999-9999", "", "", ""))
	cmd.Env = append(os.Environ(), "HOME="+home)
	err = cmd.Run()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != exitSessionMissing {
		t.Fatalf("unknown session should exit %d, got %v", exitSessionMissing, err)
	}
}

func TestStartingSessionIsListedUntilItsTranscriptExists(t *testing.T) {
	other := "99999999-0000-4000-8000-000000000000"
	stale := "88888888-0000-4000-8000-000000000000"
	fresh := time.Now().UTC().Format(time.RFC3339)
	out := strings.Join([]string{
		"",
		"file 10 1796660000 -home-user-app/" + sid + ".jsonl\n" + `{"type":"user","message":{"content":"hi"}}` + "\n",
		"live\n",
		"starting\n" + `{"id":"` + sid + `","firstPrompt":"hi","startedAt":"` + fresh + `"}` + "\n" +
			`{"id":"` + other + `","cwd":"/home/user/app","firstPrompt":"fix it","model":"opus","startedAt":"` + fresh + `"}` + "\n" +
			`{"id":"` + stale + `","firstPrompt":"never launched","startedAt":"2026-01-01T00:00:00Z"}` + "\n" + "not json\n",
	}, recordSeparator)
	sessions := parseSessionListing(out, api.Sandbox{ID: "sb1", Name: "home"})
	if len(sessions) != 2 {
		t.Fatalf("got %d sessions: %+v", len(sessions), sessions)
	}
	if sessions[0].ID != sid || sessions[0].Starting {
		t.Fatalf("transcript session replaced by placeholder: %+v", sessions[0])
	}
	s := sessions[1]
	if s.ID != other || !s.Starting || !s.Running || !s.Working || s.SandboxName != "home" || s.FirstPrompt != "fix it" || s.Cwd != "/home/user/app" {
		t.Fatalf("unexpected placeholder %+v", s)
	}
}

func TestOversizedTranscriptLineIsSkippedWhole(t *testing.T) {
	huge := `{"type":"user","message":{"content":"` + strings.Repeat("x", sessionMaxLineBytes) + `"}}`
	next := `{"type":"user","message":{"content":"after"}}`
	r := bufio.NewReaderSize(strings.NewReader(huge+"\n"+next+"\n"), 1<<20)
	first, err := readLongLine(r)
	if err != nil || len(first) != 0 {
		t.Fatalf("oversized line: got %d bytes, err %v; want it skipped", len(first), err)
	}
	second, err := readLongLine(r)
	if err != nil || string(second) != next {
		t.Fatalf("line after the oversized one: got %q, err %v", second, err)
	}
}

func TestSelfClosingNoticeDoesNotNeedInput(t *testing.T) {
	waiting := `{"pid":1953,"sessionId":"` + sid + `","status":"waiting","waitingFor":"dialog open","tmux":"ent-x:@0.%0"}`
	listing := func(extra ...string) api.ClaudeSession {
		parts := append([]string{"", "file 10 1796660000 -home-user/" + sid + ".jsonl\n", "live\n" + waiting + "\n"}, extra...)
		return parseSessionListing(strings.Join(parts, recordSeparator), api.Sandbox{ID: "sb1", Name: "home"})[0]
	}
	if s := listing(); !s.Waiting {
		t.Fatal("a real dialog should need input")
	}
	if s := listing("notices\n" + sid + "\n"); s.Waiting || s.Working || !s.Running {
		t.Fatalf("a notice that closes on its own needs input: %+v", s)
	}
}

func replayBranches(t *testing.T, raw []string) (removedAt map[string][]string, visible []string) {
	t.Helper()
	branches := newBranchTracker()
	removedAt = map[string][]string{}
	shown := map[string]string{}
	var order []string
	for _, text := range raw {
		var line transcriptLine
		if err := json.Unmarshal([]byte(text), &line); err != nil {
			t.Fatal(err)
		}
		events := lineEvents(line)
		if removed := branches.observe(line, events); len(removed) > 0 {
			removedAt[line.UUID] = removed
			for _, id := range removed {
				delete(shown, id)
			}
		}
		for _, e := range events {
			if e.Text != "" {
				id := strings.SplitN(e.ID, ":", 2)[0]
				if _, ok := shown[id]; !ok {
					order = append(order, id)
				}
				shown[id] = e.Text
			}
		}
	}
	for _, id := range order {
		if text, ok := shown[id]; ok {
			visible = append(visible, text)
		}
	}
	return removedAt, visible
}

func TestRewindDropsTheAbandonedBranchFromTheStream(t *testing.T) {
	data, err := os.ReadFile("testdata/transcript-rewind.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	removedAt, visible := replayBranches(t, strings.Split(strings.TrimSpace(string(data)), "\n"))
	if len(removedAt) != 1 {
		t.Fatalf("expected exactly one rewind, got %v", removedAt)
	}
	for _, removed := range removedAt {
		if len(removed) != 4 || !strings.HasPrefix(removed[0], "8332f3") {
			t.Fatalf("the rewind should drop BRAVO and its reply, got %v", removed)
		}
	}
	want := []string{"Reply with exactly: ALPHA", "ALPHA", "Reply with exactly: CHARLIE", "CHARLIE"}
	if !reflect.DeepEqual(visible, want) {
		t.Fatalf("visible %q", visible)
	}
}

func TestParallelToolResultsAreNotARewind(t *testing.T) {
	raw := []string{
		`{"type":"user","uuid":"u1","parentUuid":null,"message":{"content":"look at both files"}}`,
		`{"type":"assistant","uuid":"a1","parentUuid":"u1","message":{"content":[{"type":"tool_use","id":"t1","name":"Read","input":{}}]}}`,
		`{"type":"assistant","uuid":"a2","parentUuid":"a1","message":{"content":[{"type":"tool_use","id":"t2","name":"Read","input":{}}]}}`,
		`{"type":"user","uuid":"r1","parentUuid":"a1","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"one"}]}}`,
		`{"type":"user","uuid":"r2","parentUuid":"a2","message":{"content":[{"type":"tool_result","tool_use_id":"t2","content":"two"}]}}`,
		`{"type":"system","subtype":"away_summary","uuid":"s1","parentUuid":"a1"}`,
		`{"type":"user","uuid":"m1","parentUuid":"a1","isMeta":true,"message":{"content":"<local-command-caveat>x</local-command-caveat>"}}`,
		`{"type":"assistant","uuid":"a3","parentUuid":"r2","message":{"content":[{"type":"text","text":"both read"}]}}`,
	}
	removedAt, visible := replayBranches(t, raw)
	if len(removedAt) != 0 {
		t.Fatalf("no rewind happened, got %v", removedAt)
	}
	if !reflect.DeepEqual(visible, []string{"look at both files", "one", "two", "both read"}) {
		t.Fatalf("visible %q", visible)
	}
}

func TestClearingADraftDeletesEveryLineOfIt(t *testing.T) {
	if keys := clearDraftKeys(""); keys != nil {
		t.Fatalf("an empty box needs no keys: %v", keys)
	}
	if keys := clearDraftKeys("!ls"); !reflect.DeepEqual(keys, []string{"C-e", "C-u", "BSpace"}) {
		t.Fatalf("a shell-mode draft must also leave shell mode: %v", keys)
	}
	if keys := clearDraftKeys("one"); !reflect.DeepEqual(keys, []string{"C-e", "C-u"}) {
		t.Fatalf("got %v", keys)
	}
	if keys := clearDraftKeys("one\ntwo\nthree"); !reflect.DeepEqual(keys, []string{"Down", "Down", "C-e", "C-u", "BSpace", "C-u", "BSpace", "C-u"}) {
		t.Fatalf("got %v", keys)
	}
}

func TestBuiltInSlashCommandsShowUpInTheTranscript(t *testing.T) {
	cases := map[string][]string{
		`{"type":"system","subtype":"local_command","uuid":"c1","content":"<command-name>/mcp</command-name>\n            <command-message>mcp</command-message>\n            <command-args></command-args>"}`:                        {"user /mcp"},
		`{"type":"system","subtype":"local_command","uuid":"c2","content":"<command-name>/model</command-name>\n<command-args>opus</command-args>"}`:                                                                                  {"user /model opus"},
		`{"type":"system","subtype":"local_command","uuid":"c3","content":"<local-command-stdout>MCP dialog dismissed</local-command-stdout>"}`:                                                                                       {"notice MCP dialog dismissed"},
		`{"type":"system","subtype":"local_command","uuid":"c4","content":"<local-command-stdout>\u001b[1mSet model\u001b[22m to Opus</local-command-stdout>"}`:                                                                       {"notice Set model to Opus"},
		`{"type":"system","subtype":"local_command","uuid":"c5","content":"<local-command-stdout></local-command-stdout>"}`:                                                                                                           nil,
		`{"type":"user","uuid":"c6","rowSource":"local","message":{"role":"user","content":"<local-command-stdout>Set model to ` + "`" + `Sonnet 5.5` + "`" + ` and saved as your default for new sessions</local-command-stdout>"}}`: {"notice Set model to `Sonnet 5.5` and saved as your default for new sessions"},
	}
	for raw, want := range cases {
		var got []string
		for _, e := range transcriptEvents([]byte(raw)) {
			got = append(got, string(e.Kind)+" "+e.Text)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %q, want %q", raw, got, want)
		}
	}
}

func TestPastedTextShowsUpInTheTranscript(t *testing.T) {
	pasted := "\n\n<pasted_content id=\"91bc\">\nwhat i want is <b>this</b>\nand more\n</pasted_content id=\"91bc\">\n"
	raw, _ := json.Marshal(map[string]any{"type": "user", "uuid": "p1", "message": map[string]any{"role": "user", "content": pasted}})
	events := transcriptEvents(raw)
	if len(events) != 1 || events[0].Kind != api.SessionUser || events[0].Text != "what i want is <b>this</b>\nand more" {
		t.Fatalf("pasted message: %+v", events)
	}
	mixed := "look at this <pasted_content id=\"a1\">\nlog line\n</pasted_content id=\"a1\"> please"
	if got := unwrapPastedContent(mixed); got != "look at this log line please" {
		t.Fatalf("mixed message: %q", got)
	}
	if got := promptText(json.RawMessage(`[{"type":"text","text":"<pasted_content id=\"x\">\nhi\n</pasted_content id=\"x\">"}]`)); got != "hi" {
		t.Fatalf("prompt from pasted block: %q", got)
	}
	queued := transcriptEvents([]byte(`{"type":"queue-operation","operation":"enqueue","timestamp":"2026-12-07T10:00:00Z","content":"<pasted_content id=\"q\">\nqueued paste\n</pasted_content id=\"q\">"}`))
	if len(queued) != 1 || queued[0].Text != "queued paste" {
		t.Fatalf("queued paste: %+v", queued)
	}
}

func TestLiveSessionWithoutATranscriptIsListed(t *testing.T) {
	fresh := "77777777-0000-4000-8000-000000000000"
	gone := "66666666-0000-4000-8000-000000000000"
	out := strings.Join([]string{
		"",
		"file 10 1796660000 -home-user-app/" + sid + ".jsonl\n" + `{"type":"user","message":{"content":"hi"}}` + "\n",
		"live\n" + `{"pid":1,"sessionId":"` + sid + `","status":"idle","tmux":"ent-1:@0.%0"}` + "\n" +
			`{"pid":2,"sessionId":"` + fresh + `","cwd":"/home/user/app","status":"idle","tmux":"ent-7:@1.%1","startedAt":1797049117778}` + "\n",
		"attached\n" + fresh + "\n",
		"untouched\n" + sid + "\n" + fresh + "\n" + gone + "\n",
	}, recordSeparator)
	sessions := parseSessionListing(out, api.Sandbox{ID: "sb1", Name: "home"})
	if len(sessions) != 2 {
		t.Fatalf("got %d sessions: %+v", len(sessions), sessions)
	}
	s := sessions[1]
	if s.ID != fresh || !s.Running || s.Working || !s.Attached || s.Tmux != "%1" || s.Cwd != "/home/user/app" || s.SandboxName != "home" || s.StartedAt.UnixMilli() != 1797049117778 {
		t.Fatalf("unexpected untouched session %+v", s)
	}
}

func TestStreamWaitsForATranscriptWhileTheSessionIsLive(t *testing.T) {
	script := sessionStreamScript(sid, 10)
	for _, want := range []string{`grep -l '"sessionId":"` + sid + `"'`, "exec tail -c +1 -F", sessionBacklogEnd} {
		if !strings.Contains(script, want) {
			t.Fatalf("script lacks %q:\n%s", want, script)
		}
	}
}

func TestParseSessionListingPrefersTheGivenName(t *testing.T) {
	out := strings.Join([]string{
		"",
		"file 10 1796660000 -home-user/" + sid + ".jsonl\n" +
			`{"type":"custom-title","customTitle":"Nightly check"}` + "\n" +
			`{"type":"ai-title","aiTitle":"Unattended run report"}` + "\n",
	}, recordSeparator)
	sessions := parseSessionListing(out, api.Sandbox{ID: "sb1", Name: "home"})
	if len(sessions) != 1 || sessions[0].Title != "Nightly check" {
		t.Fatalf("got %+v", sessions)
	}
}

func TestParseSessionListingTakesTheFirstPromptFromAChannelMessageAndSkipsInterrupts(t *testing.T) {
	out := strings.Join([]string{
		"",
		"file 10 1796660000 -home-user/" + sid + ".jsonl\n" +
			`{"type":"user","isMeta":true,"message":{"role":"user","content":"<system-reminder>\nnoise\n</system-reminder>"}}` + "\n" +
			`{"type":"user","isMeta":true,"message":{"role":"user","content":"<channel source=\"plugin:ent:ent\" msg_id=\"m1\" kind=\"person\" sender=\"ann\">\nFix the login page\n</channel>"}}` + "\n" +
			`{"type":"user","message":{"role":"user","content":"[Request interrupted by user for tool use]"}}` + "\n",
	}, recordSeparator)
	sessions := parseSessionListing(out, api.Sandbox{ID: "sb1", Name: "home"})
	if len(sessions) != 1 || sessions[0].FirstPrompt != "Fix the login page" {
		t.Fatalf("got %+v", sessions)
	}
	out = strings.Join([]string{
		"",
		"file 10 1796660000 -home-user/" + sid + ".jsonl\n" +
			`{"type":"user","message":{"role":"user","content":"[Request interrupted by user]"}}` + "\n" +
			`{"type":"user","message":{"role":"user","content":"Try again"}}` + "\n",
	}, recordSeparator)
	sessions = parseSessionListing(out, api.Sandbox{ID: "sb1", Name: "home"})
	if len(sessions) != 1 || sessions[0].FirstPrompt != "Try again" {
		t.Fatalf("got %+v", sessions)
	}
}

func TestRoutinePromptShowsWithoutItsPreamble(t *testing.T) {
	event, ok := userTextEvent(unattendedPrefix + "Check CI on main.")
	if !ok || event.Text != "Check CI on main." || event.From == nil || event.From.Kind != "routine" {
		t.Fatalf("got %+v", event)
	}
	event, ok = userTextEvent("Check CI on main.")
	if !ok || event.Text != "Check CI on main." || event.From != nil {
		t.Fatalf("got %+v", event)
	}
}

func TestQueuedRoutineMessageShowsWithoutItsPreamble(t *testing.T) {
	m := store.MessageRecord{Message: api.Message{Text: unattendedPrefix + "Reply with only the word busy-ok."}}
	if got := shownMessage(m).Text; got != "Reply with only the word busy-ok." {
		t.Fatalf("queued text %q", got)
	}
	if m.Text == "Reply with only the word busy-ok." {
		t.Fatal("the delivered text lost its preamble")
	}
}

func TestStreamTellsWhenEarlierLinesAreLeftOut(t *testing.T) {
	backlog := func(lines, tail int) []string {
		home := t.TempDir()
		dir := filepath.Join(home, ".claude", "projects", "-home-user")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		var transcript strings.Builder
		for i := range lines {
			fmt.Fprintf(&transcript, `{"type":"user","n":%d}`+"\n", i)
		}
		if err := os.WriteFile(filepath.Join(dir, sid+".jsonl"), []byte(transcript.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "sh", "-c", sessionStreamScript(sid, tail))
		cmd.Env = append(os.Environ(), "HOME="+home)
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer cmd.Wait()
		defer cancel()
		var got []string
		scanner := bufio.NewScanner(out)
		for scanner.Scan() && scanner.Text() != sessionBacklogEnd {
			got = append(got, scanner.Text())
		}
		return got
	}
	if got := backlog(5, 3); len(got) != 4 || got[0] != sessionBacklogEarlier || got[1] != `{"type":"user","n":2}` {
		t.Fatalf("long transcript backlog %q", got)
	}
	if got := backlog(3, 3); len(got) != 3 || got[0] != `{"type":"user","n":0}` {
		t.Fatalf("short transcript backlog %q", got)
	}
}

func TestLaunchedSessionStaysBusyUntilClaudePicksUpItsPrompt(t *testing.T) {
	fresh := time.Now().UTC().Format(time.RFC3339)
	idle := `{"pid":1953,"sessionId":"` + sid + `","status":"idle","tmux":"ent-x:@0.%0"}`
	placeholder := "starting\n" + `{"id":"` + sid + `","firstPrompt":"hi","startedAt":"` + fresh + `"}` + "\n"
	listing := func(transcript string, extra ...string) api.ClaudeSession {
		parts := append([]string{"", "file 10 1796660000 -home-user/" + sid + ".jsonl\n" + transcript, "live\n" + idle + "\n"}, extra...)
		return parseSessionListing(strings.Join(parts, recordSeparator), api.Sandbox{ID: "sb1", Name: "home"})[0]
	}
	prompt := `{"type":"user","message":{"content":"hi"}}` + "\n"
	if s := listing(prompt, placeholder); !s.Working || !s.Running {
		t.Fatalf("a session whose first prompt Claude has not picked up yet looked idle: %+v", s)
	}
	answered := prompt + `{"type":"assistant","message":{"content":[{"type":"text","text":"hello"}]}}` + "\n"
	if s := listing(answered, placeholder); s.Working {
		t.Fatalf("an answered session stayed busy: %+v", s)
	}
	if s := listing(prompt); s.Working {
		t.Fatalf("an idle session without a launch placeholder looked busy: %+v", s)
	}
}

func TestStartingSessionShowsTheModelItWasLaunchedWith(t *testing.T) {
	fresh := time.Now().UTC().Format(time.RFC3339)
	placeholder := "starting\n" + `{"id":"` + sid + `","firstPrompt":"hi","model":"claude-haiku-5-5","startedAt":"` + fresh + `"}` + "\n"
	listing := func(transcript string) api.ClaudeSession {
		parts := []string{"", "file 10 1796660000 -home-user/" + sid + ".jsonl\n" + transcript, placeholder}
		return parseSessionListing(strings.Join(parts, recordSeparator), api.Sandbox{ID: "sb1", Name: "home"})[0]
	}
	prompt := `{"type":"user","message":{"content":"hi"}}` + "\n"
	if s := listing(prompt); s.Model != "claude-haiku-5-5" {
		t.Fatalf("a session Claude has not answered yet showed model %q", s.Model)
	}
	answered := prompt + `{"type":"assistant","message":{"model":"claude-sonnet-5-5","content":[{"type":"text","text":"hello"}]}}` + "\n"
	if s := listing(answered); s.Model != "claude-sonnet-5-5" {
		t.Fatalf("the transcript's model was replaced by the launch model: %q", s.Model)
	}
}

func TestLaunchedSessionKeepsItsPromptBeforeTheTranscriptHasIt(t *testing.T) {
	fresh := time.Now().UTC().Format(time.RFC3339)
	busy := `{"pid":1953,"sessionId":"` + sid + `","status":"busy","startedAt":1796660000000,"tmux":"ent-x:@0.%0"}`
	placeholder := "starting\n" + `{"id":"` + sid + `","firstPrompt":"Fix the login page","startedAt":"` + fresh + `"}` + "\n"
	parts := []string{"", "untouched\n" + sid + "\n", "live\n" + busy + "\n", placeholder}
	sessions := parseSessionListing(strings.Join(parts, recordSeparator), api.Sandbox{ID: "sb1", Name: "home"})
	if len(sessions) != 1 || sessions[0].FirstPrompt != "Fix the login page" {
		t.Fatalf("a launched session with no transcript yet lost its prompt: %+v", sessions)
	}
}

func TestLaunchedSessionKeepsItsLaunchTimeOnceTheTranscriptStarts(t *testing.T) {
	launched := time.Now().UTC().Truncate(time.Second)
	firstLine := launched.Add(2 * time.Second).Format(time.RFC3339Nano)
	parts := []string{
		"",
		"file 10 1796660000 -home-user/" + sid + ".jsonl\n" + `{"type":"user","timestamp":"` + firstLine + `","message":{"content":"hi"}}` + "\n",
		"live\n",
		"starting\n" + `{"id":"` + sid + `","firstPrompt":"hi","startedAt":"` + launched.Format(time.RFC3339) + `"}` + "\n",
	}
	sessions := parseSessionListing(strings.Join(parts, recordSeparator), api.Sandbox{ID: "sb1", Name: "home"})
	if len(sessions) != 1 || !sessions[0].StartedAt.Equal(launched) {
		t.Fatalf("start time moved from the launch %v once the transcript began: %+v", launched, sessions)
	}
}

func TestTurnEndsAreEvents(t *testing.T) {
	answer := transcriptEvents([]byte(`{"type":"assistant","uuid":"a1","message":{"stop_reason":"end_turn","content":[{"type":"text","text":"done"}]}}`))
	if len(answer) != 2 || answer[1].Kind != api.SessionTurnEnded {
		t.Fatalf("assistant %+v", answer)
	}
	working := transcriptEvents([]byte(`{"type":"assistant","uuid":"a2","message":{"stop_reason":"tool_use","content":[{"type":"tool_use","id":"t","name":"Bash","input":{}}]}}`))
	if len(working) != 1 {
		t.Fatalf("tool use %+v", working)
	}
	for _, subtype := range []string{"turn_duration", "stop_hook_summary"} {
		got := transcriptEvents([]byte(`{"type":"system","subtype":"` + subtype + `","uuid":"s1"}`))
		if len(got) != 1 || got[0].Kind != api.SessionTurnEnded {
			t.Fatalf("%s: %+v", subtype, got)
		}
	}
}

func TestQueueRemovalsSayWhyAndSameMillisecondOperationsStayDistinct(t *testing.T) {
	removed := transcriptEvents([]byte(`{"type":"queue-operation","operation":"remove","timestamp":"2026-12-07T10:00:00Z","content":"fix it","reason":"absorbed_mid_turn"}`))
	if len(removed) != 1 || removed[0].Reason != "absorbed_mid_turn" {
		t.Fatalf("remove %+v", removed)
	}
	a := transcriptEvents([]byte(`{"type":"queue-operation","operation":"enqueue","timestamp":"2026-12-07T10:00:00Z","content":"one"}`))
	b := transcriptEvents([]byte(`{"type":"queue-operation","operation":"enqueue","timestamp":"2026-12-07T10:00:00Z","content":"two"}`))
	if a[0].ID == b[0].ID {
		t.Fatalf("both enqueues got id %s", a[0].ID)
	}
}

func TestTypingIntoTwoPanesNeverSharesATmuxBuffer(t *testing.T) {
	buffer := regexp.MustCompile(`load-buffer -b '([^']+)'`)
	a := buffer.FindStringSubmatch(tmuxInsertScript("%1", "for session one"))
	b := buffer.FindStringSubmatch(tmuxInsertScript("%2", "for session two"))
	if a == nil || b == nil || a[1] == b[1] {
		t.Fatalf("both pastes used the same tmux buffer: %v %v", a, b)
	}
}

func TestClaudeCodesResumePlaceholderIsNotShownAsAReply(t *testing.T) {
	if events := transcriptEvents([]byte(`{"type":"assistant","uuid":"a1","message":{"model":"<synthetic>","stop_reason":"stop_sequence","content":[{"type":"text","text":"No response requested."}]}}`)); len(events) != 0 {
		t.Fatalf("the resume placeholder became %+v", events)
	}
	events := transcriptEvents([]byte(`{"type":"assistant","uuid":"a2","message":{"model":"<synthetic>","stop_reason":"stop_sequence","content":[{"type":"text","text":"API Error: overloaded"}]}}`))
	if len(events) == 0 || events[0].Kind != api.SessionAssistant || events[0].Text != "API Error: overloaded" {
		t.Fatalf("an API error became %+v", events)
	}
}
