package claudeplugin

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/anforsm/bat.dev/internal/agentproto"
)

const (
	Marketplace     = "bat"
	Plugin          = "bat"
	ServerName      = "bat"
	MarketplaceDir  = "/opt/bat/claude-plugins"
	ManagedSettings = "/etc/claude-code/managed-settings.json"
	ChannelFlag     = "--channels plugin:" + Plugin + "@" + Marketplace
	HookTimeoutSecs = 5
	PluginID        = Plugin + "@" + Marketplace
	SandboxUser     = "user"
	SandboxUserHome = "/home/user"
)

var hookEvents = []string{"UserPromptSubmit", "Stop", "Notification"}

var deniedTools = []string{"CronCreate", "CronList", "CronDelete"}

type marketplaceOwner struct {
	Name string `json:"name"`
}

type marketplaceEntry struct {
	Name        string `json:"name"`
	Source      string `json:"source"`
	Description string `json:"description"`
}

type marketplaceManifest struct {
	Name    string             `json:"name"`
	Owner   marketplaceOwner   `json:"owner"`
	Plugins []marketplaceEntry `json:"plugins"`
}

type pluginManifest struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
}

type mcpServer struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

type mcpConfig struct {
	MCPServers map[string]mcpServer `json:"mcpServers"`
}

type allowedChannelPlugin struct {
	Marketplace string `json:"marketplace"`
	Plugin      string `json:"plugin"`
}

type hookCommand struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

type hookMatcher struct {
	Hooks []hookCommand `json:"hooks"`
}

type permissions struct {
	Deny []string `json:"deny"`
}

type managedSettings struct {
	ChannelsEnabled       bool                     `json:"channelsEnabled"`
	AllowedChannelPlugins []allowedChannelPlugin   `json:"allowedChannelPlugins"`
	Permissions           permissions              `json:"permissions"`
	Hooks                 map[string][]hookMatcher `json:"hooks"`
}

const pluginDescription = "båt: messages from the dashboard, phone, routines and Slack, and tools to schedule work."

func pluginDir() string {
	return filepath.Join(MarketplaceDir, Plugin)
}

func jsonFile(path string, v any) agentproto.File {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		panic(err)
	}
	return agentproto.File{Path: path, Mode: 0o644, Content: append(b, '\n')}
}

func Settings(agentBinary string) managedSettings {
	hook := []hookMatcher{{Hooks: []hookCommand{{Type: "command", Command: agentBinary + " hook 2>/dev/null || true", Timeout: HookTimeoutSecs}}}}
	hooks := map[string][]hookMatcher{}
	for _, e := range hookEvents {
		hooks[e] = hook
	}
	return managedSettings{
		ChannelsEnabled:       true,
		AllowedChannelPlugins: []allowedChannelPlugin{{Marketplace: Marketplace, Plugin: Plugin}},
		Permissions:           permissions{Deny: deniedTools},
		Hooks:                 hooks,
	}
}

func Files(agentBinary string) []agentproto.File {
	return []agentproto.File{
		jsonFile(filepath.Join(MarketplaceDir, ".claude-plugin", "marketplace.json"), marketplaceManifest{
			Name:    Marketplace,
			Owner:   marketplaceOwner{Name: "båt"},
			Plugins: []marketplaceEntry{{Name: Plugin, Source: "./" + Plugin, Description: pluginDescription}},
		}),
		jsonFile(filepath.Join(pluginDir(), ".claude-plugin", "plugin.json"), pluginManifest{
			Name:        Plugin,
			Version:     "1.0.0",
			Description: pluginDescription,
		}),
		jsonFile(filepath.Join(pluginDir(), ".mcp.json"), mcpConfig{MCPServers: map[string]mcpServer{
			ServerName: {Command: agentBinary, Args: []string{"channel"}},
		}}),
		jsonFile(ManagedSettings, Settings(agentBinary)),
	}
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func InstallScript(agentBinary string) string {
	return fmt.Sprintf(`(
claude_bin=$(runuser -u %[1]s -- bash -lc 'command -v claude' 2>/dev/null)
[ -n "$claude_bin" ] || claude_bin=%[2]s/.local/bin/claude
[ -x "$claude_bin" ] || exit 0
as_user() { runuser -u %[1]s -- env HOME=%[2]s timeout 60 "$claude_bin" "$@" >/dev/null 2>&1; }
as_user plugin marketplace add %[3]s --scope user
as_user plugin install %[4]s --scope user
) </dev/null >/dev/null 2>&1 || true`, SandboxUser, SandboxUserHome, shellQuote(MarketplaceDir), PluginID)
}

type installedPlugins struct {
	Plugins map[string]json.RawMessage `json:"plugins"`
}

func Installed(home string) bool {
	b, err := os.ReadFile(filepath.Join(home, ".claude", "plugins", "installed_plugins.json"))
	if err != nil {
		return false
	}
	var ip installedPlugins
	if json.Unmarshal(b, &ip) != nil {
		return false
	}
	_, ok := ip.Plugins[PluginID]
	return ok
}

func Allowed(settingsPath string) bool {
	b, err := os.ReadFile(settingsPath)
	if err != nil {
		return false
	}
	var s managedSettings
	if json.Unmarshal(b, &s) != nil || !s.ChannelsEnabled {
		return false
	}
	return slices.Contains(s.AllowedChannelPlugins, allowedChannelPlugin{Marketplace: Marketplace, Plugin: Plugin})
}

func ChannelFlagFor(home, settingsPath string) string {
	if Allowed(settingsPath) && Installed(home) {
		return ChannelFlag
	}
	return ""
}

func AwaitChannelFlag(home, settingsPath string, within, poll time.Duration) string {
	if !Allowed(settingsPath) {
		return ""
	}
	deadline := time.Now().Add(within)
	for !Installed(home) {
		if !time.Now().Before(deadline) {
			return ""
		}
		time.Sleep(poll)
	}
	return ChannelFlag
}
