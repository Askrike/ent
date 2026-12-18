package server

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
)

func runSessionList(t *testing.T, home string) string {
	t.Helper()
	cmd := exec.Command("sh", "-c", sessionListScript)
	cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return string(out)
}

func plainSessionLines(t *testing.T, file string) string {
	t.Helper()
	cmd := exec.Command("sh", "-c", "f=\"$1\"; "+sessionFileLines, "sh", file)
	out, _ := cmd.Output()
	return string(out)
}

func TestSessionListCachesLinesUntilTheTranscriptChanges(t *testing.T) {
	home := t.TempDir()
	project := filepath.Join(home, ".claude/projects/-home-user-app")
	os.MkdirAll(project, 0o755)
	transcript := filepath.Join(project, "11111111-2222-3333-4444-555555555555.jsonl")
	lines := []string{
		`{"type":"user","message":{"content":"first question"}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"one"}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result"}]}}`,
		`{"type":"ai-title","aiTitle":"Fix the price"}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"two"}]}}`,
	}
	os.WriteFile(transcript, []byte(strings.Join(lines, "\n")+"\n"), 0o600)

	cold := runSessionList(t, home)
	if !strings.Contains(cold, plainSessionLines(t, transcript)) || !strings.Contains(cold, "Fix the price") {
		t.Fatalf("cold listing lacks the transcript lines:\n%s", cold)
	}
	cache, _ := filepath.Glob(filepath.Join(home, ".cache/ent/session-lines/*"))
	if len(cache) != 1 {
		t.Fatalf("cache entries %v", cache)
	}
	if warm := runSessionList(t, home); warm != cold {
		t.Fatalf("cached listing differs:\n%s\n---\n%s", cold, warm)
	}

	f, _ := os.OpenFile(transcript, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"type":"user","message":{"content":"second question"}}` + "\n")
	f.Close()
	later := time.Now().Add(2 * time.Second)
	os.Chtimes(transcript, later, later)
	updated := runSessionList(t, home)
	if !strings.Contains(updated, "second question") || !strings.Contains(updated, plainSessionLines(t, transcript)) {
		t.Fatalf("listing kept stale lines after the transcript grew:\n%s", updated)
	}
	cache, _ = filepath.Glob(filepath.Join(home, ".cache/ent/session-lines/*"))
	if len(cache) != 1 {
		t.Fatalf("old cache entries were not removed: %v", cache)
	}
}

func TestSessionListWorksWhenTheCacheCannotBeWritten(t *testing.T) {
	home := t.TempDir()
	project := filepath.Join(home, ".claude/projects/-home-user-app")
	os.MkdirAll(project, 0o755)
	os.WriteFile(filepath.Join(project, "11111111-2222-3333-4444-555555555555.jsonl"), []byte(`{"type":"ai-title","aiTitle":"Still listed"}`+"\n"), 0o600)
	os.WriteFile(filepath.Join(home, ".cache"), []byte("not a folder"), 0o600)
	if out := runSessionList(t, home); !strings.Contains(out, "Still listed") {
		t.Fatalf("listing without a cache:\n%s", out)
	}
}

func TestSessionListKeepsTheTitleWhenPlanModeNamesTheSessionAfterItsPlanFile(t *testing.T) {
	home := t.TempDir()
	project := filepath.Join(home, ".claude/projects/-home-user-app")
	os.MkdirAll(project, 0o755)
	transcript := filepath.Join(project, "11111111-2222-3333-4444-555555555555.jsonl")
	lines := []string{
		`{"type":"user","message":{"content":"make a csv"}}`,
		`{"type":"ai-title","aiTitle":"Sample sales CSV download"}`,
		`{"type":"ai-title","aiTitle":"daily-jsonl-weather-logging"}`,
		`{"type":"agent-name","agentName":"daily-jsonl-weather-logging"}`,
	}
	os.WriteFile(transcript, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
	sessions := parseSessionListing(runSessionList(t, home), api.Sandbox{ID: "sb1", Name: "home"})
	if len(sessions) != 1 || sessions[0].Title != "Sample sales CSV download" {
		t.Fatalf("sessions %+v", sessions)
	}
}
