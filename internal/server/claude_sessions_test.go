package server

import (
	"strings"
	"testing"

	"github.com/anforsm/bat.dev/internal/api"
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
			`{"type":"assistant","message":{"model":"<synthetic>","content":[{"type":"tool_use","id":"t2","name":"Bash","input":{}}]}}` + "\n",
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

func TestTmuxPane(t *testing.T) {
	for in, want := range map[string]string{"claude:@0.%0": "%0", "": "", "x:@1.%12": "%12", "%3;rm": ""} {
		if got := tmuxPane(in); got != want {
			t.Fatalf("tmuxPane(%q) = %q, want %q", in, got, want)
		}
	}
}
