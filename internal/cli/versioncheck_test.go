package cli

import (
	"testing"

	"github.com/spf13/cobra"

	"github.com/anforsm/bat.dev/internal/version"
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
	root := &cobra.Command{Use: "bat"}
	worker := &cobra.Command{Use: "worker"}
	join := &cobra.Command{Use: "join"}
	ls := &cobra.Command{Use: "ls"}
	worker.AddCommand(join, ls)
	root.AddCommand(worker)
	if !versionCheckSkipped(join) {
		t.Fatal("bat worker join should skip the version check")
	}
	if versionCheckSkipped(ls) {
		t.Fatal("bat worker ls should check the version")
	}
}
