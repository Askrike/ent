package api

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

type Tool struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

const (
	ToolDesktop  = "desktop"
	ToolBrowser  = "browser"
	ToolDevTools = "devtools"
	ToolAndroid  = "android"
)

var Tools = []Tool{
	{ID: ToolBrowser, Name: "Browser", Description: "Playwright MCP server driving Chrome on the desktop, plus the agent-browser and playwright-cli commands with WebKit and Firefox for Safari and Firefox checks"},
	{ID: ToolDevTools, Name: "Chrome DevTools", Description: "Chrome DevTools MCP server on the same Chrome: console with stack traces, network, performance traces, Lighthouse and device emulation"},
	{ID: ToolAndroid, Name: "Android", Description: "An Android 14 phone in the sandbox (bat-android), driven with agent-device and inspected through its WebView DevTools, mirrored on the desktop"},
	{ID: ToolDesktop, Name: "Desktop", Description: "MCP server that sees the whole desktop and drives any app with mouse and keyboard"},
}

func ToolIDs() []string {
	ids := make([]string, len(Tools))
	for i, t := range Tools {
		ids[i] = t.ID
	}
	return ids
}

func ValidTool(id string) bool {
	return slices.Contains(ToolIDs(), id)
}

func ValidateTools(tools map[string]bool) error {
	for id := range tools {
		if !ValidTool(id) {
			return fmt.Errorf("unknown tool %q; tools are %s", id, strings.Join(ToolIDs(), ", "))
		}
	}
	return nil
}

func ToolStates(disabled []string) map[string]bool {
	states := make(map[string]bool, len(Tools))
	for _, t := range Tools {
		states[t.ID] = !slices.Contains(disabled, t.ID)
	}
	return states
}

func ApplyTools(disabled []string, changes map[string]bool) []string {
	states := ToolStates(disabled)
	for id, enabled := range changes {
		states[id] = enabled
	}
	out := []string{}
	for id, enabled := range states {
		if !enabled {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}
