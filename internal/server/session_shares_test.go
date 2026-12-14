package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/api"
)

func shareCall(s *Server, method, path, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestSessionShareLinks(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	owner := addUser(t, s, "owner", false)
	member := addUser(t, s, "member", false)
	addSandbox(t, s, owner.ID, "sbshare", "")
	ownerToken, _ := s.newAPIToken(ctx, owner.ID, "test", nil)
	memberToken, _ := s.newAPIToken(ctx, member.ID, "test", nil)
	sharePath := "/api/v1/sandboxes/sbshare/sessions/" + sid + "/share"

	if got := shareCall(s, "GET", sharePath, ownerToken.Token, ""); got.Code != http.StatusOK || strings.TrimSpace(got.Body.String()) != "null" {
		t.Fatalf("unshared session: %d %s", got.Code, got.Body.String())
	}
	if got := shareCall(s, "PUT", sharePath, memberToken.Token, `{"access":"public"}`).Code; got != http.StatusNotFound {
		t.Fatalf("someone else shared the owner's session: %d", got)
	}
	if got := shareCall(s, "PUT", sharePath, ownerToken.Token, `{"access":"everyone"}`).Code; got != http.StatusBadRequest {
		t.Fatalf("unknown access: %d", got)
	}

	res := shareCall(s, "PUT", sharePath, ownerToken.Token, `{"access":"members"}`)
	var share api.SessionShare
	json.Unmarshal(res.Body.Bytes(), &share)
	if res.Code != http.StatusOK || share.URL != "https://ent.example.com/share/"+share.ID || share.Access != api.ShareMembers {
		t.Fatalf("share: %d %+v", res.Code, share)
	}

	viewPath := "/api/v1/shared/" + share.ID
	if got := shareCall(s, "GET", viewPath, "", "").Code; got != http.StatusUnauthorized {
		t.Fatalf("members-only link opened signed out: %d", got)
	}
	res = shareCall(s, "GET", viewPath, memberToken.Token, "")
	var shared api.SharedSession
	json.Unmarshal(res.Body.Bytes(), &shared)
	if res.Code != http.StatusOK || shared.SharedBy != "owner" || shared.SandboxName != "nsbshare" || shared.Available {
		t.Fatalf("member view: %d %+v", res.Code, shared)
	}
	if got := shareCall(s, "GET", viewPath+"/events", memberToken.Token, "").Code; got != http.StatusConflict {
		t.Fatalf("events from a stopped sandbox: %d", got)
	}

	res = shareCall(s, "PUT", sharePath, ownerToken.Token, `{"access":"public"}`)
	var public api.SessionShare
	json.Unmarshal(res.Body.Bytes(), &public)
	if public.ID != share.ID || public.Access != api.SharePublic {
		t.Fatalf("changing access changed the link: %+v", public)
	}
	if got := shareCall(s, "GET", viewPath, "", "").Code; got != http.StatusOK {
		t.Fatalf("public link signed out: %d", got)
	}

	if got := shareCall(s, "DELETE", sharePath, ownerToken.Token, "").Code; got != http.StatusNoContent {
		t.Fatalf("unshare: %d", got)
	}
	if got := shareCall(s, "GET", viewPath, "", "").Code; got != http.StatusNotFound {
		t.Fatalf("revoked link still opens: %d", got)
	}
	if got := shareCall(s, "GET", "/api/v1/shared/../sandboxes", "", "").Code; got == http.StatusOK {
		t.Fatalf("malformed token: %d", got)
	}
}
