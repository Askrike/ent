package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/anforsm/bat.dev/internal/api"
)

func notFoundServer(t *testing.T, message string) *Client {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"error":"` + message + `"}`))
	}))
	t.Cleanup(srv.Close)
	c, err := New(Config{URL: srv.URL, Token: "t"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestSandboxNotFoundNamesTheSandbox(t *testing.T) {
	c := notFoundServer(t, "sandbox not found")
	ctx := context.Background()
	_, err := c.GetSandbox(ctx, "salty sloop")
	if err == nil || err.Error() != `sandbox "salty sloop" not found` {
		t.Fatalf("GetSandbox error = %v", err)
	}
	if !IsNotFound(err) {
		t.Fatalf("IsNotFound(%v) = false", err)
	}
	err = c.DeleteSandbox(ctx, "brave-ketch", true)
	if err == nil || err.Error() != `sandbox "brave-ketch" not found` {
		t.Fatalf("DeleteSandbox error = %v", err)
	}
	_, err = c.Exec(ctx, "calm-dory", api.ExecRequest{Command: "true"})
	if err == nil || err.Error() != `sandbox "calm-dory" not found` {
		t.Fatalf("Exec error = %v", err)
	}
}

func TestOtherNotFoundErrorsAreKept(t *testing.T) {
	c := notFoundServer(t, "session not found")
	err := c.ArchiveSession(context.Background(), "salty-sloop", "3f9a")
	if err == nil || err.Error() != "session not found" {
		t.Fatalf("ArchiveSession error = %v", err)
	}
}

func TestReconnectGivesUpOnlyWhenItCannotSucceed(t *testing.T) {
	for _, c := range []struct {
		status  int
		message string
		want    bool
	}{
		{401, "sign in again", true},
		{404, "sandbox not found", true},
		{409, "sandbox salty-sloop is stopped", true},
		{409, "sandbox salty-sloop is starting", false},
		{502, "worker is offline", false},
		{503, "control plane is restarting", false},
	} {
		if got := cannotReconnect(c.status, c.message); got != c.want {
			t.Errorf("%d %q: got %v", c.status, c.message, got)
		}
	}
}
