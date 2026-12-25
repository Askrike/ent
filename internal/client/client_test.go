package client

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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
	if err == nil || err.Error() != "you are not signed in to https://ent.example.com: run ent login to sign in" {
		t.Errorf("signed out: %v", err)
	}
}

func droppingServer(t *testing.T, drops int) (*Client, *atomic.Int32) {
	var seen atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if int(seen.Add(1)) <= drops {
			conn, _, _ := w.(http.Hijacker).Hijack()
			conn.Close()
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`[]`))
	}))
	t.Cleanup(srv.Close)
	saved := readRetryDelays
	readRetryDelays = []time.Duration{time.Millisecond, time.Millisecond}
	t.Cleanup(func() { readRetryDelays = saved })
	c, _ := New(Config{URL: srv.URL, Token: "ent_test"})
	return c, &seen
}

func TestReadsSurviveADroppedConnection(t *testing.T) {
	c, seen := droppingServer(t, 2)
	if _, err := c.ListEverySandbox(context.Background()); err != nil {
		t.Fatalf("ListEverySandbox after two drops: %v", err)
	}
	if got := seen.Load(); got != 3 {
		t.Errorf("requests = %d, want 3", got)
	}
}

func TestReadsGiveUpAfterThreeDrops(t *testing.T) {
	c, seen := droppingServer(t, 10)
	_, err := c.ListSandboxes(context.Background())
	var unreachable *UnreachableError
	if !errors.As(err, &unreachable) {
		t.Fatalf("err = %v, want an UnreachableError", err)
	}
	if got := seen.Load(); got != 3 {
		t.Errorf("requests = %d, want 3", got)
	}
}

func TestChangesAreNeverSentTwice(t *testing.T) {
	c, seen := droppingServer(t, 1)
	if err := c.DeleteSandbox(context.Background(), "us-test", false); err == nil {
		t.Fatal("DeleteSandbox over a dropped connection succeeded")
	}
	if got := seen.Load(); got != 1 {
		t.Errorf("requests = %d, want 1", got)
	}
}

func TestAReadThatNeverAnswersGivesUpInPlainWords(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	savedTimeout, savedDelays := readTimeout, readRetryDelays
	readTimeout, readRetryDelays = 50*time.Millisecond, []time.Duration{time.Millisecond}
	t.Cleanup(func() { readTimeout, readRetryDelays = savedTimeout, savedDelays })
	c, _ := New(Config{URL: srv.URL, Token: "ent_test"})
	_, err := c.ListSandboxes(context.Background())
	if err == nil || !strings.Contains(err.Error(), "it did not answer in time") {
		t.Fatalf("err = %v, want a plain did-not-answer error", err)
	}
}

func TestListSandboxesIsYoursPlusSharedWithYou(t *testing.T) {
	var scopes []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scope := r.URL.Query().Get("scope")
		scopes = append(scopes, scope)
		w.Header().Set("Content-Type", "application/json")
		switch scope {
		case "mine":
			w.Write([]byte(`[{"id":"a","name":"mine"},{"id":"b","name":"both"}]`))
		case "shared":
			w.Write([]byte(`[{"id":"b","name":"both"},{"id":"c","name":"theirs"}]`))
		default:
			w.Write([]byte(`[{"id":"x","name":"someone-elses"}]`))
		}
	}))
	t.Cleanup(srv.Close)
	c, _ := New(Config{URL: srv.URL, Token: "ent_test"})
	list, err := c.ListSandboxes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, sb := range list {
		names = append(names, sb.Name)
	}
	if strings.Join(names, " ") != "mine both theirs" {
		t.Errorf("names = %v", names)
	}
	if strings.Join(scopes, " ") != "mine shared" {
		t.Errorf("scopes = %v", scopes)
	}
}

func TestAWriteCutOffMidAnswerSaysItMayHaveHappened(t *testing.T) {
	c, _ := droppingServer(t, 1)
	err := c.Do(context.Background(), http.MethodPost, "/api/v1/things", map[string]string{"a": "b"}, nil)
	if err == nil || !strings.Contains(err.Error(), "may already have done this") || strings.Contains(err.Error(), `Post "`) {
		t.Fatalf("post err = %v", err)
	}
	closed := httptest.NewServer(http.NotFoundHandler())
	address := closed.URL
	closed.Close()
	refused, _ := New(Config{URL: address, Token: "ent_test"})
	err = refused.Do(context.Background(), http.MethodPost, "/api/v1/things", nil, nil)
	if err == nil || strings.Contains(err.Error(), "may already have done this") || !strings.Contains(err.Error(), "nothing answered there") {
		t.Fatalf("refused post err = %v", err)
	}
}

func TestConnectingToAnUnreachableServerIsExplainedInPlainWords(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := "http://" + listener.Addr().String()
	listener.Close()
	c, _ := New(Config{URL: address, Token: "ent_test"})
	_, err = c.connectOnce(context.Background(), "web")
	if want := "could not reach " + address + " (nothing answered there)"; err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Fatalf("err = %v, want it to start with %q", err, want)
	}
}

func TestASlowReadSaysItIsStillWaitingAndAQuickOneDoesNot(t *testing.T) {
	delay := make(chan time.Duration, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(<-delay)
		w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	saved := stillWaitingAfter
	stillWaitingAfter = 30 * time.Millisecond
	t.Cleanup(func() { stillWaitingAfter = saved })
	var said atomic.Int32
	c, _ := New(Config{URL: srv.URL, Token: "ent_test"})
	c.StillWaiting = func() { said.Add(1) }
	delay <- 0
	if _, err := c.Status(context.Background()); err != nil || said.Load() != 0 {
		t.Fatalf("quick read: err %v, said still waiting %d times", err, said.Load())
	}
	delay <- 150 * time.Millisecond
	if _, err := c.Status(context.Background()); err != nil || said.Load() != 1 {
		t.Fatalf("slow read: err %v, said still waiting %d times", err, said.Load())
	}
	time.Sleep(60 * time.Millisecond)
	if said.Load() != 1 {
		t.Fatalf("said still waiting %d times after the read ended", said.Load())
	}
}
