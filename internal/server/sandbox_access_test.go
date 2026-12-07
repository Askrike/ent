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

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/store"
)

func addSandbox(t *testing.T, s *Server, id, parent string) store.SandboxRecord {
	rec := store.SandboxRecord{Sandbox: api.Sandbox{ID: id, Name: "n" + id, NodeID: "node", State: api.SandboxStopped, Size: "small", CreatedAt: time.Now(), ParentID: parent}}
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
	parent := addSandbox(t, s, "sbparent", "")
	addSandbox(t, s, "sbchild", "sbparent")
	addSandbox(t, s, "sbgrandchild", "sbchild")
	addSandbox(t, s, "sbstranger", "")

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

	tokens, _ := s.store.ListAPITokens(ctx)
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
	token, err := s.sandboxToken(ctx, addSandbox(t, s, "sbone", ""))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.store.DeleteAllSandboxTokens(ctx); err != nil {
		t.Fatal(err)
	}
	if got := call(s, "GET", "/api/v1/sandboxes", token).Code; got != http.StatusUnauthorized {
		t.Fatalf("revoked token still works: %d", got)
	}
}
