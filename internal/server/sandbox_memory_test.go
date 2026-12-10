package server

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/anforsm/bat.dev/internal/agentproto"
	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/store"
)

var toolHeadings = map[string]string{
	api.ToolBrowser:  "## Browser",
	api.ToolDevTools: "## Chrome DevTools",
	api.ToolAndroid:  "## Android",
	api.ToolDesktop:  "## Desktop",
}

func TestSandboxMemoryFollowsTools(t *testing.T) {
	everything := sandboxMemory(store.SandboxRecord{})
	for tool, heading := range toolHeadings {
		if !strings.Contains(everything, heading) {
			t.Errorf("a sandbox with every tool on lacks %q", heading)
		}
		without := sandboxMemory(store.SandboxRecord{DisabledTools: []string{tool}})
		if strings.Contains(without, heading) {
			t.Errorf("turning %s off kept %q", tool, heading)
		}
		for other, otherHeading := range toolHeadings {
			if other != tool && !strings.Contains(without, otherHeading) {
				t.Errorf("turning %s off also dropped %q", tool, otherHeading)
			}
		}
		if !strings.Contains(without, "## Previews") {
			t.Errorf("turning %s off dropped the previews section", tool)
		}
	}
}

func TestToolMCPServers(t *testing.T) {
	all := toolMCPServers(store.SandboxRecord{})
	for _, tool := range []string{api.ToolBrowser, api.ToolDevTools, api.ToolDesktop} {
		if all[tool] == nil {
			t.Errorf("%s MCP server missing with every tool on", tool)
		}
	}
	if _, ok := all[api.ToolAndroid]; ok {
		t.Error("android has no MCP server of its own")
	}
	off := toolMCPServers(store.SandboxRecord{DisabledTools: []string{api.ToolDevTools}})
	if value, ok := off[api.ToolDevTools]; !ok || value != nil {
		t.Errorf("a turned-off server must be written as null so the merge removes it, got %v", value)
	}
	if off[api.ToolBrowser] == nil {
		t.Error("turning devtools off removed the browser server")
	}
}

func TestEverySandboxGetsTheBatSkillWithEveryReferenceItLists(t *testing.T) {
	files := sandboxSkillFiles(sandboxPlaceholders("", "", store.SandboxRecord{}))
	byPath := map[string]string{}
	for _, f := range files {
		if f.Owner != "user" {
			t.Errorf("%s is owned by %q, want user so Claude can read and replace it", f.Path, f.Owner)
		}
		byPath[f.Path] = string(f.Content)
	}
	skillDir := path.Join(sandboxSkillsDir, "bat")
	skill, ok := byPath[path.Join(skillDir, "SKILL.md")]
	if !ok {
		t.Fatalf("no %s/SKILL.md among %d files", skillDir, len(files))
	}
	if !strings.HasPrefix(skill, "---\nname: bat\ndescription: ") {
		t.Error("the bat skill does not start with frontmatter naming it")
	}
	for p := range byPath {
		if strings.HasPrefix(p, skillDir+"/reference/") && !strings.Contains(skill, "`"+strings.TrimPrefix(p, skillDir+"/")+"`") {
			t.Errorf("SKILL.md never points to %s", p)
		}
	}
	for _, listed := range regexp.MustCompile("`(reference/[a-z-]+\\.md)`").FindAllStringSubmatch(skill, -1) {
		if _, ok := byPath[path.Join(skillDir, listed[1])]; !ok {
			t.Errorf("SKILL.md points to %s, which is not shipped", listed[1])
		}
	}
	if !strings.Contains(sandboxMemory(store.SandboxRecord{}), "`~/.claude/skills/bat`") {
		t.Error("the sandbox CLAUDE.md never points to the bat skill")
	}
	if slices.Contains(retiredSandboxSkills, "bat") {
		t.Error("the bat skill is listed as retired, so every configure would delete it")
	}
}

func TestSandboxLinksAreWrittenOutForThisSandbox(t *testing.T) {
	rec := store.SandboxRecord{Sandbox: api.Sandbox{ID: "sb123", Name: "salty-sloop"}}
	placeholders := sandboxPlaceholders("https://bat.example.com", "bat.example.com", rec)
	memory := placeholders.Replace(sandboxMemory(rec))
	if !strings.Contains(memory, "https://bat.example.com/sandboxes/salty-sloop?tab=desktop") {
		t.Error("the CLAUDE.md desktop link is not written out for this sandbox")
	}
	for _, f := range append(sandboxSkillFiles(placeholders), agentproto.File{Path: "CLAUDE.md", Content: []byte(memory)}) {
		for _, variable := range []string{"$BAT_URL", "$BAT_SANDBOX_NAME", "$BAT_SANDBOX_ID", "$BAT_PREVIEW_DOMAIN"} {
			if strings.Contains(string(f.Content), variable) {
				t.Errorf("%s still says %s, which Claude tends to hand the user unexpanded", f.Path, variable)
			}
		}
	}
}
