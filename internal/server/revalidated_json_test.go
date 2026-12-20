package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRevalidatedJSONAnswersAnUnchangedListWithNotModified(t *testing.T) {
	list := []string{"first"}
	srv := httptest.NewServer(compressAPI(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeRevalidatedJSON(w, r, list)
	})))
	defer srv.Close()

	first := rawGet(t, srv.URL+"/api/v1/sessions", map[string]string{"Accept-Encoding": "gzip"})
	etag := first.Header.Get("ETag")
	first.Body.Close()
	if first.StatusCode != http.StatusOK || etag == "" {
		t.Fatalf("first: status %d etag %q", first.StatusCode, etag)
	}
	if got := first.Header.Get("Cache-Control"); got != "private, no-cache" {
		t.Fatalf("cache-control = %q", got)
	}

	again := rawGet(t, srv.URL+"/api/v1/sessions", map[string]string{"Accept-Encoding": "gzip", "If-None-Match": etag})
	body, _ := io.ReadAll(again.Body)
	again.Body.Close()
	if again.StatusCode != http.StatusNotModified || len(body) != 0 || again.Header.Get("Content-Encoding") != "" {
		t.Fatalf("unchanged: status %d, %d body bytes, encoding %q", again.StatusCode, len(body), again.Header.Get("Content-Encoding"))
	}

	list = append(list, "second")
	changed := rawGet(t, srv.URL+"/api/v1/sessions", map[string]string{"If-None-Match": etag})
	body, _ = io.ReadAll(changed.Body)
	changed.Body.Close()
	if changed.StatusCode != http.StatusOK || string(body) != "[\"first\",\"second\"]\n" || changed.Header.Get("ETag") == etag {
		t.Fatalf("changed: status %d body %q etag %q", changed.StatusCode, body, changed.Header.Get("ETag"))
	}
}
