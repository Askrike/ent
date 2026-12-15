package server

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/api"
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

func TestSplitFrontmatterUnquotesValues(t *testing.T) {
	fields, _ := splitFrontmatter("---\nname: 'it''s'\ndescription: \"listing it as \\\"not fixed yet\\\"\"\ntype: plain \"quoted\" words\n---\nbody\n")
	want := map[string]string{"name": "it's", "description": `listing it as "not fixed yet"`, "type": `plain "quoted" words`}
	for key, value := range want {
		if fields[key] != value {
			t.Errorf("%s = %q, want %q", key, fields[key], value)
		}
	}
}

func TestMemoryDeleteScriptRemovesTheFileAndItsIndexLine(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude", "projects", "-work-app", "memory")
	writeTestFile(t, filepath.Join(dir, "MEMORY.md"), "- [Budget](budget.md) — cap\n- [Deploys](deploys.md) — fridays\n")
	writeTestFile(t, filepath.Join(dir, "budget.md"), "cap\n")
	writeTestFile(t, filepath.Join(dir, "deploys.md"), "fridays\n")

	if _, err := runScript(t, home, memoryDeleteScript("-work-app", "budget.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "budget.md")); !os.IsNotExist(err) {
		t.Fatalf("budget.md still exists: %v", err)
	}
	index, _ := os.ReadFile(filepath.Join(dir, "MEMORY.md"))
	if string(index) != "- [Deploys](deploys.md) — fridays\n" {
		t.Fatalf("index %q", index)
	}
	if _, err := os.Stat(filepath.Join(dir, "deploys.md")); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("bash", "-c", memoryDeleteScript("-work-app", "budget.md"))
	cmd.Env = append(os.Environ(), "HOME="+home)
	err := cmd.Run()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != memoryMissingExit {
		t.Fatalf("deleting twice: %v", err)
	}
}

func TestValidMemoryTarget(t *testing.T) {
	for _, target := range [][2]string{{"-home-user-app", "budget.md"}, {"-home-user", "a_b-c.1.md"}} {
		if !validMemoryTarget(target[0], target[1]) {
			t.Fatalf("rejected %v", target)
		}
	}
	for _, target := range [][2]string{{"..", "x.md"}, {"-home-user", "MEMORY.md"}, {"-home-user", "../x.md"}, {"a/b", "x.md"}, {"-home-user", ".x.md"}, {"-home-user", "x.txt"}, {"-home-user", "x'.md"}} {
		if validMemoryTarget(target[0], target[1]) {
			t.Fatalf("accepted %v", target)
		}
	}
}

func TestMemoryListScriptFindsTheFolderOfAProjectWithoutSessions(t *testing.T) {
	home := t.TempDir()
	notes := filepath.Join(home, "notes")
	writeTestFile(t, filepath.Join(notes, "CLAUDE.md"), "Use pnpm.\n")
	project := filepath.Join(home, ".claude", "projects", strings.ReplaceAll(notes, "/", "-"))
	writeTestFile(t, filepath.Join(project, "memory", "MEMORY.md"), "- [Deploy day](deploy-day.md) — Fridays\n")

	out, err := runScript(t, home, memoryListScript)
	if err != nil {
		t.Fatal(err)
	}
	listing := parseMemoryListing(string(out))
	if len(listing.Projects) != 1 || listing.Projects[0].Dir != notes {
		t.Fatalf("got projects %+v", listing.Projects)
	}
	if len(listing.Projects[0].Memories) != 2 {
		t.Fatalf("CLAUDE.md of the guessed folder is missing: %+v", listing.Projects[0].Memories)
	}
}

func TestMemoryListScriptFindsAFolderWhoseNameHasDotsAndDashes(t *testing.T) {
	home := t.TempDir()
	notes := filepath.Join(home, "ent.dev-brand")
	writeTestFile(t, filepath.Join(notes, "CLAUDE.md"), "Use pnpm.\n")
	key := regexp.MustCompile(`[^A-Za-z0-9]`).ReplaceAllString(notes, "-")
	writeTestFile(t, filepath.Join(home, ".claude", "projects", key, "memory", "MEMORY.md"), "- [Deploy day](deploy-day.md) — Fridays\n")

	out, err := runScript(t, home, memoryListScript)
	if err != nil {
		t.Fatal(err)
	}
	listing := parseMemoryListing(string(out))
	if len(listing.Projects) != 1 || listing.Projects[0].Dir != notes {
		t.Fatalf("got projects %+v", listing.Projects)
	}
}
