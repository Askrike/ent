package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
)

func newTestServer(t *testing.T) *Server {
	s, err := New(Config{BaseURL: "https://bat.example.com", DataDir: t.TempDir(), Addr: ":0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestPreviewTarget(t *testing.T) {
	s := newTestServer(t)
	cases := []struct {
		host string
		id   string
		port int
		ok   bool
	}{
		{"sbabc123-3000.bat.example.com", "sbabc123", 3000, true},
		{"sbabc123-3000.bat.example.com:443", "sbabc123", 3000, true},
		{"SBABC123-8080.BAT.EXAMPLE.COM", "sbabc123", 8080, true},
		{"bat.example.com", "", 0, false},
		{"sbabc123-3000.evil.com", "", 0, false},
		{"sbabc123-3000.x.bat.example.com", "", 0, false},
		{"sbabc123-99999.bat.example.com", "", 0, false},
		{"nope-3000.bat.example.com", "", 0, false},
	}
	for _, c := range cases {
		id, port, ok := s.previewTarget(c.host)
		if ok != c.ok || id != c.id || port != c.port {
			t.Errorf("%s: got (%q, %d, %v), want (%q, %d, %v)", c.host, id, port, ok, c.id, c.port, c.ok)
		}
	}
}

func TestSignedPreviewTokens(t *testing.T) {
	s := newTestServer(t)
	u, err := url.Parse(s.signedPreviewURL("sbabc", 3000, time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	token := u.Query().Get("_bat")
	if !s.validPreviewToken(token, "sbabc", 3000) {
		t.Fatal("fresh token rejected")
	}
	if s.validPreviewToken(token, "sbabc", 3001) {
		t.Fatal("token accepted for another port")
	}
	if s.validPreviewToken(token, "sbother", 3000) {
		t.Fatal("token accepted for another sandbox")
	}
	expired := strings.Replace(s.signedPreviewURL("sbabc", 3000, -time.Minute), s.previewURL("sbabc", 3000)+"/?_bat=", "", 1)
	if s.validPreviewToken(expired, "sbabc", 3000) {
		t.Fatal("expired token accepted")
	}
}

func TestStateValidation(t *testing.T) {
	s := newTestServer(t)
	exp := "9999999999"
	good := exp + "." + s.sign("github-manifest", exp)
	if !s.validState(good, "github-manifest") {
		t.Fatal("valid state rejected")
	}
	if s.validState(good, "other") {
		t.Fatal("state accepted for another purpose")
	}
	if s.validState("1."+s.sign("github-manifest", "1"), "github-manifest") {
		t.Fatal("expired state accepted")
	}
}

func TestAuthFlow(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()
	do := func(method, path, body string, cookies []*http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "bat.example.com"
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := do("GET", "/api/v1/sandboxes", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated list: %d", rec.Code)
	}
	if rec := do("POST", "/api/v1/auth/setup", `{"password":"short"}`, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("short password accepted: %d", rec.Code)
	}
	rec := do("POST", "/api/v1/auth/setup", `{"password":"correct horse battery"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("setup: %d %s", rec.Code, rec.Body)
	}
	cookies := rec.Result().Cookies()
	if rec := do("POST", "/api/v1/auth/setup", `{"password":"another password"}`, nil); rec.Code != http.StatusConflict {
		t.Fatalf("second setup allowed: %d", rec.Code)
	}
	if rec := do("GET", "/api/v1/sandboxes", "", cookies); rec.Code != http.StatusOK {
		t.Fatalf("authenticated list: %d", rec.Code)
	}
	if rec := do("POST", "/api/v1/auth/login", `{"password":"wrong password"}`, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password: %d", rec.Code)
	}
}

func TestScheduleExplainsWhy(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	if _, err := s.schedule(ctx, api.Sizes[0], ""); err == nil || !strings.Contains(err.Error(), "no workers") {
		t.Fatalf("expected no-workers error, got %v", err)
	}
	s.store.CreateNode(ctx, api.Node{ID: "node_a", Name: "a", State: api.NodeOnline, CreatedAt: time.Now()}, "hash")
	_, err := s.schedule(ctx, api.Sizes[0], "")
	if err == nil || !strings.Contains(err.Error(), "a is offline") {
		t.Fatalf("expected offline reason, got %v", err)
	}
}

func TestCookieRejectedFromPreviewOrigin(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()
	req := httptest.NewRequest("POST", "/api/v1/auth/setup", strings.NewReader(`{"password":"correct horse battery"}`))
	req.Host = "bat.example.com"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	cookies := rec.Result().Cookies()
	for _, origin := range []string{"https://sbabc-3000.bat.example.com", "https://evil.com"} {
		req := httptest.NewRequest("GET", "/api/v1/sandboxes", nil)
		req.Host = "bat.example.com"
		req.Header.Set("Origin", origin)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("origin %s: got %d, want 401", origin, rec.Code)
		}
	}
	req = httptest.NewRequest("GET", "/api/v1/sandboxes", nil)
	req.Host = "bat.example.com"
	req.Header.Set("Origin", "https://bat.example.com")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("same origin: got %d", rec.Code)
	}
}
