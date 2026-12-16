package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

func TestReadOnlyRoutesAreRegisteredReads(t *testing.T) {
	registered := map[string]bool{}
	for _, r := range registeredRoutes(t) {
		registered[r.pattern] = true
	}
	for pattern := range readOnlyRoutes {
		if !strings.HasPrefix(pattern, "GET ") && pattern != "/mcp" {
			t.Errorf("%s: read-only tokens only reach GET routes", pattern)
		}
		if !registered[pattern] {
			t.Errorf("%s: not a registered route", pattern)
		}
	}
	for _, unsafe := range []string{
		"GET /api/v1/env",
		"GET /api/v1/logins",
		"GET /api/v1/tokens",
		"GET /api/v1/integrations",
		"GET /api/v1/sandboxes/{id}/terminal",
		"GET /api/v1/sandboxes/{id}/vnc",
		"GET /api/v1/sandboxes/{id}/connect",
		"GET /api/v1/sandboxes/{id}/backup",
	} {
		if readOnlyRoutes[unsafe] {
			t.Errorf("%s reads secrets or takes input, so read-only tokens must not reach it", unsafe)
		}
	}
}

func createToken(t *testing.T, s *Server, token, body string) api.APIToken {
	t.Helper()
	got := callBody(s, "POST", "/api/v1/tokens", token, body)
	if got.Code != http.StatusCreated {
		t.Fatalf("create token %s: %d %s", body, got.Code, got.Body)
	}
	return decode[api.APIToken](t, got)
}

func TestReadOnlyTokensReadButChangeNothing(t *testing.T) {
	s := newTestServer(t)
	admin := addUser(t, s, "root", true)
	full := userToken(t, s, admin)
	addSandbox(t, s, admin.ID, "sbmine", "")
	ro := createToken(t, s, full, `{"name":"dash","readOnly":true}`)
	if !ro.ReadOnly || ro.Limited {
		t.Fatalf("scope: %+v", ro)
	}
	for _, path := range []string{"/api/v1/me", "/api/v1/sandboxes", "/api/v1/sandboxes/sbmine", "/api/v1/routines"} {
		if got := callBody(s, "GET", path, ro.Token, ""); got.Code != http.StatusOK {
			t.Errorf("GET %s: %d %s", path, got.Code, got.Body)
		}
	}
	listed := decode[[]api.Sandbox](t, callBody(s, "GET", "/api/v1/sandboxes", ro.Token, ""))
	if len(listed) != 1 {
		t.Fatalf("listed %+v", listed)
	}
	for _, c := range []struct{ method, path, body string }{
		{"POST", "/api/v1/sandboxes", `{"name":"x"}`},
		{"DELETE", "/api/v1/sandboxes/sbmine", ""},
		{"POST", "/api/v1/sandboxes/sbmine/exec", `{"command":"id"}`},
		{"POST", "/api/v1/tokens", `{"name":"escalate"}`},
		{"GET", "/api/v1/tokens", ""},
		{"GET", "/api/v1/env", ""},
		{"GET", "/api/v1/logins", ""},
		{"GET", "/api/v1/admin/users", ""},
		{"GET", "/api/v1/sandboxes/sbmine/terminal", ""},
		{"POST", "/api/v1/auth/login-link", ""},
		{"POST", "/api/v1/auth/device/approve", `{"userCode":"BCDF-GHJK-LMNP"}`},
	} {
		got := callBody(s, c.method, c.path, ro.Token, c.body)
		if got.Code != http.StatusForbidden {
			t.Errorf("%s %s with a read-only token: %d %s", c.method, c.path, got.Code, got.Body)
		}
	}
	mcpInit := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`
	if got := mcpCall(s, ro.Token, mcpInit); got.Code != http.StatusOK {
		t.Errorf("a read-only token can't open the remote MCP server: %d %s", got.Code, got.Body)
	}
	listed = nil
	if got := mcpCall(s, ro.Token, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_sandboxes","arguments":{}}}`); !strings.Contains(got.Body.String(), "nsbmine") {
		t.Errorf("a read-only token can't list sandboxes over MCP: %s", got.Body)
	}
	if got := mcpCall(s, ro.Token, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"create_sandbox","arguments":{"name":"x"}}}`); !strings.Contains(got.Body.String(), "read-only") {
		t.Errorf("a read-only token created a sandbox over MCP: %s", got.Body)
	}
	if p, ok := s.tokenPrincipal(t.Context(), ro.Token); !ok || p.admin() {
		t.Fatal("a read-only token of an admin carries admin rights")
	}
}

func TestLimitedTokensReachOnlyTheirSandboxes(t *testing.T) {
	s := newTestServer(t)
	ctx := t.Context()
	alice := addUser(t, s, "alice", true)
	bob := addUser(t, s, "bob", false)
	full := userToken(t, s, alice)
	addSandbox(t, s, alice.ID, "sbgranted", "")
	addSandbox(t, s, alice.ID, "sbchild", "sbgranted")
	addSandbox(t, s, alice.ID, "sbprivate", "")
	addSandbox(t, s, bob.ID, "sbbob", "")
	adminBox := addSandbox(t, s, alice.ID, "sbadmin", "")
	if err := s.store.SetSandboxAdmin(ctx, adminBox.ID, true); err != nil {
		t.Fatal(err)
	}

	for _, body := range []string{
		`{"name":"x","sandboxes":["sbbob"]}`,
		`{"name":"x","sandboxes":["nowhere"]}`,
		`{"name":"x","sandboxes":["sbadmin"]}`,
	} {
		if got := callBody(s, "POST", "/api/v1/tokens", full, body); got.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", body, got.Code, got.Body)
		}
	}

	ci := createToken(t, s, full, `{"name":"ci","sandboxes":["nsbgranted","sbgranted"]}`)
	if !ci.Limited || len(ci.Sandboxes) != 1 || ci.Sandboxes[0].ID != "sbgranted" {
		t.Fatalf("scope: %+v", ci)
	}
	p, ok := s.tokenPrincipal(ctx, ci.Token)
	if !ok || !p.scoped() || p.admin() {
		t.Fatalf("principal %+v", p)
	}
	listed := decode[[]api.Sandbox](t, callBody(s, "GET", "/api/v1/sandboxes", ci.Token, ""))
	names := map[string]bool{}
	for _, sb := range listed {
		names[sb.ID] = true
	}
	if len(names) != 2 || !names["sbgranted"] || !names["sbchild"] {
		t.Fatalf("a limited token lists %v", names)
	}
	for id, want := range map[string]int{"sbgranted": http.StatusOK, "sbchild": http.StatusOK, "sbprivate": http.StatusNotFound, "sbbob": http.StatusNotFound, "sbadmin": http.StatusNotFound} {
		if got := callBody(s, "GET", "/api/v1/sandboxes/"+id, ci.Token, ""); got.Code != want {
			t.Errorf("GET %s: %d, want %d", id, got.Code, want)
		}
	}
	if err := s.store.SetSandboxAdmin(ctx, "sbgranted", true); err != nil {
		t.Fatal(err)
	}
	if got := callBody(s, "GET", "/api/v1/sandboxes/sbgranted", ci.Token, ""); got.Code != http.StatusNotFound {
		t.Errorf("a limited token reached a sandbox after it became an admin sandbox: %d", got.Code)
	}
	if err := s.store.SetSandboxAdmin(ctx, "sbgranted", false); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/api/v1/tokens", ""},
		{"POST", "/api/v1/tokens", `{"name":"escalate"}`},
		{"GET", "/api/v1/env", ""},
		{"GET", "/api/v1/admin/users", ""},
		{"POST", "/api/v1/routines", `{}`},
		{"POST", "/api/v1/auth/login-link", ""},
		{"PATCH", "/api/v1/sandboxes/sbgranted", `{"admin":true}`},
	} {
		if got := callBody(s, c.method, c.path, ci.Token, c.body); got.Code != http.StatusForbidden {
			t.Errorf("%s %s with a limited token: %d %s", c.method, c.path, got.Code, got.Body)
		}
	}

	made := store.SandboxRecord{Sandbox: api.Sandbox{ID: "sbmade", Name: "made", NodeID: "node", State: api.SandboxStopped, Size: "small", UserID: alice.ID}, CreatedByToken: p.tokenID}
	if err := s.store.CreateSandbox(ctx, made); err != nil {
		t.Fatal(err)
	}
	addSandbox(t, s, alice.ID, "sbgrandchild", "sbmade")
	for _, id := range []string{"sbmade", "sbgrandchild"} {
		if got := callBody(s, "GET", "/api/v1/sandboxes/"+id, ci.Token, ""); got.Code != http.StatusOK {
			t.Errorf("a limited token can't reach %s, which it created: %d", id, got.Code)
		}
	}
	tokens := decode[[]api.APIToken](t, callBody(s, "GET", "/api/v1/tokens", full, ""))
	var shown api.APIToken
	for _, tok := range tokens {
		if tok.ID == ci.ID {
			shown = tok
		}
	}
	if !shown.Limited || len(shown.Sandboxes) != 2 || shown.Sandboxes[0].ID != "sbgranted" || !shown.Sandboxes[1].Created {
		t.Fatalf("listed scope: %+v", shown)
	}
	if got := callBody(s, "DELETE", "/api/v1/tokens/"+ci.ID, full, ""); got.Code != http.StatusNoContent {
		t.Fatalf("revoke: %d", got.Code)
	}
	if reached, _ := s.store.TokenReaches(ctx, ci.ID, "sbgranted"); reached {
		t.Fatal("a revoked token's sandboxes were kept")
	}
	if got := callBody(s, "GET", "/api/v1/sandboxes/sbmade", full, ""); got.Code != http.StatusOK {
		t.Fatalf("revoking the token took its sandbox from the owner: %d", got.Code)
	}
}

func TestIsolatedTokensStartWithNoSandboxes(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	full := userToken(t, s, alice)
	addSandbox(t, s, alice.ID, "sbmine", "")
	iso := createToken(t, s, full, `{"name":"ci","limited":true}`)
	if !iso.Limited || iso.ReadOnly || len(iso.Sandboxes) != 0 {
		t.Fatalf("scope %+v", iso)
	}
	listed := decode[[]api.Sandbox](t, callBody(s, "GET", "/api/v1/sandboxes", iso.Token, ""))
	if len(listed) != 0 {
		t.Fatalf("an isolated token sees %+v", listed)
	}
	if got := callBody(s, "POST", "/api/v1/tokens", full, `{"name":"x","limited":true,"readOnly":true}`); got.Code != http.StatusBadRequest {
		t.Fatalf("a read-only token that could read nothing was made: %d", got.Code)
	}
	reader := createToken(t, s, full, `{"name":"x","readOnly":true,"sandboxes":["sbmine"]}`)
	if got := callBody(s, "POST", "/api/v1/sandboxes", reader.Token, `{"name":"x"}`); got.Code != http.StatusForbidden {
		t.Fatalf("a read-only limited token created a sandbox: %d", got.Code)
	}
	if got := callBody(s, "GET", "/api/v1/sandboxes/sbmine", reader.Token, ""); got.Code != http.StatusOK {
		t.Fatalf("a read-only limited token can't read its sandbox: %d", got.Code)
	}
}

func mcpCall(s *Server, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}
