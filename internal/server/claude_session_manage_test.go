package server

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
)

const otherSid = "99998888-7777-4666-8555-444433332222"

func fakeHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	projects := filepath.Join(home, ".claude", "projects", "-work")
	for _, dir := range []string{projects, filepath.Join(projects, sid, "subagents"), filepath.Join(home, ".claude", "sessions"), filepath.Join(home, ".claude", "session-env", sid)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{sid, otherSid} {
		if err := os.WriteFile(filepath.Join(projects, id+".jsonl"), []byte(`{"type":"user","message":{"content":"hi"}}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func fakeClaude(t *testing.T, home, sessionID string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command("sleep", "300")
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
	return cmd
}

func waitForExit(cmd *exec.Cmd) bool {
	for i := 0; i < 50; i++ {
		if _, err := os.Stat("/proc/" + strconv.Itoa(cmd.Process.Pid)); err != nil {
			return true
		}
		state, _ := os.ReadFile("/proc/" + strconv.Itoa(cmd.Process.Pid) + "/stat")
		if strings.Contains(string(state), ") Z ") {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

func TestArchiveStopsOnlyThatSessionAndHidesIt(t *testing.T) {
	home := fakeHome(t)
	target := fakeClaude(t, home, sid)
	bystander := fakeClaude(t, home, otherSid)
	if out, err := runScript(t, home, archiveSessionScript(sid)); err != nil {
		t.Fatalf("archive failed: %v %s", err, out)
	}
	if !waitForExit(target) {
		t.Fatal("archived session is still running")
	}
	if waitForExit(bystander) {
		t.Fatal("archiving one session stopped another")
	}
	if _, err := os.Stat(filepath.Join(home, archivedSessionsDir, sid)); err != nil {
		t.Fatalf("no archive marker: %v", err)
	}

	listing, err := runScript(t, home, sessionListScript)
	if err != nil {
		t.Fatal(err)
	}
	sessions := parseSessionListing(string(listing), api.Sandbox{ID: "sb1", Name: "home"})
	states := map[string]api.ClaudeSession{}
	for _, s := range sessions {
		states[s.ID] = s
	}
	if !states[sid].Archived || states[sid].Running {
		t.Fatalf("archived session listed as %+v", states[sid])
	}
	if states[otherSid].Archived || !states[otherSid].Running {
		t.Fatalf("other session listed as %+v", states[otherSid])
	}

	if out, err := runScript(t, home, restoreSessionScript(sid)); err != nil {
		t.Fatalf("restore failed: %v %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(home, archivedSessionsDir, sid)); !os.IsNotExist(err) {
		t.Fatalf("archive marker survived restore: %v", err)
	}
}

func TestRunningSessionIsNeverArchived(t *testing.T) {
	out := strings.Join([]string{
		"",
		"file 10 1796660000 -work/" + sid + ".jsonl\n" + `{"type":"user","message":{"content":"hi"}}` + "\n",
		"file 10 1796660000 -work/" + otherSid + ".jsonl\n" + `{"type":"user","message":{"content":"hi"}}` + "\n",
		"live\n" + `{"pid":1,"sessionId":"` + sid + `","status":"idle"}` + "\n",
		"archived\n" + sid + "\n" + otherSid + "\n",
	}, recordSeparator)
	sessions := parseSessionListing(out, api.Sandbox{ID: "sb1"})
	if sessions[0].Archived || !sessions[1].Archived {
		t.Fatalf("unexpected archive flags %+v", sessions)
	}
}

func TestDeleteRemovesEveryTraceOfTheSession(t *testing.T) {
	home := fakeHome(t)
	target := fakeClaude(t, home, sid)
	if out, err := runScript(t, home, archiveSessionScript(sid)); err != nil {
		t.Fatalf("archive failed: %v %s", err, out)
	}
	if out, err := runScript(t, home, deleteSessionScript(sid)); err != nil {
		t.Fatalf("delete failed: %v %s", err, out)
	}
	if !waitForExit(target) {
		t.Fatal("deleted session is still running")
	}
	for _, gone := range []string{
		filepath.Join(home, ".claude", "projects", "-work", sid+".jsonl"),
		filepath.Join(home, ".claude", "projects", "-work", sid),
		filepath.Join(home, ".claude", "session-env", sid),
		filepath.Join(home, archivedSessionsDir, sid),
	} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("%s survived delete: %v", gone, err)
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "projects", "-work", otherSid+".jsonl")); err != nil {
		t.Fatalf("delete touched another session: %v", err)
	}
	cmd := exec.Command("bash", "-c", deleteSessionScript(sid))
	cmd.Env = append(os.Environ(), "HOME="+home)
	if exit, ok := cmd.Run().(*exec.ExitError); !ok || exit.ExitCode() != exitSessionMissing {
		t.Fatal("deleting a missing session should report it missing")
	}
}

func TestResumeWithMessageRestoresAndPassesIt(t *testing.T) {
	for _, tool := range []string{"python3", "tmux"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not installed")
		}
	}
	home := fakeHome(t)
	bin := filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(home, "marker")
	stub := "#!/bin/sh\nprintf '%s|' \"$@\" > " + marker + "\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_TMPDIR", home)
	t.Cleanup(func() { exec.Command("tmux", "kill-server").Run() })
	if out, err := runScript(t, home, archiveSessionScript(sid)); err != nil {
		t.Fatalf("archive failed: %v %s", err, out)
	}

	if out, err := runScript(t, home, sessionResumeScript(sid, "keep going, it's 'fine' $HOME", "")); err != nil {
		t.Fatalf("resume failed: %v %s", err, out)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		got, err := os.ReadFile(marker)
		if err == nil && len(got) > 0 {
			if want := "--resume|" + sid + "|keep going, it's 'fine' $HOME|"; string(got) != want {
				t.Fatalf("got %q want %q", got, want)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("claude was never launched")
		}
		time.Sleep(100 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Join(home, archivedSessionsDir, sid)); !os.IsNotExist(err) {
		t.Fatal("sending a message did not restore the archived session")
	}
}

func TestResumeKeepsPermissionModeAndModels(t *testing.T) {
	for _, tool := range []string{"python3", "tmux"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not installed")
		}
	}
	home := fakeHome(t)
	transcript := transcriptLines(
		`{"type":"permission-mode","permissionMode":"default"}`,
		`{"type":"user","cwd":"`+home+`","message":{"content":"hi"}}`,
		`{"type":"assistant","message":{"model":"claude-sonnet-5-5","content":[]}}`,
		`{"type":"permission-mode","permissionMode":"acceptEdits"}`,
		`{"type":"assistant","message":{"model":"<synthetic>","content":[]}}`,
		`{"type":"permission-mode","permissionMode":"auto; rm -rf ~"}`,
	)
	if err := os.WriteFile(filepath.Join(home, ".claude", "projects", "-work", sid+".jsonl"), []byte(transcript), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(home, "marker")
	stub := "#!/bin/sh\nprintf '%s|' \"$CLAUDE_CODE_SUBAGENT_MODEL\" \"$@\" > " + marker + "\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_TMPDIR", home)
	t.Cleanup(func() { exec.Command("tmux", "kill-server").Run() })

	if out, err := runScript(t, home, sessionResumeScript(sid, "", "claude-opus-5-5")); err != nil {
		t.Fatalf("resume failed: %v %s", err, out)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		got, err := os.ReadFile(marker)
		if err == nil && len(got) > 0 {
			if want := "claude-opus-5-5|--resume|" + sid + "|--permission-mode|acceptEdits|--model|claude-sonnet-5-5|"; string(got) != want {
				t.Fatalf("got %q want %q", got, want)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("claude was never launched")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestDeleteForgetsASessionThatIsStillStarting(t *testing.T) {
	home := fakeHome(t)
	state := filepath.Join(home, ".cache", "ent", "sessions")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	starting := filepath.Join(state, sid+".starting")
	if err := os.WriteFile(starting, []byte("prompt"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := runScript(t, home, deleteSessionScript(sid)); err != nil {
		t.Fatalf("delete failed: %v %s", err, out)
	}
	if _, err := os.Stat(starting); !os.IsNotExist(err) {
		t.Fatalf("starting marker survived delete: %v", err)
	}
}
