package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

func addSandbox(t *testing.T, s *Server, userID, id, parent string) store.SandboxRecord {
	rec := store.SandboxRecord{Sandbox: api.Sandbox{ID: id, Name: "n" + id, NodeID: "node", State: api.SandboxStopped, Size: "small", CreatedAt: time.Now(), ParentID: parent, UserID: userID}}
	if err := s.store.CreateSandbox(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

func call(s *Server, method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestSandboxTokensOnlyReachTheirDescendants(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	admin := addUser(t, s, "admin", true)
	parent := addSandbox(t, s, admin.ID, "sbparent", "")
	addSandbox(t, s, admin.ID, "sbchild", "sbparent")
	addSandbox(t, s, admin.ID, "sbgrandchild", "sbchild")
	addSandbox(t, s, admin.ID, "sbstranger", "")

	token, err := s.sandboxToken(ctx, parent)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := s.sandboxToken(ctx, parent)
	if again != token {
		t.Fatal("sandbox token is not stable across provisioning")
	}

	res := call(s, "GET", "/api/v1/sandboxes", token)
	var listed []api.Sandbox
	json.Unmarshal(res.Body.Bytes(), &listed)
	var ids []string
	for _, sb := range listed {
		ids = append(ids, sb.ID)
	}
	sort.Strings(ids)
	if res.Code != http.StatusOK || strings.Join(ids, ",") != "sbchild,sbgrandchild" {
		t.Fatalf("list: %d %v", res.Code, ids)
	}

	for path, want := range map[string]int{
		"/api/v1/sandboxes/sbgrandchild": http.StatusOK,
		"/api/v1/sandboxes/nsbchild":     http.StatusOK,
		"/api/v1/sandboxes/sbstranger":   http.StatusNotFound,
		"/api/v1/sandboxes/sbparent":     http.StatusNotFound,
		"/api/v1/integrations":           http.StatusForbidden,
		"/api/v1/tokens":                 http.StatusForbidden,
		"/api/v1/events":                 http.StatusForbidden,
	} {
		if got := call(s, "GET", path, token).Code; got != want {
			t.Errorf("GET %s: got %d, want %d", path, got, want)
		}
	}
	if got := call(s, "DELETE", "/api/v1/sandboxes/sbstranger", token).Code; got != http.StatusNotFound {
		t.Errorf("delete stranger: got %d", got)
	}
	if got := call(s, "POST", "/api/v1/sandboxes/sbstranger/exec", token).Code; got != http.StatusNotFound {
		t.Errorf("exec stranger: got %d", got)
	}

	tokens, _ := s.store.ListAPITokens(ctx, admin.ID)
	if len(tokens) != 0 {
		t.Fatalf("sandbox tokens leak into the token list: %v", tokens)
	}

	if err := s.store.DeleteSandbox(ctx, parent.ID); err != nil {
		t.Fatal(err)
	}
	if got := call(s, "GET", "/api/v1/sandboxes", token).Code; got != http.StatusUnauthorized {
		t.Fatalf("token survived its sandbox: %d", got)
	}
}

func TestDisablingSandboxAccessRevokesTokens(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	admin := addUser(t, s, "admin", true)
	token, err := s.sandboxToken(ctx, addSandbox(t, s, admin.ID, "sbone", ""))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.store.DeleteUserSandboxTokens(ctx, admin.ID); err != nil {
		t.Fatal(err)
	}
	if got := call(s, "GET", "/api/v1/sandboxes", token).Code; got != http.StatusUnauthorized {
		t.Fatalf("revoked token still works: %d", got)
	}
}

func patchAdmin(s *Server, id, token string, admin bool) *httptest.ResponseRecorder {
	body := `{"admin":false}`
	if admin {
		body = `{"admin":true}`
	}
	req := httptest.NewRequest("PATCH", "/api/v1/sandboxes/"+id, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestAdminSandboxTokenHasFullAccess(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	user := addUser(t, s, "admin", true)
	admin := addSandbox(t, s, user.ID, "sbadmin", "")
	other := addSandbox(t, s, user.ID, "sbother", "")
	addSandbox(t, s, user.ID, "sbstranger", "")

	owner, err := s.newAPIToken(ctx, user.ID, "owner", nil)
	if err != nil {
		t.Fatal(err)
	}
	scopedToken, err := s.sandboxToken(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	otherToken, err := s.sandboxToken(ctx, other)
	if err != nil {
		t.Fatal(err)
	}

	if res := call(s, "GET", "/api/v1/tokens", scopedToken); res.Code != http.StatusForbidden {
		t.Fatalf("scoped token reached tokens: %d", res.Code)
	}
	if res := call(s, "POST", "/api/v1/auth/login-link", scopedToken); res.Code != http.StatusForbidden {
		t.Fatalf("scoped token got a login link: %d", res.Code)
	}

	if res := patchAdmin(s, admin.ID, scopedToken, true); res.Code != http.StatusForbidden && res.Code != http.StatusNotFound {
		t.Fatalf("sandbox promoted itself: %d", res.Code)
	}
	if res := patchAdmin(s, admin.ID, "", true); res.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous promotion: %d", res.Code)
	}
	res := patchAdmin(s, admin.ID, owner.Token, true)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"admin":true`) {
		t.Fatalf("owner could not promote: %d %s", res.Code, res.Body)
	}

	var listed []api.Sandbox
	json.Unmarshal(call(s, "GET", "/api/v1/sandboxes", scopedToken).Body.Bytes(), &listed)
	if len(listed) != 3 {
		t.Fatalf("admin sandbox sees %d sandboxes", len(listed))
	}
	if res := call(s, "GET", "/api/v1/tokens", scopedToken); res.Code != http.StatusOK {
		t.Fatalf("admin sandbox cannot list tokens: %d", res.Code)
	}
	if res := call(s, "POST", "/api/v1/auth/login-link", scopedToken); res.Code != http.StatusCreated {
		t.Fatalf("admin sandbox login link: %d", res.Code)
	}
	if res := call(s, "GET", "/api/v1/tokens", otherToken); res.Code != http.StatusForbidden {
		t.Fatalf("other sandbox gained access: %d", res.Code)
	}

	if res := patchAdmin(s, admin.ID, owner.Token, false); res.Code != http.StatusOK {
		t.Fatalf("demote: %d", res.Code)
	}
	if res := call(s, "GET", "/api/v1/tokens", scopedToken); res.Code == http.StatusOK {
		t.Fatalf("demoted sandbox kept access: %d", res.Code)
	}
}

func TestAdminSandboxKeepsTokenWhenSandboxAccessIsOff(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	admin := addUser(t, s, "admin", true)
	rec := addSandbox(t, s, admin.ID, "sbadmin", "")
	owner, _ := s.newAPIToken(ctx, admin.ID, "owner", nil)

	patchAdmin(s, rec.ID, owner.Token, true)
	updated, _ := s.store.Sandbox(ctx, rec.ID)
	if !updated.Admin {
		t.Fatal("admin flag not stored")
	}
	cfg := &agentproto.Configure{Env: map[string]string{}}
	if s.addSandboxAccess(ctx, updated, cfg) == nil || cfg.Env["ENT_SANDBOX_TOKEN"] == "" {
		t.Fatal("admin sandbox was not given a token while sandbox access is off")
	}
	patchAdmin(s, rec.ID, owner.Token, false)
	plain, _ := s.store.Sandbox(ctx, rec.ID)
	cfg = &agentproto.Configure{Env: map[string]string{}}
	if s.addSandboxAccess(ctx, plain, cfg) != nil {
		t.Fatal("demoted sandbox still has ent access")
	}
	if _, err := s.store.SandboxTokenID(ctx, rec.ID); err == nil {
		t.Fatal("token survived demotion with sandbox access off")
	}
}

func TestTheDashboardFollowsARenamedSandboxByItsOldNameButNothingElseDoes(t *testing.T) {
	s := newTestServer(t)
	owner := addUser(t, s, "renamer", false)
	token := userToken(t, s, owner)
	addSandbox(t, s, owner.ID, "sbrenamed", "")
	for _, name := range []string{"second", "third"} {
		if res := callBody(s, "PATCH", "/api/v1/sandboxes/sbrenamed", token, `{"name":"`+name+`"}`); res.Code != http.StatusOK {
			t.Fatalf("rename to %s: %d %s", name, res.Code, res.Body)
		}
	}
	for _, old := range []string{"nsbrenamed", "second"} {
		res := call(s, "GET", "/api/v1/sandboxes/"+old+"?followRename=1", token)
		var sb api.Sandbox
		json.Unmarshal(res.Body.Bytes(), &sb)
		if res.Code != http.StatusOK || sb.Name != "third" {
			t.Fatalf("following %s: %d %s", old, res.Code, res.Body)
		}
		if res := call(s, "GET", "/api/v1/sandboxes/"+old, token); res.Code != http.StatusNotFound {
			t.Fatalf("plain lookup of %s answered %d", old, res.Code)
		}
		if res := call(s, "DELETE", "/api/v1/sandboxes/"+old+"?followRename=1", token); res.Code != http.StatusNotFound {
			t.Fatalf("delete by the old name %s answered %d", old, res.Code)
		}
	}
	addSandbox(t, s, owner.ID, "sbnewcomer", "")
	if res := callBody(s, "PATCH", "/api/v1/sandboxes/sbnewcomer", token, `{"name":"second"}`); res.Code != http.StatusOK {
		t.Fatalf("reusing the old name: %d", res.Code)
	}
	var sb api.Sandbox
	json.Unmarshal(call(s, "GET", "/api/v1/sandboxes/second?followRename=1", token).Body.Bytes(), &sb)
	if sb.ID != "sbnewcomer" {
		t.Fatalf("an old name now in use led to %s", sb.ID)
	}
}

func TestSandboxTokenWorksAgainAfterItsStoredHashWentStale(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	admin := addUser(t, s, "admin", true)
	sandbox := addSandbox(t, s, admin.ID, "sbstale", "")
	token, err := s.sandboxToken(ctx, sandbox)
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.store.SandboxTokenID(ctx, sandbox.ID)
	if err != nil {
		t.Fatal(err)
	}
	staleToken := "bat_" + strings.TrimPrefix(token, "ent_")
	if err := s.store.SetSandboxTokenHash(ctx, id, staleToken[:10], hashToken(staleToken)); err != nil {
		t.Fatal(err)
	}
	if res := call(s, "GET", "/api/v1/sandboxes", token); res.Code != http.StatusUnauthorized {
		t.Fatalf("stale hash still accepted the current token: %d", res.Code)
	}

	again, err := s.sandboxToken(ctx, sandbox)
	if err != nil {
		t.Fatal(err)
	}
	if again != token {
		t.Fatal("sandbox token changed when its hash was refreshed")
	}
	if res := call(s, "GET", "/api/v1/sandboxes", token); res.Code != http.StatusOK {
		t.Fatalf("refreshed sandbox token answered %d: %s", res.Code, res.Body.String())
	}
	if res := call(s, "GET", "/api/v1/sandboxes", staleToken); res.Code != http.StatusUnauthorized {
		t.Fatalf("old token still accepted after refresh: %d", res.Code)
	}
}
