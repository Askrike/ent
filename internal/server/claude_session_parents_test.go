package server

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/anforsm/bat.dev/internal/api"
)

func fakeClaudeWithEnv(t *testing.T, home, sessionID string, env []string) {
	t.Helper()
	cmd := exec.Command("sleep", "300")
	cmd.Env = env
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { cmd.Wait(); close(exited) }()
	t.Cleanup(func() { cmd.Process.Kill(); <-exited })
	record := `{"pid":` + strconv.Itoa(cmd.Process.Pid) + `,"sessionId":"` + sessionID + `","status":"idle"}`
	if err := os.WriteFile(filepath.Join(home, ".claude", "sessions", strconv.Itoa(cmd.Process.Pid)+".json"), []byte(record), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSessionStartedFromAnotherSessionsShellIsItsChild(t *testing.T) {
	home := fakeHome(t)
	fakeClaudeWithEnv(t, home, sid, []string{"PATH=/usr/bin:/bin", "CLAUDE_CODE_SESSION_ID=" + otherSid})
	fakeClaudeWithEnv(t, home, otherSid, []string{"PATH=/usr/bin:/bin"})
	listing, err := runScript(t, home, sessionListScript)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]api.ClaudeSession{}
	for _, s := range parseSessionListing(string(listing), api.Sandbox{ID: "sb1", Name: "home"}) {
		byID[s.ID] = s
	}
	if child := byID[sid]; child.ParentID != otherSid || child.ParentSandboxID != "sb1" {
		t.Fatalf("child listed as %+v", child)
	}
	if parent := byID[otherSid]; parent.ParentID != "" || parent.ParentSandboxID != "" {
		t.Fatalf("parent listed with a parent: %+v", parent)
	}
}

func TestSessionStartedInAnotherSessionsScratchpadIsItsChild(t *testing.T) {
	scratchpad := "/tmp/claude-1001/-home-user-app/" + otherSid + "/scratchpad/try"
	own := "/tmp/claude-1001/-home-user-app/" + otherSid + "/scratchpad"
	out := strings.Join([]string{
		"",
		"file 10 1796660000 -tmp/" + sid + ".jsonl\n" + `{"type":"user","cwd":"` + scratchpad + `","message":{"content":"hi"}}` + "\n",
		"file 10 1796660000 -tmp/" + otherSid + ".jsonl\n" + `{"type":"user","cwd":"` + own + `","message":{"content":"hi"}}` + "\n",
	}, recordSeparator)
	sessions := parseSessionListing(out, api.Sandbox{ID: "sb1"})
	if sessions[0].ParentID != otherSid || sessions[0].ParentSandboxID != "sb1" {
		t.Fatalf("scratchpad child listed as %+v", sessions[0])
	}
	if sessions[1].ParentID != "" {
		t.Fatalf("session in its own scratchpad got a parent: %+v", sessions[1])
	}
	if got := scratchpadOwner(own, otherSid); got != "" {
		t.Fatalf("own scratchpad named parent %q", got)
	}
}

func TestRecordedParentMustBelongToTheSameOwner(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	alice := addUser(t, s, "alice", true)
	bob := addUser(t, s, "bob", false)
	child := addSandbox(t, s, alice.ID, "sbchild", "")
	addSandbox(t, s, alice.ID, "sbhome", "")
	addSandbox(t, s, bob.ID, "sbbob", "")

	ref, err := s.recordSessionParent(ctx, child, sid, api.SessionRef{SandboxID: "nsbhome", SessionID: otherSid})
	if err != nil || ref.SandboxID != "sbhome" {
		t.Fatalf("recording by sandbox name: %+v %v", ref, err)
	}
	if _, err := s.recordSessionParent(ctx, child, otherSid, api.SessionRef{SandboxID: "sbbob", SessionID: sid}); err == nil {
		t.Fatal("recorded a parent in another user's sandbox")
	}
	if _, err := s.recordSessionParent(ctx, child, sid, api.SessionRef{SandboxID: "sbchild", SessionID: sid}); err == nil {
		t.Fatal("recorded a session as its own parent")
	}
	sessions := []api.ClaudeSession{{ID: sid, SandboxID: "sbchild"}, {ID: otherSid, SandboxID: "sbchild"}}
	s.applyParents(ctx, sessions)
	if sessions[0].ParentSandboxID != "sbhome" || sessions[0].ParentID != otherSid || sessions[1].ParentID != "" {
		t.Fatalf("applied parents %+v", sessions)
	}
}
