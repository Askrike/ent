package server

import (
	"net/http"
	"testing"
)

func TestGitIdentityRefusesAnEmailThatIsNotOne(t *testing.T) {
	s := newTestServer(t)
	token := userToken(t, s, addUser(t, s, "alice", false))
	for body, want := range map[string]int{
		`{"name":"Alice","email":"not an email"}`:      http.StatusBadRequest,
		`{"name":"Alice","email":"alice"}`:             http.StatusBadRequest,
		`{"name":"Alice","email":"<a@example.com>"}`:   http.StatusBadRequest,
		`{"name":"Alice","email":"alice@example.com"}`: http.StatusOK,
		`{"name":"Alice","email":""}`:                  http.StatusOK,
	} {
		if got := callBody(s, "PUT", "/api/v1/integrations/git", token, body); got.Code != want {
			t.Errorf("%s: %d, want %d: %s", body, got.Code, want, got.Body.String())
		}
	}
}
