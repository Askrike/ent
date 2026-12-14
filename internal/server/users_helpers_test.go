package server

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
)

var nextGitHubID int64 = 1000

func addUser(t *testing.T, s *Server, login string, admin bool) api.User {
	t.Helper()
	nextGitHubID++
	u := api.User{ID: "u" + randomID(10), GitHubID: nextGitHubID, Login: login, Admin: admin, CreatedAt: time.Now().UTC()}
	if err := s.store.CreateUser(t.Context(), u); err != nil {
		t.Fatal(err)
	}
	return u
}

func sessionFor(t *testing.T, s *Server, u api.User) *http.Cookie {
	t.Helper()
	id := randomHex(32)
	if err := s.store.CreateSession(t.Context(), hashToken(id), u.ID, sessionTTL); err != nil {
		t.Fatal(err)
	}
	return &http.Cookie{Name: s.sessionCookieName(), Value: id}
}

func withUser(r *http.Request, u api.User) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), principalKey{}, principal{user: u}))
}

func userToken(t *testing.T, s *Server, u api.User) string {
	t.Helper()
	tok, err := s.newAPIToken(t.Context(), u.ID, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	return tok.Token
}

func TestGitHubLoginFromWhatAdminsPaste(t *testing.T) {
	for input, want := range map[string]string{
		"octocat":                    "octocat",
		" @octocat ":                 "octocat",
		"https://github.com/octocat": "octocat",
		"github.com/octocat/":        "octocat",
		"https://github.com/o/repo":  "o/repo",
		"":                           "",
	} {
		if got := githubLoginFrom(input); got != want {
			t.Errorf("githubLoginFrom(%q) = %q, want %q", input, got, want)
		}
	}
}
