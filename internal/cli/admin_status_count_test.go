package cli

import (
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/client"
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

func TestLoggingInAgainRetiresOnlyTheTokenItReplacesOnTheSameServer(t *testing.T) {
	old := client.Config{URL: "https://ent.example.com", Token: "ent_old"}
	if !replacesLoginToken(old, client.Config{URL: "https://ent.example.com", Token: "ent_new"}) {
		t.Fatal("kept the token a new login replaced")
	}
	if replacesLoginToken(old, client.Config{URL: "https://other.example.com", Token: "ent_new"}) {
		t.Fatal("touched a token of another server")
	}
	if replacesLoginToken(old, old) || replacesLoginToken(client.Config{URL: old.URL}, old) {
		t.Fatal("revoked the token in use, or one that was never there")
	}
}
