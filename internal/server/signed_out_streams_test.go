package server

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestOpenStreamsEndWhenTheirSignInIsRevoked(t *testing.T) {
	previous := credentialRecheck
	credentialRecheck = 50 * time.Millisecond
	t.Cleanup(func() { credentialRecheck = previous })

	s := newTestServer(t)
	alice := addUser(t, s, "alice", true)
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)

	stream := func(t *testing.T, authorize func(*http.Request)) <-chan struct{} {
		t.Helper()
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/api/v1/events", nil)
		authorize(req)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("events: %d", resp.StatusCode)
		}
		ended := make(chan struct{})
		go func() {
			defer close(ended)
			defer resp.Body.Close()
			lines := bufio.NewScanner(resp.Body)
			for lines.Scan() {
			}
		}()
		return ended
	}
	waitEnded := func(t *testing.T, ended <-chan struct{}, want bool) {
		t.Helper()
		select {
		case <-ended:
			if !want {
				t.Fatal("a stream with a valid sign-in ended")
			}
		case <-time.After(500 * time.Millisecond):
			if want {
				t.Fatal("the stream kept running after its sign-in was revoked")
			}
		}
	}

	t.Run("dashboard sign-out", func(t *testing.T) {
		cookie := sessionFor(t, s, alice)
		other := sessionFor(t, s, alice)
		ended := stream(t, func(r *http.Request) { r.AddCookie(cookie) })
		kept := stream(t, func(r *http.Request) { r.AddCookie(other) })
		waitEnded(t, ended, false)
		if rec := send(s, http.MethodPost, "/api/v1/auth/logout", "", cookie); rec.Code != http.StatusOK {
			t.Fatalf("logout: %d", rec.Code)
		}
		waitEnded(t, ended, true)
		waitEnded(t, kept, false)
	})

	t.Run("revoked API token", func(t *testing.T) {
		token, err := s.newAPIToken(t.Context(), alice.ID, "cli", nil)
		if err != nil {
			t.Fatal(err)
		}
		ended := stream(t, func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token.Token) })
		if rec := call(s, http.MethodDelete, "/api/v1/tokens/"+token.ID, token.Token); rec.Code >= 300 {
			t.Fatalf("revoke: %d %s", rec.Code, rec.Body)
		}
		waitEnded(t, ended, true)
	})
}
