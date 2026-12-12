package agent

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestEnsurePaneOOMPolicyWritesOnceAndReloads(t *testing.T) {
	dir := t.TempDir()
	defer func(path, sockets string, reload func(string) error) {
		paneOOMDropInPath, userManagerSockets, reloadUserManager = path, sockets, reload
	}(paneOOMDropInPath, userManagerSockets, reloadUserManager)
	paneOOMDropInPath = filepath.Join(dir, "etc/systemd/user/tmux-spawn-.scope.d/50-bat-oom.conf")
	userManagerSockets = filepath.Join(dir, "run/user/*/systemd/private")
	socket := filepath.Join(dir, "run/user", strconv.Itoa(os.Getuid()), "systemd/private")
	os.MkdirAll(filepath.Dir(socket), 0o755)
	os.WriteFile(socket, nil, 0o600)
	var reloaded []string
	reloadUserManager = func(name string) error {
		reloaded = append(reloaded, name)
		return nil
	}

	changed, err := EnsurePaneOOMPolicy()
	if err != nil || !changed {
		t.Fatalf("first run: changed=%v err=%v", changed, err)
	}
	got, _ := os.ReadFile(paneOOMDropInPath)
	if string(got) != PaneOOMDropIn {
		t.Fatalf("drop-in = %q", got)
	}
	if len(reloaded) != 1 {
		t.Fatalf("reloaded %v, want the current user's manager once", reloaded)
	}

	changed, err = EnsurePaneOOMPolicy()
	if err != nil || changed {
		t.Fatalf("second run: changed=%v err=%v", changed, err)
	}
	if len(reloaded) != 1 {
		t.Fatalf("reloaded again although nothing changed: %v", reloaded)
	}
}
