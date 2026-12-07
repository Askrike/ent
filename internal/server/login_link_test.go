package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLoginLinksAreSingleUseAndExpire(t *testing.T) {
	var l loginLinks
	now := time.Now()
	l.issue("a", now)
	if !l.consume("a", now.Add(time.Second)) {
		t.Fatal("fresh link rejected")
	}
	if l.consume("a", now.Add(time.Second)) {
		t.Fatal("link accepted twice")
	}
	l.issue("b", now)
	if l.consume("b", now.Add(loginLinkTTL+time.Second)) {
		t.Fatal("expired link accepted")
	}
	if l.consume("never-issued", now) {
		t.Fatal("unknown link accepted")
	}
}

func TestLoginLinkFlow(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()

	anonymous := httptest.NewRecorder()
	h.ServeHTTP(anonymous, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login-link", nil))
	if anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous request got %d", anonymous.Code)
	}

	tok, err := s.newAPIToken(t.Context(), "test")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login-link", nil)
	req.Header.Set("Authorization", "Bearer "+tok.Token)
	created := httptest.NewRecorder()
	h.ServeHTTP(created, req)
	if created.Code != http.StatusCreated {
		t.Fatalf("create got %d: %s", created.Code, created.Body)
	}
	body := created.Body.String()
	i := strings.Index(body, "/auth/link?code=")
	if i < 0 {
		t.Fatalf("no link in %s", body)
	}
	path := body[i : strings.Index(body[i:], `"`)+i]

	use := httptest.NewRecorder()
	h.ServeHTTP(use, httptest.NewRequest(http.MethodGet, path, nil))
	if use.Code != http.StatusSeeOther {
		t.Fatalf("first use got %d", use.Code)
	}
	cookies := use.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != sessionCookie {
		t.Fatalf("expected a session cookie, got %v", cookies)
	}

	probe := httptest.NewRequest(http.MethodGet, "/api/v1/sizes", nil)
	probe.AddCookie(cookies[0])
	if !s.authenticated(probe) {
		t.Fatal("session from login link is not valid")
	}

	again := httptest.NewRecorder()
	h.ServeHTTP(again, httptest.NewRequest(http.MethodGet, path, nil))
	if again.Code != http.StatusUnauthorized {
		t.Fatalf("reuse got %d", again.Code)
	}
}
