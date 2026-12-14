package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func newTestServer(t *testing.T) *Server {
	s, err := New(Config{BaseURL: "https://ent.example.com", DataDir: t.TempDir(), Addr: ":0"})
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
		{"sbabc123-3000.ent.example.com", "sbabc123", 3000, true},
		{"sbabc123-3000.ent.example.com:443", "sbabc123", 3000, true},
		{"SBABC123-8080.ENT.EXAMPLE.COM", "sbabc123", 8080, true},
		{"ent.example.com", "", 0, false},
		{"sbabc123-3000.evil.com", "", 0, false},
		{"sbabc123-3000.x.ent.example.com", "", 0, false},
		{"sbabc123-99999.ent.example.com", "", 0, false},
		{"nope-3000.ent.example.com", "", 0, false},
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
	u, err := url.Parse(s.signedPreviewURL("sbabc", 3000, "secret", time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	token := u.Query().Get("_bat")
	if !s.validPreviewToken(token, "sbabc", 3000, "secret") {
		t.Fatal("fresh token rejected")
	}
	if s.validPreviewToken(token, "sbabc", 3001, "secret") {
		t.Fatal("token accepted for another port")
	}
	if s.validPreviewToken(token, "sbother", 3000, "secret") {
		t.Fatal("token accepted for another sandbox")
	}
	expired := strings.Replace(s.signedPreviewURL("sbabc", 3000, "secret", -time.Minute), s.previewURL("sbabc", 3000)+"/?_bat=", "", 1)
	if s.validPreviewToken(expired, "sbabc", 3000, "secret") {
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

func TestCookieRejectedFromPreviewOrigin(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()
	cookie := sessionFor(t, s, addUser(t, s, "admin", true))
	for _, origin := range []string{"https://sbabc-3000.ent.example.com", "https://evil.com"} {
		req := httptest.NewRequest("GET", "/api/v1/sandboxes", nil)
		req.Host = "ent.example.com"
		req.Header.Set("Origin", origin)
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("origin %s: got %d, want 401", origin, rec.Code)
		}
	}
	req := httptest.NewRequest("GET", "/api/v1/sandboxes", nil)
	req.Host = "ent.example.com"
	req.Header.Set("Origin", "https://ent.example.com")
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("same origin: got %d", rec.Code)
	}
}
