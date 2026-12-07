package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/anforsm/bat.dev/internal/api"
)

func TestClaudeLoginFlow(t *testing.T) {
	var got map[string]any
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
		if got["code"] != "the-code" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Write([]byte(`{"access_token":"sk-ant-oat01-abcdefghijklmnop","expires_in":31536000,"account":{"email_address":"me@example.com"}}`))
	}))
	defer fake.Close()
	t.Setenv("BAT_CLAUDE_TOKEN_URL", fake.URL)
	s := newTestServer(t)

	rec := httptest.NewRecorder()
	s.handleClaudeLoginStart(rec, httptest.NewRequest("POST", "/api/v1/integrations/claude/login", nil))
	var start api.ClaudeLoginStart
	json.Unmarshal(rec.Body.Bytes(), &start)
	u, err := url.Parse(start.URL)
	if err != nil || u.Host != "claude.com" {
		t.Fatalf("unexpected authorize URL %q", start.URL)
	}
	q := u.Query()
	if q.Get("state") != start.State || q.Get("code_challenge_method") != "S256" || q.Get("scope") != "user:inference" || q.Get("client_id") != claudeClientID {
		t.Fatalf("unexpected authorize params %v", q)
	}

	rec = httptest.NewRecorder()
	body := `{"code":"the-code#` + start.State + `"}`
	s.handleClaudeLoginComplete(rec, httptest.NewRequest("POST", "/api/v1/integrations/claude/login/complete", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("complete: %d %s", rec.Code, rec.Body.String())
	}
	if pkceChallenge(got["code_verifier"].(string)) != q.Get("code_challenge") {
		t.Fatal("the verifier sent to the token endpoint does not match the challenge")
	}
	if got["expires_in"].(float64) != 31536000 || got["state"] != start.State {
		t.Fatalf("unexpected token request %v", got)
	}
	var integ api.ClaudeIntegration
	json.Unmarshal(rec.Body.Bytes(), &integ)
	if !integ.Configured || integ.Account != "me@example.com" || integ.ExpiresAt == nil {
		t.Fatalf("unexpected integration %+v", integ)
	}

	rec = httptest.NewRecorder()
	s.handleClaudeLoginComplete(rec, httptest.NewRequest("POST", "/", strings.NewReader(body)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("reusing a login should fail, got %d", rec.Code)
	}
}

func TestParseClaudeCode(t *testing.T) {
	cases := []struct{ in, fallback, code, state string }{
		{"abc#xyz", "", "abc", "xyz"},
		{"  abc  ", "st", "abc", "st"},
		{"https://platform.claude.com/oauth/code/callback?code=abc&state=xyz", "", "abc", "xyz"},
	}
	for _, c := range cases {
		code, state := parseClaudeCode(c.in, c.fallback)
		if code != c.code || state != c.state {
			t.Errorf("parseClaudeCode(%q) = %q, %q", c.in, code, state)
		}
	}
}
