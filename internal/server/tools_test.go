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

func patchTools(s *Server, id, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("PATCH", "/api/v1/sandboxes/"+id, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestSandboxToolsCanBeTurnedOffAndOnOverTheAPI(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	user := addUser(t, s, "owner", true)
	rec := addSandbox(t, s, user.ID, "sbtools", "")
	token, _ := s.newAPIToken(ctx, user.ID, "owner", nil)

	res := patchTools(s, rec.ID, token.Token, `{"tools":{"android":false,"desktop":false}}`)
	var sb api.Sandbox
	json.Unmarshal(res.Body.Bytes(), &sb)
	if res.Code != http.StatusOK || sb.Tools[api.ToolAndroid] || sb.Tools[api.ToolDesktop] || !sb.Tools[api.ToolBrowser] || !sb.Tools[api.ToolDevTools] {
		t.Fatalf("turning android and desktop off: %d %s", res.Code, res.Body.String())
	}

	res = patchTools(s, rec.ID, token.Token, `{"tools":{"desktop":true}}`)
	json.Unmarshal(res.Body.Bytes(), &sb)
	if res.Code != http.StatusOK || sb.Tools[api.ToolAndroid] || !sb.Tools[api.ToolDesktop] {
		t.Fatalf("turning desktop back on must leave android off: %d %s", res.Code, res.Body.String())
	}

	res = patchTools(s, rec.ID, token.Token, `{"tools":{"ios":true}}`)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("an unknown tool must be rejected, got %d", res.Code)
	}
}
