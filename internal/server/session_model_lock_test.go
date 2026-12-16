package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestModelSwitchesForOneSessionShareALock(t *testing.T) {
	s := &Server{}
	if s.modelSwitchLock("sb1", "a") != s.modelSwitchLock("sb1", "a") {
		t.Fatal("two switches on the same session got different locks")
	}
	if s.modelSwitchLock("sb1", "a") == s.modelSwitchLock("sb1", "b") {
		t.Fatal("switches on different sessions share a lock")
	}
}

func TestSessionModelSettingKeepsTheSubagentModelWhenLeftOut(t *testing.T) {
	s := newTestServer(t)
	user := addUser(t, s, "modeler", false)
	token := userToken(t, s, user)
	put := func(body string) int {
		req := httptest.NewRequest("PUT", "/api/v1/integrations/session-model", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	ctx := context.Background()
	if got := s.defaultSessionModel(ctx, user.ID); got != "claude-opus-5-5" {
		t.Fatalf("default model %q", got)
	}
	if code := put(`{"model":"claude-fable-5-2","subagentModel":"claude-opus-5-5"}`); code != http.StatusOK {
		t.Fatalf("put: %d", code)
	}
	if code := put(`{"model":"claude-sonnet-5-5"}`); code != http.StatusOK {
		t.Fatalf("put: %d", code)
	}
	if got := s.defaultSubagentModel(ctx, user.ID); got != "claude-opus-5-5" {
		t.Fatalf("subagent model %q", got)
	}
	if code := put(`{"model":"claude-sonnet-5-5","subagentModel":"opus; rm -rf ~"}`); code != http.StatusBadRequest {
		t.Fatalf("bad subagent model accepted: %d", code)
	}
	if code := put(`{"model":"claude-sonnet-5-5","subagentModel":""}`); code != http.StatusOK || s.defaultSubagentModel(ctx, user.ID) != "" {
		t.Fatal("could not clear the subagent model")
	}
}
