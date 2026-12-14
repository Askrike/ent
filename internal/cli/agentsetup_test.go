package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJSONSetupRenamesTheBatServerToEnt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp.json")
	os.WriteFile(path, []byte(`{"mcpServers":{"bat":{"command":"/usr/local/bin/bat","args":["mcp"]},"other":{"command":"x"}}}`), 0o600)
	if err := addJSONMCPServer(path, "/usr/local/bin/ent"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	var cfg struct {
		MCPServers map[string]map[string]any `json:"mcpServers"`
	}
	json.Unmarshal(b, &cfg)
	if _, ok := cfg.MCPServers["bat"]; ok {
		t.Fatalf("bat kept: %s", b)
	}
	if cfg.MCPServers["ent"]["command"] != "/usr/local/bin/ent" || cfg.MCPServers["other"] == nil {
		t.Fatalf("%s", b)
	}
}

func TestJSONSetupKeepsABatServerThatIsNotEnts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp.json")
	os.WriteFile(path, []byte(`{"mcpServers":{"bat":{"command":"bat-cat-server","args":[]}}}`), 0o600)
	if err := addJSONMCPServer(path, "/usr/local/bin/ent"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), "bat-cat-server") || !strings.Contains(string(b), `"ent"`) {
		t.Fatalf("%s", b)
	}
}

func TestTOMLSetupRenamesTheBatServerToEnt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	os.WriteFile(path, []byte("model = \"x\"\n\n[mcp_servers.bat]\ncommand = \"/usr/local/bin/bat\"\nargs = [\"mcp\"]\n"), 0o600)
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
