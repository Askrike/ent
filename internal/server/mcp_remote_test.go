package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Askrike/ent/extend"
)

func mcpSession(t *testing.T, endpoint string, header http.Header) (*sdk.ClientSession, error) {
	t.Helper()
	c := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil)
	return c.Connect(t.Context(), &sdk.StreamableClientTransport{Endpoint: endpoint, HTTPClient: &http.Client{Transport: headerTransport{header}}, MaxRetries: 0}, nil)
}

type headerTransport struct{ header http.Header }

func (h headerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	for k, v := range h.header {
		if k == "Host" {
			r.Host = v[0]
			continue
		}
		r.Header[k] = v
	}
	return http.DefaultTransport.RoundTrip(r)
}

func listSandboxesText(t *testing.T, session *sdk.ClientSession) string {
	t.Helper()
	res, err := session.CallTool(t.Context(), &sdk.CallToolParams{Name: "list_sandboxes", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("list_sandboxes failed: %+v", res.Content)
	}
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*sdk.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func TestRemoteMCPServesEntsToolsForAnAPIToken(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	bob := addUser(t, s, "bob", false)
	addSandbox(t, s, alice.ID, "sbalice1", "")
	addSandbox(t, s, bob.ID, "sbbob0001", "")
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()

	if _, err := mcpSession(t, srv.URL+"/mcp", nil); err == nil {
		t.Fatal("connected without a token")
	}
	session, err := mcpSession(t, srv.URL+"/mcp", http.Header{"Authorization": {"Bearer " + userToken(t, s, alice)}})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	tools, err := session.ListTools(t.Context(), nil)
	if err != nil || len(tools.Tools) < 10 {
		t.Fatalf("tools: %v %d", err, len(tools.Tools))
	}
	text := listSandboxesText(t, session)
	if !strings.Contains(text, "nsbalice1") || strings.Contains(text, "nsbbob0001") {
		t.Fatalf("alice sees %s", text)
	}
}

func TestExtensionsServeEntsToolsForOutsideIdentities(t *testing.T) {
	s := newTestServer(t)
	host := extensionHost{s}
	ctx := context.Background()

	first, err := host.EnsureExternalUser(ctx, extend.ExternalUser{Provider: "solvapay", Ref: "ppl_AbC123", Name: "Agent owner"})
	if err != nil {
		t.Fatal(err)
	}
	again, err := host.EnsureExternalUser(ctx, extend.ExternalUser{Provider: "solvapay", Ref: "ppl_AbC123"})
	if err != nil || again.ID != first.ID || first.Login != "solvapay-ppl_abc123" || first.Admin {
		t.Fatalf("first %+v again %+v %v", first, again, err)
	}
	other, _ := host.EnsureExternalUser(ctx, extend.ExternalUser{Provider: "solvapay", Ref: "ppl_other"})
	if other.ID == first.ID {
		t.Fatal("two identities share a user")
	}
	for _, bad := range []extend.ExternalUser{{Provider: "Solva Pay", Ref: "x"}, {Provider: "solvapay"}, {Provider: "solvapay", Ref: "a/b"}} {
		if _, err := host.EnsureExternalUser(ctx, bad); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	addSandbox(t, s, first.ID, "sbagent01", "")
	addSandbox(t, s, other.ID, "sbother01", "")

	srv := sdk.NewServer(&sdk.Implementation{Name: "ext", Version: "1"}, nil)
	if err := host.RegisterTools(ctx, srv, first.ID); err != nil {
		t.Fatal(err)
	}
	if err := host.RegisterTools(ctx, sdk.NewServer(&sdk.Implementation{Name: "ext", Version: "1"}, nil), "nobody"); err == nil {
		t.Fatal("registered tools for a user that does not exist")
	}
	web := httptest.NewServer(sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return srv }, nil))
	defer web.Close()
	session, err := mcpSession(t, web.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	text := listSandboxesText(t, session)
	if !strings.Contains(text, "nsbagent01") || strings.Contains(text, "nsbother01") {
		t.Fatalf("the agent owner sees %s", text)
	}
	tokenAgain, err := s.userToolToken(ctx, first.ID)
	if err != nil || tokenAgain != s.toolMCP.tokens[first.ID].raw {
		t.Fatal("the tool token was not reused")
	}
}

// ent runs behind a reverse proxy on loopback, so requests reach /mcp on
// 127.0.0.1 with the public Host header; they must not be refused as DNS
// rebinding.
func TestRemoteMCPAcceptsAPublicHostBehindALoopbackProxy(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	session, err := mcpSession(t, srv.URL+"/mcp", http.Header{
		"Authorization": {"Bearer " + userToken(t, s, alice)},
		"Host":          {"app.ent.example"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if _, err := session.ListTools(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
}
