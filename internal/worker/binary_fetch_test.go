package worker

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestDownloadAgentRefreshesOnlyWhenTheServerHasANewBuild(t *testing.T) {
	body := []byte("agent v1")
	etag := `"v1"`
	var full atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", etag)
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		full.Add(1)
		w.Write(body)
	}))
	defer srv.Close()
	dst := filepath.Join(t.TempDir(), "bin", "ent-agent")
	ctx := context.Background()

	changed, err := downloadBinary(ctx, srv.Client(), srv.URL, dst)
	if err != nil || !changed {
		t.Fatalf("first download: changed=%v err=%v", changed, err)
	}
	changed, err = downloadBinary(ctx, srv.Client(), srv.URL, dst)
	if err != nil || changed || full.Load() != 1 {
		t.Fatalf("unchanged build was downloaded again: changed=%v err=%v downloads=%d", changed, err, full.Load())
	}

	body, etag = []byte("agent v2"), `"v2"`
	changed, err = downloadBinary(ctx, srv.Client(), srv.URL, dst)
	if err != nil || !changed {
		t.Fatalf("new build: changed=%v err=%v", changed, err)
	}
	got, _ := os.ReadFile(dst)
	st, _ := os.Stat(dst)
	if string(got) != "agent v2" || st.Mode().Perm() != 0o755 {
		t.Fatalf("cached agent is %q with mode %v", got, st.Mode())
	}
	if leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(dst), ".ent-agent.*")); len(leftovers) != 0 {
		t.Fatalf("temporary files left behind: %v", leftovers)
	}
}

func TestDownloadAgentRedownloadsWhenTheCachedBinaryIsMissing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		if r.Header.Get("If-None-Match") != "" {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Write([]byte("agent v1"))
	}))
	defer srv.Close()
	dst := filepath.Join(t.TempDir(), "ent-agent")
	os.WriteFile(dst+".etag", []byte(`"v1"`), 0o644)
	if changed, err := downloadBinary(context.Background(), srv.Client(), srv.URL, dst); err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
}

func TestDownloadAgentKeepsTheCachedBinaryOnErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusNotFound)
	}))
	defer srv.Close()
	dst := filepath.Join(t.TempDir(), "ent-agent")
	os.WriteFile(dst, []byte("agent v1"), 0o755)
	if _, err := downloadBinary(context.Background(), srv.Client(), srv.URL, dst); err == nil {
		t.Fatal("expected an error")
	}
	if got, _ := os.ReadFile(dst); string(got) != "agent v1" {
		t.Fatalf("cached agent was replaced: %q", got)
	}
}
