package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPreviewLinkAtKeepsThePathAndQuery(t *testing.T) {
	link := "https://sb1-3000.example.dev/?_ent=123.sig"
	cases := map[string]string{
		"":                       link,
		"/":                      "https://sb1-3000.example.dev/?_ent=123.sig",
		"/items/?q=a b#top":      "https://sb1-3000.example.dev/items/?_ent=123.sig&q=a+b#top",
		"//evil.example/x":       link,
		"https://evil.example/x": link,
		"relative":               link,
	}
	for target, want := range cases {
		if got := previewLinkAt(link, target); got != want {
			t.Errorf("previewLinkAt(%q) = %q, want %q", target, got, want)
		}
	}
}

func TestOpenPortRefusesCrossSiteNavigation(t *testing.T) {
	s := &Server{}
	for site, blocked := range map[string]bool{"cross-site": true, "same-site": true} {
		r := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/sb1/ports/3000/open", nil)
		r.Header.Set("Sec-Fetch-Site", site)
		w := httptest.NewRecorder()
		s.handleOpenPort(w, r)
		if (w.Code == http.StatusForbidden) != blocked {
			t.Errorf("Sec-Fetch-Site %s answered %d", site, w.Code)
		}
	}
}
