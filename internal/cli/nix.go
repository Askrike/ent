package cli

import (
	"os/exec"
	"path/filepath"
	"strings"
)

const nixUpdateHint = "update it through Nix instead: nix profile upgrade ent, or update the ent flake input and rebuild"

func installedByNix(exe string) bool {
	return strings.HasPrefix(exe, "/nix/store/")
}

func stableExecutable(exe string) string {
	if !installedByNix(exe) {
		return exe
	}
	onPath, err := exec.LookPath("ent")
	if err != nil || installedByNix(onPath) {
		return exe
	}
	if resolved, err := filepath.EvalSymlinks(onPath); err != nil || !installedByNix(resolved) {
		return exe
	}
	if abs, err := filepath.Abs(onPath); err == nil {
		return abs
	}
	return exe
}
