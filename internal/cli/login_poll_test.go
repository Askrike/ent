package cli

import (
	"errors"
	"net/http"
	"strings"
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

func TestLoginWithARejectedTokenSaysTheTokenIsWrongNotThatYouAreSignedOut(t *testing.T) {
	unauthorized := &client.APIError{Status: http.StatusUnauthorized, Message: "you are signed out of https://ent.example.com"}
	got := rejectedToken("https://ent.example.com", true, unauthorized).Error()
	if !strings.Contains(got, "does not accept this token") || strings.Contains(got, "signed out") {
		t.Errorf("got %q", got)
	}
	if rejectedToken("https://ent.example.com", false, unauthorized) != error(unauthorized) {
		t.Error("a browser login's refusal should pass through unchanged")
	}
}
