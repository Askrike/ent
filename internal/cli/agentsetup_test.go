package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestJSONSetupAddsEntAndKeepsOtherServers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp.json")
	os.WriteFile(path, []byte(`{"mcpServers":{"other":{"command":"x"}}}`), 0o600)
	if err := addJSONMCPServer(path, "/usr/local/bin/ent"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	var cfg struct {
		MCPServers map[string]map[string]any `json:"mcpServers"`
	}
	json.Unmarshal(b, &cfg)
	if cfg.MCPServers["ent"]["command"] != "/usr/local/bin/ent" || cfg.MCPServers["other"] == nil {
		t.Fatalf("%s", b)
	}
}

func TestTOMLSetupReplacesTheEntServer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	os.WriteFile(path, []byte("model = \"x\"\n\n[mcp_servers.ent]\ncommand = \"/opt/old/ent\"\nargs = [\"mcp\"]\n"), 0o600)
	if err := addTOMLMCPServer(path, "/usr/local/bin/ent"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	want := "model = \"x\"\n\n[mcp_servers.ent]\ncommand = \"/usr/local/bin/ent\"\nargs = [\"mcp\"]\n"
	if string(b) != want {
		t.Fatalf("got\n%s", b)
	}
	if err := addTOMLMCPServer(path, "/usr/local/bin/ent"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != want {
		t.Fatalf("second run got\n%s", b)
	}
}
