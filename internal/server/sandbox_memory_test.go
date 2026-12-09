package server

import (
	"strings"
	"testing"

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
