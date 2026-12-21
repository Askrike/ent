package apps

import (
	"net/http"
	"testing"

	"golang.org/x/oauth2"
)

func TestRefreshRefusedOnlyWhenTheSignInServerSaysNo(t *testing.T) {
	answer := func(status int, code string) error {
		return &oauth2.RetrieveError{Response: &http.Response{StatusCode: status}, ErrorCode: code}
	}
	cases := []struct {
		name    string
		err     error
		refused bool
	}{
		{"invalid grant", answer(http.StatusBadRequest, "invalid_grant"), true},
		{"bare 401", answer(http.StatusUnauthorized, ""), true},
		{"503 with an error code", answer(http.StatusServiceUnavailable, "temporarily_unavailable"), false},
		{"500 with an error code", answer(http.StatusInternalServerError, "invalid_grant"), false},
		{"429", answer(http.StatusTooManyRequests, "slow_down"), false},
		{"temporarily unavailable on a 400", answer(http.StatusBadRequest, "temporarily_unavailable"), false},
		{"bare 502", answer(http.StatusBadGateway, ""), false},
	}
	for _, c := range cases {
		if got := RefreshRefused(c.err); got != c.refused {
			t.Errorf("%s: refused %v, want %v", c.name, got, c.refused)
		}
	}
}
