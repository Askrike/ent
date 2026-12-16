package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Askrike/ent/internal/client"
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
		if _, ok := schema.Properties["sandbox"]; ok && !slices.Contains([]string{"create_routine", "list_sessions"}, tool.Name) && !slices.Contains(schema.Required, "sandbox") {
			t.Errorf("%s takes a sandbox but does not require it", tool.Name)
		}
	}
}

func TestTemplateTools(t *testing.T) {
	session := connect(t)
	tools, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	properties := map[string]map[string]any{}
	for _, tool := range tools.Tools {
		b, _ := json.Marshal(tool.InputSchema)
		var schema struct {
			Properties map[string]any `json:"properties"`
		}
		json.Unmarshal(b, &schema)
		properties[tool.Name] = schema.Properties
	}
	for _, want := range []struct{ tool, property string }{
		{"save_template", "sandbox"},
		{"save_template", "setup"},
		{"create_sandbox", "from"},
		{"create_routine", "template"},
		{"send_message", "at"},
	} {
		props, ok := properties[want.tool]
		if !ok {
			t.Errorf("no %s tool", want.tool)
			continue
		}
		if _, ok := props[want.property]; !ok {
			t.Errorf("%s has no %s", want.tool, want.property)
		}
	}
	if _, ok := properties["list_templates"]; !ok {
		t.Error("no list_templates tool")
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

func TestReadFileScriptPagesThroughAFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "it's.txt")
	os.WriteFile(path, []byte("0123456789"), 0o644)
	run := func(script string) (string, string, error) {
		var stdout, stderr strings.Builder
		cmd := exec.Command("bash", "-c", script)
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		return stdout.String(), stderr.String(), err
	}
	out, _, err := run(readFileScript(path, 3, 4))
	if err != nil || out != "10\n3456" {
		t.Fatalf("got %q err %v", out, err)
	}
	big := filepath.Join(dir, "big.txt")
	os.WriteFile(big, []byte(strings.Repeat("y", 3<<20)), 0o644)
	out, stderr, err := run(readFileScript(big, 1<<20, 1<<20))
	if err != nil || out != fmt.Sprintf("%d\n%s", 3<<20, strings.Repeat("y", 1<<20)) {
		t.Fatalf("big file window: err %v stderr %q len %d", err, stderr, len(out))
	}
	_, stderr, err = run(readFileScript(filepath.Join(dir, "missing"), 0, 10))
	if err == nil || readFileError(stderr) != "No such file or directory" {
		t.Fatalf("missing file: %v %q", err, readFileError(stderr))
	}
}

func TestClipOutputKeepsHeadAndTail(t *testing.T) {
	if got := clipOutput("short"); got != "short" {
		t.Fatalf("short output changed: %q", got)
	}
	long := "HEAD" + strings.Repeat("x", 3*execOutputMax) + "TAIL"
	got := clipOutput(long)
	if !strings.HasPrefix(got, "HEAD") || !strings.HasSuffix(got, "TAIL") || !strings.Contains(got, "bytes omitted") || len(got) > execOutputMax+200 {
		t.Fatalf("clipped badly: len %d", len(got))
	}
}

func TestStaleVersionNote(t *testing.T) {
	for _, tc := range []struct {
		mine, server string
		stale        bool
	}{
		{"abc1234", "abc1234", false},
		{"dev", "abc1234", false},
		{"abc1234", "dev", false},
		{"abc1234", "", false},
		{"abc1234", "def5678", true},
	} {
		if got := staleVersionNote(tc.mine, tc.server) != ""; got != tc.stale {
			t.Errorf("%s vs %s: stale %v", tc.mine, tc.server, got)
		}
	}
}

func TestServerAnnouncesEntsPicture(t *testing.T) {
	icons := connect(t).InitializeResult().ServerInfo.Icons
	if len(icons) != 1 || !strings.HasPrefix(icons[0].Source, "data:image/png;base64,") || icons[0].MIMEType != "image/png" {
		t.Fatalf("server icons %+v", icons)
	}
}

func TestEveryEntToolTellsClientsWhetherItChangesThings(t *testing.T) {
	session := connect(t)
	tools, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if strings.HasPrefix(tool.Name, "desktop_") {
			continue
		}
		a := tool.Annotations
		if a == nil || a.Title == "" {
			t.Errorf("%s has no annotations; add it to readOnlyTools, destructiveTools or additiveTools", tool.Name)
			continue
		}
		if !a.ReadOnlyHint && a.DestructiveHint == nil {
			t.Errorf("%s changes things but does not say whether it is destructive", tool.Name)
		}
	}
	for _, names := range []map[string]string{readOnlyTools, destructiveTools, additiveTools} {
		for name := range names {
			if !slices.ContainsFunc(tools.Tools, func(tool *sdk.Tool) bool { return tool.Name == name }) {
				t.Errorf("annotations list %s, which is not a tool", name)
			}
		}
	}
}

func TestConnectorWaitsStayUnderTheClientTimeout(t *testing.T) {
	opts := Options{MaxWaitSeconds: 200}
	if got := opts.wait(0, 1800, 1800); got != 200 {
		t.Errorf("default wait %d", got)
	}
	if got := opts.wait(3600, 1800, 7200); got != 200 {
		t.Errorf("requested wait %d", got)
	}
	if got := opts.wait(30, 1800, 1800); got != 30 {
		t.Errorf("short wait %d", got)
	}
	if got := (Options{}).wait(0, 1800, 1800); got != 1800 {
		t.Errorf("unlimited default %d", got)
	}
}
