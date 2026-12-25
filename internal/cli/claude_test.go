package cli

import (
	"context"
	"encoding/json"
	"github.com/Askrike/ent/internal/claudelive"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/client"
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
	cases := []struct {
		session api.ClaudeSession
		want    string
	}{
		{api.ClaudeSession{Running: true, Waiting: true}, "◐ waiting"},
		{api.ClaudeSession{Running: true, Working: true}, "● working"},
		{api.ClaudeSession{Running: true}, ""},
		{api.ClaudeSession{}, ""},
		{api.ClaudeSession{Archived: true}, "archived"},
	}
	for _, c := range cases {
		if got := sessionStatus(c.session); got != c.want {
			t.Errorf("%+v: got %q want %q", c.session, got, c.want)
		}
	}
}

func TestSessionLabel(t *testing.T) {
	s := api.ClaudeSession{Title: "Fix login", Cwd: "/home/user/app", UpdatedAt: time.Now(), SandboxName: "mossy-oak", Running: true}
	label := sessionLabel(s, true, 120)
	for _, part := range []string{"Fix login", "~/app", "mossy-oak"} {
		if !strings.Contains(label, part) {
			t.Errorf("label %q is missing %q", label, part)
		}
	}
	if strings.Contains(sessionLabel(s, false, 120), "mossy-oak") {
		t.Error("sandbox name shown without --all")
	}
	s.Title = "日本語のテキストを含む非常に長いタイトルのテスト"
	narrow := sessionLabel(s, false, 60)
	if !strings.HasSuffix(narrow, "just now") || displayWidth(narrow) > 57 {
		t.Errorf("label does not fit 60 columns: %q (%d)", narrow, displayWidth(narrow))
	}
}

func TestInTmuxQuotesClaudeArgs(t *testing.T) {
	argv := inTmux("0123456789ab-cdef", []string{"claude", "--permission-mode", "auto", "--session-id", "x", "it's a prompt"}, "", false)
	if argv[0] != "tmux" || argv[4] != "ent-01234567" {
		t.Fatalf("unexpected tmux argv: %v", argv)
	}
	script := argv[5]
	want := "bash -l -c " + shellQuote(claudelive.InForeground(`'claude' '--permission-mode' 'auto' '--session-id' 'x' 'it'\''s a prompt' $(ent-agent channel-flag 2>/dev/null)`))
	if script != want {
		t.Fatalf("script\n got %s\nwant %s", script, want)
	}
}

func TestInTmuxSetsTheSubagentModel(t *testing.T) {
	argv := inTmux("0123456789ab-cdef", []string{"claude", "--model", "fable"}, "claude-opus-5-5", false)
	want := "bash -l -c " + shellQuote(claudelive.InForeground(`CLAUDE_CODE_SUBAGENT_MODEL='claude-opus-5-5' 'claude' '--model' 'fable' $(ent-agent channel-flag 2>/dev/null)`))
	if argv[5] != want {
		t.Fatalf("script\n got %s\nwant %s", argv[5], want)
	}
}

func TestChannelFlagGoesBeforeADoubleDash(t *testing.T) {
	got := withChannelFlag([]string{shellQuote("claude"), shellQuote("--"), shellQuote("-p")})
	if got != "'claude' $(ent-agent channel-flag 2>/dev/null) '--' '-p'" {
		t.Fatalf("got %s", got)
	}
}

func TestInTmuxBackground(t *testing.T) {
	argv := inTmux("0123456789ab-cdef", []string{"claude"}, "", true)
	if argv[2] != "-d" || argv[4] != "ent-01234567" {
		t.Fatalf("background session should start detached: %v", argv)
	}
	joined := strings.Join(argv, " ")
	for _, want := range []string{"set-option -s escape-time 10", "set-option -s focus-events on"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %v", want, argv)
		}
	}
}

func TestParseClaudeArgs(t *testing.T) {
	cases := []struct {
		argv []string
		want claudeRequest
	}{
		{nil, claudeRequest{mode: claudeNew}},
		{[]string{"fix the tests"}, claudeRequest{mode: claudeNew, args: []string{"fix the tests"}}},
		{[]string{"--model", "sonnet", "hi"}, claudeRequest{mode: claudeNew, args: []string{"--model", "sonnet", "hi"}}},
		{[]string{"-c"}, claudeRequest{mode: claudeContinue}},
		{[]string{"--continue", "go on"}, claudeRequest{mode: claudeContinue, args: []string{"go on"}}},
		{[]string{"-r"}, claudeRequest{mode: claudeResume}},
		{[]string{"-r", "3f9a", "--model", "opus"}, claudeRequest{mode: claudeResume, resumeID: "3f9a", args: []string{"--model", "opus"}}},
		{[]string{"--resume=3f9a", "--fork-session"}, claudeRequest{mode: claudeResume, resumeID: "3f9a", fork: true}},
		{[]string{"--bg", "--session-id", "abc", "task"}, claudeRequest{mode: claudeNew, background: true, sessionID: "abc", args: []string{"task"}}},
		{[]string{"-p", "-c", "hi"}, claudeRequest{mode: claudePrint, args: []string{"-p", "-c", "hi"}}},
		{[]string{"--model", "fable", "--subagent-model", "claude-opus-5-5", "plan it"}, claudeRequest{mode: claudeNew, subagents: "claude-opus-5-5", args: []string{"--model", "fable", "plan it"}}},
		{[]string{"-p", "--subagent-model=opus", "hi"}, claudeRequest{mode: claudePrint, subagents: "opus", args: []string{"-p", "hi"}}},
		{[]string{"--model", "opus", "--help"}, claudeRequest{mode: claudeHelp}},
		{[]string{"-v"}, claudeRequest{mode: claudeDirect, args: []string{"-v"}}},
		{[]string{"mcp", "list"}, claudeRequest{mode: claudeDirect, args: []string{"mcp", "list"}}},
		{[]string{"update the readme"}, claudeRequest{mode: claudeNew, args: []string{"update the readme"}}},
	}
	for _, tc := range cases {
		if got := parseClaudeArgs(tc.argv); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%q:\n got %+v\nwant %+v", tc.argv, got, tc.want)
		}
	}
}

func TestHasClaudeFlag(t *testing.T) {
	if !hasClaudeFlag([]string{"x", "--model=opus"}, "--model") || !hasClaudeFlag([]string{"--dangerously-skip-permissions"}, "--permission-mode", "--dangerously-skip-permissions") {
		t.Fatal("flag not found")
	}
	if hasClaudeFlag([]string{"--modelx"}, "--model") {
		t.Fatal("prefix without = should not match")
	}
}

func TestSplitKeys(t *testing.T) {
	got := splitKeys([]byte("\x1b[B\x1b[B\rq\x1bOA\x1b"))
	want := []string{keyDown, keyDown, "\r", "q", keyUp, keyEscape}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestSplitKeysReadsWholeEscapeSequences(t *testing.T) {
	got := splitKeys([]byte("\x1b[1;5B\x1b[1;2A\x1b[1~\x1b[4~\x1b[5~\x1b[6~\x1b[<0;3;4M\x1b1x\x1b["))
	want := []string{keyDown, keyUp, keyHome, keyEnd, keyPageUp, keyPageDown, "x"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestClipCountsWideCharacters(t *testing.T) {
	if got := clip("日本語のテキスト", 7); got != "日本語…" {
		t.Fatalf("got %q", got)
	}
	if got := clip("abc", 3); got != "abc" {
		t.Fatalf("got %q", got)
	}
}

func TestPickerTitleFitsTheTerminal(t *testing.T) {
	if got := stripANSI(pickerTitle("Sandbox", 2, 15, 5, 29)); got != "Sandbox  3/15" {
		t.Fatalf("narrow: %q", got)
	}
	if got := stripANSI(pickerTitle("Sandbox", 2, 15, 5, 79)); got != "Sandbox  3/15"+pickHint {
		t.Fatalf("wide: %q", got)
	}
	if got := rowsTaken([]string{"abcdefghij", bold("abcdefghij")}, 4, 20); got != 6 {
		t.Fatalf("rows after shrinking: %d", got)
	}
}

func TestShortDir(t *testing.T) {
	for in, want := range map[string]string{"/home/user": "~", "/home/user/app": "~/app", "/srv/x": "/srv/x", "": ""} {
		if got := shortDir(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestArchivedSessionsAreSetAside(t *testing.T) {
	sessions := []api.ClaudeSession{{ID: "a"}, {ID: "b", Archived: true}, {ID: "c"}}
	active, archived := activeSessions(sessions), archivedSessions(sessions)
	if len(active) != 2 || active[0].ID != "a" || active[1].ID != "c" {
		t.Fatalf("active %+v", active)
	}
	if len(archived) != 1 || archived[0].ID != "b" {
		t.Fatalf("archived %+v", archived)
	}
}

func TestLoginConfirmScriptParses(t *testing.T) {
	w := &loginWatcher{terminal: "t_abc"}
	script := w.confirmScript(api.SiteLoginRequest{Site: "it's.example", Browser: "Chrome", SandboxName: "li-x"})
	if !strings.Contains(script, "ENT_TERMINAL=t_abc") || !strings.Contains(script, "display-popup") {
		t.Fatal(script)
	}
	if out, err := exec.Command("bash", "-n", "-c", script).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestFullDiskAccessPopupParsesAndOffersTheOtherBrowser(t *testing.T) {
	w := &loginWatcher{terminal: "t_abc"}
	blocked := api.CookieImport{Browser: "Safari", Error: fullDiskAccessDetail("Visual Studio Code"), App: "Visual Studio Code", Alternatives: []string{"Chrome"}}
	script := w.fullDiskAccessScript(blocked)
	for _, want := range []string{"copy from Chrome instead", "open Full Disk Access settings", "ent claude -c", "exit 10", "read all your files"} {
		if !strings.Contains(script, want) {
			t.Fatalf("missing %q in %s", want, script)
		}
	}
	if out, err := exec.Command("bash", "-n", "-c", script).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, line := range wrap(blocked.Error+" "+strings.Join(fullDiskAccessSteps(blocked.App, "ent claude -c"), " "), popupWidth-6) {
		if len([]rune(line)) > popupWidth-6 {
			t.Fatalf("line too wide: %q", line)
		}
	}
	none := w.fullDiskAccessScript(api.CookieImport{Browser: "Safari", Error: "x", App: "Terminal"})
	if strings.Contains(none, "copy from") || strings.Contains(none, "exit 10") {
		t.Fatal(none)
	}
}

func TestSandboxNamedFirst(t *testing.T) {
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if r.URL.Path == "/api/v1/sandboxes/mossy-oak" {
			json.NewEncoder(w).Encode(api.Sandbox{ID: "sb1", Name: "mossy-oak"})
			return
		}
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"error":"no such sandbox"}`))
	}))
	defer srv.Close()
	c := &client.Client{URL: srv.URL, Token: "t", HTTP: srv.Client()}
	ctx := context.Background()
	for _, args := range [][]string{{"mossy-oak", "fix the tests"}, {"-r", "mossy-oak"}, {"-c", "mossy-oak"}, {"--bg", "mossy-oak", "x"}, {"Mossy-Oak", "hi"}} {
		sb, rest, err := sandboxNamedFirst(ctx, c, args)
		if err != nil || sb.Name != "mossy-oak" || slices.ContainsFunc(rest, func(arg string) bool { return strings.EqualFold(arg, "mossy-oak") }) || len(rest) != len(args)-1 {
			t.Fatalf("%q: named sandbox not picked: %+v %q %v", args, sb, rest, err)
		}
	}
	for _, args := range [][]string{{"hello"}, {"fix the tests"}, {"-c"}, {"mcp", "list"}, {}, {"-r", "15a38328"}} {
		if sb, rest, err := sandboxNamedFirst(ctx, c, args); err != nil || sb.Name != "" || !slices.Equal(rest, args) {
			t.Fatalf("%q taken as a sandbox: %+v %v", args, sb, err)
		}
	}
	if _, _, err := sandboxNamedFirst(ctx, c, []string{"salty-slop"}); !client.IsNotFound(err) {
		t.Fatalf("a mistyped sandbox name went on as a prompt: %v", err)
	}
	if asked != 8 {
		t.Fatalf("asked the server %d times, want 8", asked)
	}
}

func TestBackInCommandNamesTheSession(t *testing.T) {
	if got := backInCommand("mossy-oak", "15a38328-e914-4952-894d-5a70414db7a5"); got != "ent claude mossy-oak -r 15a38328" {
		t.Fatalf("got %q", got)
	}
}

func TestSandboxNamedAfterTheFlags(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/sandboxes/mossy-oak" {
			json.NewEncoder(w).Encode(api.Sandbox{ID: "sb1", Name: "mossy-oak"})
			return
		}
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"error":"no such sandbox"}`))
	}))
	defer srv.Close()
	c := &client.Client{URL: srv.URL, Token: "t", HTTP: srv.Client()}
	if got := sandboxNamedLater(context.Background(), c, []string{"--model", "haiku", "mossy-oak", "-p", "hi there"}); got != "mossy-oak" {
		t.Fatalf("got %q", got)
	}
	if got := sandboxNamedLater(context.Background(), c, []string{"--model", "haiku", "fix-the-tests"}); got != "" {
		t.Fatalf("a prompt was taken for a sandbox: %q", got)
	}
	if got := strings.Join(withoutArg([]string{"--model", "haiku", "mossy-oak", "-p", "hi there"}, "mossy-oak"), " "); got != "--model haiku -p 'hi there'" {
		t.Fatalf("shown as %q", got)
	}
}

func TestCheckModelCatchesTyposBeforeStartingClaude(t *testing.T) {
	for _, ok := range []string{"", "fable", "opus", "Sonnet", "claude-haiku-5-5", "claude-opus-5-5[1m]", "us.anthropic.claude-sonnet-5-5-v1:0", "opusplan", "default"} {
		if err := checkModel("--model", ok); err != nil {
			t.Errorf("checkModel(%q) = %v", ok, err)
		}
	}
	err := checkModel("--model", "opsu")
	if err == nil || err.Error() != `--model "opsu" is not a Claude model: did you mean opus? pick fable, opus, sonnet or haiku, or a full id such as claude-opus-5-5` {
		t.Errorf("checkModel(opsu) = %v", err)
	}
	if err := checkClaudeModels(parseClaudeArgs([]string{"--model=fable", "--subagent-model", "gpt-5", "hi"})); err == nil || !strings.HasPrefix(err.Error(), `--subagent-model "gpt-5"`) {
		t.Errorf("subagent typo = %v", err)
	}
}

func TestBackgroundSessionIsJSONWhenPiped(t *testing.T) {
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = write
	err = openSession(context.Background(), nil, api.ClaudeSession{ID: "3f9a12345678", SandboxName: "web", Running: true}, claudeRequest{background: true})
	os.Stdout = stdout
	write.Close()
	if err != nil {
		t.Fatal(err)
	}
	var got backgroundSession
	if err := json.NewDecoder(read).Decode(&got); err != nil || got.ID != "3f9a12345678" || got.Sandbox != "web" || !got.Running {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestASessionInAnotherSandboxIsNamedInsteadOfNotFound(t *testing.T) {
	missing := &noSessionMatch{prefix: "3f9a"}
	everywhere := []api.ClaudeSession{{ID: "3f9a1111-0000", SandboxName: "web"}, {ID: "aaaa2222-0000", SandboxName: "api"}}
	if got := sessionInAnotherSandbox(everywhere, "3f9a", missing); got.Error() != "session 3f9a1111 is in web, not in this sandbox: add --sandbox web" {
		t.Fatalf("got %q", got)
	}
	if got := sessionInAnotherSandbox(everywhere, "zzzz", missing); got != error(missing) {
		t.Fatalf("got %v", got)
	}
}

func TestDeletingSessionsNamesThemSinceAShortPrefixCanMatch(t *testing.T) {
	one := api.ClaudeSession{ID: "2e97987e-0000", Title: "Fix the login page", SandboxName: "web"}
	if got := deleteSessionsQuestion([]api.ClaudeSession{one}); got != `Delete "Fix the login page" (2e97987e in web) and its transcript? This can't be undone.` {
		t.Errorf("one session: %q", got)
	}
	two := api.ClaudeSession{ID: "5e7444cb-0000", FirstPrompt: "write\nthe changelog", SandboxName: "web"}
	if got := deleteSessionsQuestion([]api.ClaudeSession{one, two}); got != `Delete 2 sessions and their transcripts: "Fix the login page" (2e97987e in web), "write the changelog" (5e7444cb in web)? This can't be undone.` {
		t.Errorf("two sessions: %q", got)
	}
}
