package server

import (
	"net/http/httptest"
	"testing"
)

func TestDashboardResponsesCannotBeFramed(t *testing.T) {
	s, err := New(Config{BaseURL: "https://ent.example.com", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	for _, path := range []string{"/api/v1/status", "/device?code=ABCD-EFGH", "/healthz"} {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "https://ent.example.com"+path, nil))
		h := rec.Header()
		if h.Get("X-Frame-Options") != "DENY" || h.Get("Content-Security-Policy") != "frame-ancestors 'none'" {
			t.Errorf("%s: framing headers %q / %q", path, h.Get("X-Frame-Options"), h.Get("Content-Security-Policy"))
		}
		if h.Get("Strict-Transport-Security") == "" {
			t.Errorf("%s: no HSTS", path)
		}
	}
}
