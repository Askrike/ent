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

	"github.com/anforsm/bat.dev/internal/agentproto"
	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/store"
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

	owner, err := s.newAPIToken(ctx, user.ID, "owner")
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
	owner, _ := s.newAPIToken(ctx, admin.ID, "owner")

	patchAdmin(s, rec.ID, owner.Token, true)
	updated, _ := s.store.Sandbox(ctx, rec.ID)
	if !updated.Admin {
		t.Fatal("admin flag not stored")
	}
	cfg := &agentproto.Configure{Env: map[string]string{}}
	if s.addSandboxAccess(ctx, updated, cfg) == nil || cfg.Env["BAT_SANDBOX_TOKEN"] == "" {
		t.Fatal("admin sandbox was not given a token while sandbox access is off")
	}
	patchAdmin(s, rec.ID, owner.Token, false)
	plain, _ := s.store.Sandbox(ctx, rec.ID)
	cfg = &agentproto.Configure{Env: map[string]string{}}
	if s.addSandboxAccess(ctx, plain, cfg) != nil {
		t.Fatal("demoted sandbox still has båt access")
	}
	if _, err := s.store.SandboxTokenID(ctx, rec.ID); err == nil {
		t.Fatal("token survived demotion with sandbox access off")
	}
}
