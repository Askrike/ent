package cli

import (
	"strings"
	"testing"
)

func TestStatusCountsTheSandboxesEntLsShowsAndNamesTheServerTotalApart(t *testing.T) {
	if got := sandboxCount(11, 11); got != "11" {
		t.Fatalf("got %q", got)
	}
	got := sandboxCount(11, 14)
	if !strings.HasPrefix(got, "11 ") || !strings.Contains(got, "(14 on the whole server)") {
		t.Fatalf("got %q", got)
	}
}

func TestLogoutWithoutASignInSaysSo(t *testing.T) {
	if got := notSignedInToLogOut("https://ent.example.com"); got != "not signed in to https://ent.example.com, so there is nothing to log out of" {
		t.Fatalf("got %q", got)
	}
	if got := notSignedInToLogOut(""); got != "not signed in, so there is nothing to log out of" {
		t.Fatalf("got %q", got)
	}
}
