package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/anforsm/bat.dev/internal/client"
)

func connect(t *testing.T) *sdk.ClientSession {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"error":"sandbox not found"}`))
	}))
	t.Cleanup(api.Close)
	c, err := client.New(client.Config{URL: api.URL, Token: "t"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	serverTransport, clientTransport := sdk.NewInMemoryTransports()
	if _, err := newServer(c).Connect(ctx, serverTransport, nil); err != nil {
		t.Fatal(err)
	}
	session, err := sdk.NewClient(&sdk.Implementation{Name: "test"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return session
}

func TestEveryToolIsDescribedAndRequiresItsSandbox(t *testing.T) {
	session := connect(t)
	tools, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) < 20 {
		t.Fatalf("only %d tools", len(tools.Tools))
	}
	for _, tool := range tools.Tools {
		if tool.Description == "" {
			t.Errorf("%s has no description", tool.Name)
		}
		b, _ := json.Marshal(tool.InputSchema)
		var schema struct {
			Properties map[string]any `json:"properties"`
			Required   []string       `json:"required"`
		}
		json.Unmarshal(b, &schema)
		if _, ok := schema.Properties["sandbox"]; ok && !slices.Contains(schema.Required, "sandbox") {
			t.Errorf("%s takes a sandbox but does not require it", tool.Name)
		}
	}
}

func TestFailuresAreToolErrors(t *testing.T) {
	session := connect(t)
	for _, call := range []sdk.CallToolParams{
		{Name: "get_sandbox", Arguments: map[string]any{"sandbox": "nope"}},
		{Name: "exec", Arguments: map[string]any{"sandbox": "nope", "command": "true"}},
		{Name: "desktop_screenshot", Arguments: map[string]any{"sandbox": "nope"}},
	} {
		res, err := session.CallTool(context.Background(), &call)
		if err != nil {
			t.Fatalf("%s: protocol error %v", call.Name, err)
		}
		if !res.IsError {
			t.Fatalf("%s: IsError = false", call.Name)
		}
		text := res.Content[0].(*sdk.TextContent).Text
		if !strings.Contains(text, `sandbox "nope" not found`) {
			t.Fatalf("%s: %q", call.Name, text)
		}
	}
}

func TestWriteFileScriptHandlesLargeFiles(t *testing.T) {
	home := t.TempDir()
	content := strings.Repeat("x", 1<<20)
	cmd := exec.Command("bash", "-c", writeFileScript("deep/dir/big.txt"))
	cmd.Dir = home
	cmd.Stdin = strings.NewReader(content)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	b, err := os.ReadFile(filepath.Join(home, "deep", "dir", "big.txt"))
	if err != nil || len(b) != len(content) {
		t.Fatalf("wrote %d bytes, %v", len(b), err)
	}
}
