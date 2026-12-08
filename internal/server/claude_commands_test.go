package server

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
)

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCustomCommandsAreFoundForTheSessionFolder(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
	home := t.TempDir()
	writeFile(t, home+"/.claude/skills/deploy-docs/SKILL.md", "---\nname: deploy-docs\ndescription: Publish the docs site\n---\nbody")
	writeFile(t, home+"/.claude/commands/frontend/lint.md", "---\ndescription: >\n  Lint the web app\n  and fix what it can\n---\nRun pnpm lint")
	writeFile(t, home+"/.claude/commands/plain.md", "# Say hello politely\n\nHello")
	writeFile(t, home+"/shop/.claude/skills/review/SKILL.md", "---\ndescription: \"Shop specific review\"\n---\n")
	writeFile(t, home+"/other/.claude/skills/hidden/SKILL.md", "---\ndescription: not for this folder\n---\n")
	cmd := exec.Command("bash", "-c", "set -- "+shellQuote(home+"/shop/src")+"\n"+customCommandsScript)
	cmd.Env = append(os.Environ(), "HOME="+home)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]api.SlashCommand{}
	for _, command := range parseCustomCommands(string(out)) {
		got[command.Name] = command
	}
	want := map[string]api.SlashCommand{
		"deploy-docs":   {Name: "deploy-docs", Description: "Publish the docs site", Source: "skill"},
		"frontend:lint": {Name: "frontend:lint", Description: "Lint the web app and fix what it can", Source: "command"},
		"plain":         {Name: "plain", Description: "Say hello politely", Source: "command"},
		"review":        {Name: "review", Description: "Shop specific review", Source: "skill"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %#v", got)
	}
	for name, command := range want {
		if got[name] != command {
			t.Errorf("%s: got %#v, want %#v", name, got[name], command)
		}
	}
}

func TestMergedCommandsKeepBuiltinsAndLetCustomOnesWin(t *testing.T) {
	commands := mergeCommands([]api.SlashCommand{{Name: "review", Description: "Ours", Source: "skill"}, {Name: "simplify", Description: "Custom simplify", Source: "command"}})
	byName := map[string]api.SlashCommand{}
	for index, command := range commands {
		byName[command.Name] = command
		if index > 0 && commands[index-1].Name >= command.Name {
			t.Fatalf("not sorted at %s", command.Name)
		}
	}
	for _, name := range []string{"rewind", "mcp", "model", "clear", "compact", "permissions", "resume"} {
		if byName[name].Source != "built-in" {
			t.Errorf("missing built-in /%s", name)
		}
	}
	for _, name := range []string{"theme", "terminal-setup", "voice", "bat-sandboxes"} {
		if _, ok := byName[name]; ok {
			t.Errorf("/%s has no use in the dashboard and should not be offered", name)
		}
	}
	if byName["simplify"].Description != "Custom simplify" || byName["review"].Source != "skill" {
		t.Fatalf("custom commands should replace built-ins of the same name: %#v %#v", byName["simplify"], byName["review"])
	}
}

func TestCommandListsAreCachedBriefly(t *testing.T) {
	var cache commandCache
	start := time.Now()
	cache.put("sb\x00/home/user", start, []api.SlashCommand{{Name: "x"}})
	if got, ok := cache.get("sb\x00/home/user", start.Add(time.Minute)); !ok || len(got) != 1 {
		t.Fatal("a fresh list should come from the cache")
	}
	if _, ok := cache.get("sb\x00/home/user", start.Add(commandListTTL+time.Second)); ok {
		t.Fatal("an old list should be read again")
	}
}
