package client

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/api"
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
	err := c.ArchiveSession(context.Background(), "mossy-oak", "3f9a")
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
		{409, "sandbox mossy-oak is stopped", true},
		{409, "sandbox mossy-oak is starting", false},
		{502, "worker is offline", false},
		{503, "control plane is restarting", false},
	} {
		if got := cannotReconnect(c.status, c.message); got != c.want {
			t.Errorf("%d %q: got %v", c.status, c.message, got)
		}
	}
}

func TestUnreachableServersAreExplainedInPlainWords(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := "http://" + listener.Addr().String()
	listener.Close()
	c, _ := New(Config{URL: address, Token: "ent_test"})
	_, err = c.ListSandboxes(context.Background())
	var unreachable *UnreachableError
	if !errors.As(err, &unreachable) {
		t.Fatalf("err = %v, want an UnreachableError", err)
	}
	if want := "could not reach " + address + " (nothing answered there)"; !strings.HasPrefix(err.Error(), want) {
		t.Errorf("err = %q, want it to start with %q", err, want)
	}
	missing := &UnreachableError{URL: "https://nosuch.invalid", Err: &net.DNSError{Err: "no such host", Name: "nosuch.invalid", IsNotFound: true}}
	if !strings.HasPrefix(missing.Error(), "there is no server at https://nosuch.invalid") {
		t.Errorf("dns error = %q", missing)
	}
}

func TestSignedOutNamesTheServerToSignInTo(t *testing.T) {
	if _, err := New(Config{}); err != ErrNotLoggedIn {
		t.Errorf("no config: %v", err)
	}
	_, err := New(Config{URL: "https://ent.example.com"})
	if err == nil || err.Error() != "you are signed out of https://ent.example.com: run ent login to sign in again" {
		t.Errorf("signed out: %v", err)
	}
}
