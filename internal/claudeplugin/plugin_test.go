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
	for _, f := range Files("/usr/local/bin/ent-agent") {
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
	market := files["/opt/ent/claude-marketplace/.claude-plugin/marketplace.json"]
	if market["name"] != "ent" || market["plugins"].([]any)[0].(map[string]any)["source"] != "./ent" {
		t.Fatal(market)
	}
	if files["/opt/ent/claude-marketplace/ent/.claude-plugin/plugin.json"]["name"] != "ent" {
		t.Fatal("plugin manifest")
	}
	server := files["/opt/ent/claude-marketplace/ent/.mcp.json"]["mcpServers"].(map[string]any)["ent"].(map[string]any)
	if server["command"] != "/usr/local/bin/ent-agent" || server["args"].([]any)[0] != "channel" {
		t.Fatal(server)
	}
	managed := files[ManagedSettings]
	if managed["channelsEnabled"] != true {
		t.Fatal("channels off")
	}
	allowedPlugins, _ := json.Marshal(managed["allowedChannelPlugins"])
	if string(allowedPlugins) != `[{"marketplace":"ent","plugin":"ent"}]` {
		t.Fatalf("allowed channel plugins %s", allowedPlugins)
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
		if h["command"] != "/usr/local/bin/ent-agent hook 2>/dev/null || true" || h["type"] != "command" || h["timeout"] != float64(HookTimeoutSecs) {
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
	os.WriteFile(plugins, []byte(`{"version":2,"plugins":{"other@elsewhere":[]}}`), 0o644)
	if got := ChannelFlagFor(home, settings); got != "" {
		t.Fatalf("flag for another plugin: %q", got)
	}
	os.WriteFile(plugins, []byte(`{"version":2,"plugins":{"ent@ent":[]}}`), 0o644)
	if got := ChannelFlagFor(home, settings); got != "--channels plugin:ent@ent" {
		t.Fatalf("got %q", got)
	}
	os.WriteFile(settings, []byte(`{"channelsEnabled":true,"allowedChannelPlugins":[{"marketplace":"other","plugin":"other"}]}`), 0o644)
	if got := ChannelFlagFor(home, settings); got != "" {
		t.Fatalf("flag for a plugin the managed settings do not allow: %q", got)
	}
	if got := AwaitChannelFlag(home, settings, 0, time.Millisecond); got != "" {
		t.Fatalf("await with ent not allowed got %q", got)
	}
	os.WriteFile(settings, []byte(`{"channelsEnabled":false,"allowedChannelPlugins":[{"marketplace":"ent","plugin":"ent"}]}`), 0o644)
	if ChannelFlagFor(home, settings) != "" {
		t.Fatal("flag with channels off")
	}
}

func TestInstallScriptNeverFails(t *testing.T) {
	s := InstallScript("/usr/local/bin/ent-agent")
	for _, want := range []string{"plugin marketplace add '/opt/ent/claude-marketplace' --scope user", "plugin install ent@ent --scope user", "runuser -u user", "|| true"} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q in\n%s", want, s)
		}
	}
}

func TestAwaitChannelFlagGivesUpWhenEntNeverArrives(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	settings := filepath.Join(dir, "managed-settings.json")
	managed, _ := json.Marshal(Settings("/x"))
	os.WriteFile(settings, managed, 0o644)
	if got := AwaitChannelFlag(home, settings, 20*time.Millisecond, 5*time.Millisecond); got != "" {
		t.Fatalf("got %q", got)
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
		os.WriteFile(plugins, []byte(`{"plugins":{"ent@ent":[]}}`), 0o644)
	}()
	if got := AwaitChannelFlag(home, settings, 2*time.Second, 5*time.Millisecond); got != ChannelFlag {
		t.Fatalf("got %q", got)
	}
}
