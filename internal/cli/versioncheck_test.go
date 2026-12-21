package cli

import (
	"errors"
	"net/http"
	"testing"

	"github.com/spf13/cobra"

	"github.com/Askrike/ent/internal/client"
	"github.com/Askrike/ent/internal/version"
)

func TestOutdatedComparesWithTheServer(t *testing.T) {
	old := version.Version
	t.Cleanup(func() { version.Version = old })
	version.Version = "fed242a"
	if !outdated("8feaced") {
		t.Fatal("fed242a against 8feaced should be outdated")
	}
	for _, server := range []string{"fed242a", "", "dev"} {
		if outdated(server) {
			t.Fatalf("outdated(%q) = true", server)
		}
	}
	version.Version = "dev"
	if outdated("8feaced") {
		t.Fatal("a dev build should never be outdated")
	}
}

func TestVersionCheckSkipsLocalCommands(t *testing.T) {
	root := &cobra.Command{Use: "ent"}
	worker := &cobra.Command{Use: "worker"}
	join := &cobra.Command{Use: "join"}
	ls := &cobra.Command{Use: "ls"}
	worker.AddCommand(join, ls)
	root.AddCommand(worker)
	if !versionCheckSkipped(join) {
		t.Fatal("ent worker join should skip the version check")
	}
	if versionCheckSkipped(ls) {
		t.Fatal("ent worker ls should check the version")
	}
}

func TestVersionLabelAddsOneLeadingV(t *testing.T) {
	cases := map[string]string{
		"v0.1.0-656-gdceb5711": "v0.1.0-656-gdceb5711",
		"0.2.0":                "v0.2.0",
		"dev":                  "dev",
		"8feaced":              "8feaced",
		"":                     "",
	}
	for in, want := range cases {
		if got := versionLabel(in); got != want {
			t.Errorf("versionLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestForbiddenSpotsALimitedTokenRefusal(t *testing.T) {
	if !forbidden(&client.APIError{Status: http.StatusForbidden, Message: "this API token has limited permissions"}) {
		t.Fatal("a 403 is a refusal")
	}
	if forbidden(&client.APIError{Status: http.StatusUnauthorized}) || forbidden(errors.New("boom")) || forbidden(nil) {
		t.Fatal("only a 403 is a refusal")
	}
}
