package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNixInstallsNeverUpdateThemselves(t *testing.T) {
	exe := "/nix/store/0123456789abcdfghijklmnpqrsvwxyz-ent-8cd1a0d/bin/ent"
	if !installedByNix(exe) {
		t.Fatal("a store path is not recognised as a Nix install")
	}
	if reason := autoUpdateBlocked(exe, 1000); !strings.Contains(reason, "Nix") {
		t.Fatalf("a Nix-installed CLI would overwrite the store: %q", reason)
	}
	if installedByNix("/usr/local/bin/ent") {
		t.Fatal("a plain install counts as Nix")
	}
}

func TestStableExecutablePrefersTheProfileLinkOverTheStorePath(t *testing.T) {
	store := t.TempDir()
	profile := t.TempDir()
	if err := os.Symlink(filepath.Join(store, "ent"), filepath.Join(profile, "ent")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", profile)
	plain := "/usr/local/bin/ent"
	if got := stableExecutable(plain); got != plain {
		t.Fatalf("a plain install moved to %s", got)
	}
	inStore := "/nix/store/0123456789abcdfghijklmnpqrsvwxyz-ent-8cd1a0d/bin/ent"
	if got := stableExecutable(inStore); got != inStore {
		t.Fatalf("an ent on PATH that is not from the Nix store replaced the store path: %s", got)
	}
}
