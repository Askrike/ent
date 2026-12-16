package cli

import (
	"errors"
	"net/http"
	"testing"

	"github.com/Askrike/ent/internal/client"
)

func TestLoginKeepsWaitingThroughANetworkBlipOrARestart(t *testing.T) {
	cases := []struct {
		err  error
		want bool
	}{
		{&client.UnreachableError{URL: "https://ent.example.com", Err: errors.New("connection reset by peer")}, true},
		{&client.APIError{Status: http.StatusBadGateway}, true},
		{&client.APIError{Status: http.StatusServiceUnavailable}, true},
		{&client.APIError{Status: http.StatusForbidden, Message: "your account is suspended"}, false},
		{&client.APIError{Status: http.StatusBadRequest}, false},
		{errors.New("something else"), false},
	}
	for _, c := range cases {
		if got := passingTrouble(c.err); got != c.want {
			t.Errorf("passingTrouble(%v) = %v, want %v", c.err, got, c.want)
		}
	}
}
