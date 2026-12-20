package server

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

var fullAccessRoutes = []string{
	"DELETE /api/v1/apps/{app}/connection",
	"DELETE /api/v1/env/{key}",
	"DELETE /api/v1/integrations/claude",
	"DELETE /api/v1/integrations/claude/accounts/{id}",
	"DELETE /api/v1/integrations/github/token",
	"DELETE /api/v1/logins/{lid}",
	"DELETE /api/v1/logins/{lid}/sandboxes/{sid}",
	"DELETE /api/v1/push/subscriptions",
	"DELETE /api/v1/sandboxes/{id}/members/{user}",
	"DELETE /api/v1/sandboxes/{id}/membership",
	"DELETE /api/v1/slack/links/{team}/{user}",
	"DELETE /api/v1/tokens/{id}",
	"GET /api/v1/apps",
	"GET /api/v1/apps/requests",
	"GET /api/v1/auth/device/info",
	"GET /api/v1/env",
	"GET /api/v1/events",
	"GET /api/v1/github/repos",
	"GET /api/v1/integrations",
	"GET /api/v1/integrations/claude/accounts",
	"GET /api/v1/login-requests/{rid}",
	"GET /api/v1/logins",
	"GET /api/v1/pages/{ext}/{page}",
	"GET /api/v1/push/key",
	"GET /api/v1/sandboxes/{id}/login-requests",
	"GET /api/v1/sandboxes/{id}/login-requests/{rid}",
	"GET /api/v1/sandboxes/{id}/members",
	"GET /api/v1/secret-requests",
	"GET /api/v1/slack",
	"GET /api/v1/tokens",
	"PATCH /api/v1/integrations/claude/accounts/{id}",
	"PATCH /api/v1/logins/{lid}",
	"POST /api/v1/apps/requests/{rid}/decline",
	"POST /api/v1/apps/requests/{rid}/paid",
	"POST /api/v1/apps/{app}/key",
	"POST /api/v1/auth/device/approve",
	"POST /api/v1/auth/login-link",
	"POST /api/v1/auth/sign-out-everywhere",
	"POST /api/v1/automation/pause",
	"POST /api/v1/automation/resume",
	"POST /api/v1/automation/stop",
	"POST /api/v1/integrations/claude/accounts/{id}/activate",
	"POST /api/v1/integrations/claude/login",
	"POST /api/v1/integrations/claude/login/complete",
	"POST /api/v1/integrations/github/sync",
	"POST /api/v1/logins",
	"POST /api/v1/logins/{lid}/reveal",
	"POST /api/v1/pages/{ext}/{page}/actions/{action}",
	"POST /api/v1/push/subscriptions",
	"POST /api/v1/push/test",
	"POST /api/v1/sandboxes/{id}/login-requests/{rid}/answer",
	"POST /api/v1/sandboxes/{id}/login-requests/{rid}/cookies",
	"POST /api/v1/secret-requests/{rid}",
	"POST /api/v1/secret-requests/{rid}/decline",
	"POST /api/v1/tokens",
	"PUT /api/v1/env",
	"PUT /api/v1/integrations/ai-search",
	"PUT /api/v1/integrations/auto-stop",
	"PUT /api/v1/integrations/claude",
	"PUT /api/v1/integrations/claude/auto-switch",
	"PUT /api/v1/integrations/git",
	"PUT /api/v1/integrations/github/token",
	"PUT /api/v1/integrations/sandbox-access",
	"PUT /api/v1/integrations/session-model",
	"PUT /api/v1/logins/{lid}/sandboxes/{sid}",
	"PUT /api/v1/me/timezone",
	"PUT /api/v1/sandboxes/{id}/members",
	"PUT /api/v1/slack/links/{team}/{user}",
}

func TestEveryTokenRouteNeedsAPermissionOrFullAccess(t *testing.T) {
	registered := map[string]registeredRoute{}
	for _, r := range registeredRoutes(t) {
		registered[r.pattern] = r
	}
	fullOnly := map[string]bool{}
	for _, pattern := range fullAccessRoutes {
		fullOnly[pattern] = true
		if _, ok := routePermissions[pattern]; ok {
			t.Errorf("%s needs a permission and is also listed as full access only", pattern)
		}
		if _, ok := registered[pattern]; !ok {
			t.Errorf("%s is listed as full access only but not registered", pattern)
		}
	}
	readPosts := map[string]bool{"POST /api/v1/sessions/search": true}
	for pattern, need := range routePermissions {
		r, ok := registered[pattern]
		if !ok {
			t.Errorf("%s needs %s but is not a registered route", pattern, need)
			continue
		}
		if r.guard == "adminAuth" || r.guard == "meta" {
			t.Errorf("%s is guarded by s.%s, which tokens with permissions must never reach", pattern, r.guard)
		}
		if !api.KnownTokenPermission(need) {
			t.Errorf("%s needs unknown permission %s", pattern, need)
		}
		if strings.HasSuffix(need, ":read") && !strings.HasPrefix(pattern, "GET ") && !readPosts[pattern] {
			t.Errorf("%s changes something, so a read permission must not reach it", pattern)
		}
	}
	for pattern, r := range registered {
		if r.guard != "auth" && r.guard != "sandboxAuth" || pattern == "/mcp" {
			continue
		}
		if _, ok := routePermissions[pattern]; !ok && !fullOnly[pattern] {
			t.Errorf("%s: decide which token permission reaches it (routePermissions in token_scopes.go) or list it in fullAccessRoutes", pattern)
		}
	}
	for _, secret := range []string{"GET /api/v1/env", "GET /api/v1/logins", "GET /api/v1/tokens", "GET /api/v1/integrations", "PUT /api/v1/env", "POST /api/v1/tokens", "POST /api/v1/auth/login-link", "POST /api/v1/auth/device/approve"} {
		if _, ok := routePermissions[secret]; ok {
			t.Errorf("%s must stay with full-access tokens", secret)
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
	if !slices.Equal(ro.Permissions, api.ReadPermissions()) || ro.Limited {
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
	if got := mcpCall(s, ro.Token, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"create_sandbox","arguments":{"name":"x"}}}`); !strings.Contains(got.Body.String(), "sandboxes:write permission") {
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
	if !iso.Limited || iso.Permissions != nil || len(iso.Sandboxes) != 0 {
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
	if slices.Contains(reader.Permissions, api.PermRoutinesRead) {
		t.Fatalf("a read-only limited token was given routines it can never reach: %v", reader.Permissions)
	}
	for _, body := range []string{`{"name":"x","permissions":["routines:write","sandboxes:read"],"sandboxes":["sbmine"]}`, `{"name":"x","permissions":["routines:read","sandboxes:write"],"limited":true}`} {
		if got := callBody(s, "POST", "/api/v1/tokens", full, body); got.Code != http.StatusBadRequest || !strings.Contains(got.Body.String(), "can't reach routines") {
			t.Errorf("%s: %d %s", body, got.Code, got.Body)
		}
	}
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

func TestTokenPermissionsGrantOnlyTheirRoutes(t *testing.T) {
	s := newTestServer(t)
	ctx := t.Context()
	admin := addUser(t, s, "root", true)
	full := userToken(t, s, admin)
	addSandbox(t, s, admin.ID, "sbwork", "")
	adminBox := addSandbox(t, s, admin.ID, "sbhome", "")
	if err := s.store.SetSandboxAdmin(ctx, adminBox.ID, true); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{`{"name":"x","permissions":["sandboxes:root"]}`, `{"name":"x","permissions":["env:write"]}`, `{"name":"x","limited":true,"permissions":["sessions:write"]}`} {
		if got := callBody(s, "POST", "/api/v1/tokens", full, body); got.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", body, got.Code, got.Body)
		}
	}
	tok := createToken(t, s, full, `{"name":"bot","permissions":["sessions:write","routines:write","sessions:write"]}`)
	if !slices.Equal(tok.Permissions, []string{api.PermSessionsWrite, api.PermRoutinesWrite}) {
		t.Fatalf("permissions %v", tok.Permissions)
	}
	p, ok := s.tokenPrincipal(ctx, tok.Token)
	if !ok || p.admin() || !p.restricted() || p.scoped() {
		t.Fatalf("principal %+v", p)
	}
	for _, path := range []string{"/api/v1/sandboxes", "/api/v1/sandboxes/sbwork", "/api/v1/sessions", "/api/v1/routines"} {
		if got := callBody(s, "GET", path, tok.Token, ""); got.Code != http.StatusOK {
			t.Errorf("GET %s: %d %s", path, got.Code, got.Body)
		}
	}
	listed := decode[[]api.Sandbox](t, callBody(s, "GET", "/api/v1/sandboxes", tok.Token, ""))
	if len(listed) != 1 || listed[0].ID != "sbwork" {
		t.Fatalf("a token with permissions lists %+v; admin sandboxes must stay hidden", listed)
	}
	if got := callBody(s, "GET", "/api/v1/sandboxes/sbhome", tok.Token, ""); got.Code != http.StatusNotFound {
		t.Errorf("a token with permissions reached an admin sandbox: %d", got.Code)
	}
	for _, c := range []struct{ method, path, body, want string }{
		{"POST", "/api/v1/sandboxes/sbwork/exec", `{"command":"id"}`, "sandboxes:exec"},
		{"POST", "/api/v1/sandboxes", `{"name":"x"}`, "sandboxes:write"},
		{"DELETE", "/api/v1/sandboxes/sbwork", "", "sandboxes:write"},
		{"POST", "/api/v1/sandboxes/sbwork/ports", `{"port":3000}`, "ports:write"},
		{"POST", "/api/v1/templates", `{}`, "templates:write"},
		{"GET", "/api/v1/env", "", "full access"},
		{"GET", "/api/v1/tokens", "", "full access"},
		{"POST", "/api/v1/tokens", `{"name":"escalate"}`, "full access"},
		{"GET", "/api/v1/admin/users", "", ""},
		{"POST", "/api/v1/auth/login-link", "", "full access"},
	} {
		got := callBody(s, c.method, c.path, tok.Token, c.body)
		if got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), c.want) {
			t.Errorf("%s %s: %d %s, want 403 naming %q", c.method, c.path, got.Code, got.Body, c.want)
		}
	}
	routine := store.RoutineRecord{ID: "rthome", UserID: admin.ID, Name: "home", Prompt: "x", Status: api.RoutineActive, Action: api.ActionStart, Place: api.Place{Kind: "sandbox", Sandbox: "sbhome"}, Policy: defaultPolicy(api.ActionStart, nil), Timezone: "UTC", CreatedBy: "user"}
	if err := s.store.CreateRoutine(ctx, routine, nil); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ method, path, body string }{{"GET", "/api/v1/routines/rthome", ""}, {"PATCH", "/api/v1/routines/rthome", `{"prompt":"escalate"}`}, {"POST", "/api/v1/routines/rthome/run", `{}`}} {
		if got := callBody(s, c.method, c.path, tok.Token, c.body); got.Code != http.StatusNotFound {
			t.Errorf("%s %s on a routine in an admin sandbox: %d %s", c.method, c.path, got.Code, got.Body)
		}
	}
	if routines := decode[[]api.Routine](t, callBody(s, "GET", "/api/v1/routines", tok.Token, "")); len(routines) != 0 {
		t.Errorf("a token with permissions lists a routine in an admin sandbox: %+v", routines)
	}
	if got := callBody(s, "POST", "/api/v1/routines", tok.Token, `{"name":"sneak","prompt":"x","action":"start","place":{"kind":"sandbox","sandbox":"sbhome"},"triggers":[{"kind":"manual"}]}`); got.Code != http.StatusBadRequest {
		t.Errorf("a token with permissions pointed a routine at an admin sandbox: %d %s", got.Code, got.Body)
	}
	if got := callBody(s, "PATCH", "/api/v1/sandboxes/sbwork", createToken(t, s, full, `{"name":"w","permissions":["sandboxes:write"]}`).Token, `{"admin":true}`); got.Code != http.StatusForbidden {
		t.Errorf("a token with permissions made a sandbox an admin sandbox: %d %s", got.Code, got.Body)
	}
	if got := mcpCall(s, tok.Token, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"create_sandbox","arguments":{"name":"x"}}}`); !strings.Contains(got.Body.String(), "sandboxes:write") {
		t.Errorf("MCP ignored the token's permissions: %s", got.Body)
	}
	listedTokens := decode[[]api.APIToken](t, callBody(s, "GET", "/api/v1/tokens", full, ""))
	for _, lt := range listedTokens {
		if lt.ID == tok.ID && !slices.Equal(lt.Permissions, tok.Permissions) {
			t.Errorf("listed permissions %v, want %v", lt.Permissions, tok.Permissions)
		}
	}
}
