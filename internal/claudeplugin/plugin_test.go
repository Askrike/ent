package claudeplugin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func filesByPath(t *testing.T) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, f := range Files("/usr/local/bin/bat-agent") {
		var v map[string]any
		if err := json.Unmarshal(f.Content, &v); err != nil {
			t.Fatalf("%s: %v", f.Path, err)
		}
		if f.Mode != 0o644 || f.Owner != "" {
			t.Fatalf("%s: mode %o owner %q", f.Path, f.Mode, f.Owner)
		}
		out[f.Path] = v
	}
	return out
}

func TestFiles(t *testing.T) {
	files := filesByPath(t)
	market := files["/opt/bat/claude-plugins/.claude-plugin/marketplace.json"]
	if market["name"] != "bat" || market["plugins"].([]any)[0].(map[string]any)["source"] != "./bat" {
		t.Fatal(market)
	}
	if files["/opt/bat/claude-plugins/bat/.claude-plugin/plugin.json"]["name"] != "bat" {
		t.Fatal("plugin manifest")
	}
	server := files["/opt/bat/claude-plugins/bat/.mcp.json"]["mcpServers"].(map[string]any)["bat"].(map[string]any)
	if server["command"] != "/usr/local/bin/bat-agent" || server["args"].([]any)[0] != "channel" {
		t.Fatal(server)
	}
	managed := files[ManagedSettings]
	if managed["channelsEnabled"] != true {
		t.Fatal("channels off")
	}
	if _, ok := managed["permissions"]; ok {
		t.Fatal("denying tools makes auto mode forbid ent's own scheduling tools as a workaround")
	}
	if env := managed["env"].(map[string]any); env["CLAUDE_CODE_DISABLE_CRON"] != "1" {
		t.Fatal(env)
	}
	hooks := managed["hooks"].(map[string]any)
	for _, e := range []string{"UserPromptSubmit", "Stop", "Notification"} {
		h := hooks[e].([]any)[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)
		if h["command"] != "/usr/local/bin/bat-agent hook 2>/dev/null || true" || h["type"] != "command" || h["timeout"] != float64(HookTimeoutSecs) {
			t.Fatalf("%s: %v", e, h)
		}
	}
}

func TestChannelFlag(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	settings := filepath.Join(dir, "managed-settings.json")
	if ChannelFlagFor(home, settings) != "" {
		t.Fatal("flag without anything installed")
	}
	for _, f := range Files("/x") {
		if f.Path == ManagedSettings {
			os.WriteFile(settings, f.Content, 0o644)
		}
	}
	if ChannelFlagFor(home, settings) != "" {
		t.Fatal("flag without the plugin")
	}
	plugins := filepath.Join(home, ".claude", "plugins", "installed_plugins.json")
	os.MkdirAll(filepath.Dir(plugins), 0o755)
	os.WriteFile(plugins, []byte(`{"version":2,"plugins":{"bat@bat":[{"scope":"user","installPath":"/home/user/.claude/plugins/cache/bat/bat/1.0.0"}]}}`), 0o644)
	if got := ChannelFlagFor(home, settings); got != "--channels plugin:bat@bat" {
		t.Fatalf("got %q", got)
	}
	os.WriteFile(settings, []byte(`{"channelsEnabled":false,"allowedChannelPlugins":[{"marketplace":"bat","plugin":"bat"}]}`), 0o644)
	if ChannelFlagFor(home, settings) != "" {
		t.Fatal("flag with channels off")
	}
}

func TestInstallScriptNeverFails(t *testing.T) {
	s := InstallScript("/usr/local/bin/bat-agent")
	for _, want := range []string{"plugin marketplace add '/opt/bat/claude-plugins' --scope user", "plugin install bat@bat --scope user", "runuser -u user", "|| true"} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q in\n%s", want, s)
		}
	}
}

func TestAwaitChannelFlagWaitsForAnInstallThatIsUnderWay(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	settings := filepath.Join(dir, "managed-settings.json")
	for _, f := range Files("/x") {
		if f.Path == ManagedSettings {
			os.WriteFile(settings, f.Content, 0o644)
		}
	}
	if got := AwaitChannelFlag(home, settings, 30*time.Millisecond, 5*time.Millisecond); got != "" {
		t.Fatalf("flag without the plugin: %q", got)
	}
	plugins := filepath.Join(home, ".claude", "plugins", "installed_plugins.json")
	os.MkdirAll(filepath.Dir(plugins), 0o755)
	go func() {
		time.Sleep(20 * time.Millisecond)
		os.WriteFile(plugins, []byte(`{"plugins":{"bat@bat":[]}}`), 0o644)
	}()
	if got := AwaitChannelFlag(home, settings, 2*time.Second, 5*time.Millisecond); got != ChannelFlag {
		t.Fatalf("got %q", got)
	}
}
