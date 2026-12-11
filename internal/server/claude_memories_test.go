package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anforsm/bat.dev/internal/api"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMemoryListScriptFindsMemoriesAndInstructions(t *testing.T) {
	home := t.TempDir()
	work := filepath.Join(home, "work", "app")
	writeTestFile(t, filepath.Join(home, ".claude", "CLAUDE.md"), "Prefer short answers.\n")
	writeTestFile(t, filepath.Join(home, "work", "CLAUDE.md"), "Shared by every repo in work.\n")
	writeTestFile(t, filepath.Join(work, "CLAUDE.md"), "# App\n\nNo comments.\n")
	writeTestFile(t, filepath.Join(work, "CLAUDE.local.md"), "My sandbox only.\n")
	project := filepath.Join(home, ".claude", "projects", "-work-app")
	writeTestFile(t, filepath.Join(project, sid+".jsonl"), `{"type":"user","cwd":"`+work+`","message":{"content":"hi"}}`+"\n")
	writeTestFile(t, filepath.Join(project, "memory", "MEMORY.md"), "- [Budget](budget.md) — $100 cap\n")
	writeTestFile(t, filepath.Join(project, "memory", "budget.md"), "---\nname: budget\ndescription: GCP spend is capped at $100\nmetadata:\n  type: project\n---\n\nKeep spend under $100.\n")
	writeTestFile(t, filepath.Join(home, ".claude", "projects", "-gone", sid+".jsonl"), `{"type":"user","cwd":"/does/not/exist"}`+"\n")

	out, err := runScript(t, home, memoryListScript)
	if err != nil {
		t.Fatal(err)
	}
	listing := parseMemoryListing(string(out))

	var user *api.ClaudeMemory
	for i, memory := range listing.Global {
		if memory.Scope == api.MemoryUser {
			user = &listing.Global[i]
		}
	}
	if user == nil || user.Content != "Prefer short answers.\n" {
		t.Fatalf("user memory %+v", listing.Global)
	}
	if len(listing.Projects) != 1 {
		t.Fatalf("got projects %+v", listing.Projects)
	}
	app := listing.Projects[0]
	if app.Key != "-work-app" || app.Dir != work || app.ActiveAt.IsZero() {
		t.Fatalf("project %+v", app)
	}
	var scopes []string
	for _, memory := range app.Memories {
		scopes = append(scopes, string(memory.Scope)+":"+filepath.Base(memory.Path))
	}
	want := "project:CLAUDE.md local:CLAUDE.local.md parent:CLAUDE.md auto:MEMORY.md auto:budget.md"
	if got := strings.Join(scopes, " "); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	for _, memory := range app.Memories {
		if !filepath.IsAbs(memory.Path) {
			t.Fatalf("relative path %q", memory.Path)
		}
	}
	budget := app.Memories[4]
	if budget.Name != "budget" || budget.Description != "GCP spend is capped at $100" || budget.Type != "project" || budget.Content != "Keep spend under $100.\n" {
		t.Fatalf("budget %+v", budget)
	}
	if app.Memories[3].Type != "index" {
		t.Fatalf("index %+v", app.Memories[3])
	}
}

func TestParseMemoryListingMarksTruncatedFiles(t *testing.T) {
	out := recordSeparator + "file\tuser\t\t1796660000\t999999\t/home/user/.claude/CLAUDE.md\nshort"
	listing := parseMemoryListing(out)
	if len(listing.Global) != 1 || !listing.Global[0].Truncated || listing.Global[0].Content != "short" {
		t.Fatalf("got %+v", listing.Global)
	}
}

func TestSplitFrontmatterLeavesPlainMarkdownAlone(t *testing.T) {
	fields, body := splitFrontmatter("# Title\n\n---\n\ntext\n")
	if len(fields) != 0 || body != "# Title\n\n---\n\ntext\n" {
		t.Fatalf("got %v %q", fields, body)
	}
}
