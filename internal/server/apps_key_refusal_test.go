package server

import (
	"errors"
	"strings"
	"testing"
)

func TestKeyRefusalBlamesTheAppWhenItIsNotThere(t *testing.T) {
	cases := map[string]string{
		`calling "initialize": sending "initialize": Not Found`:    "is not answering at its address right now (Not Found)",
		`connect: dial tcp: lookup ent.example: no such host`:      "is not answering at its address right now",
		`calling "initialize": sending "initialize": Unauthorized`: "did not accept that key (Unauthorized). Check that you copied all of it.",
		`calling "tools/list": invalid api key`:                    "did not accept that key (invalid api key)",
	}
	for raw, want := range cases {
		if got := keyRefusal("ent.garden", errors.New(raw)); !strings.HasPrefix(got, "ent.garden ") || !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want it to contain %q", raw, got, want)
		}
	}
}
