package agent

import (
	"bytes"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
)

const PaneOOMDropIn = "[Scope]\nOOMPolicy=continue\n"

var (
	paneOOMDropInPath  = "/etc/systemd/user/tmux-spawn-.scope.d/50-ent-oom.conf"
	userManagerSockets = "/run/user/*/systemd/private"
	reloadUserManager  = func(name string) error {
		return exec.Command("systemctl", "--user", "--machine="+name+"@", "daemon-reload").Run()
	}
)

func EnsurePaneOOMPolicy() (bool, error) {
	if current, err := os.ReadFile(paneOOMDropInPath); err == nil && bytes.Equal(current, []byte(PaneOOMDropIn)) {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(paneOOMDropInPath), 0o755); err != nil {
		return false, err
	}
	if err := writeAtomic(paneOOMDropInPath, []byte(PaneOOMDropIn), 0o644, 0, 0); err != nil {
		return false, err
	}
	return true, reloadRunningUserManagers()
}

func reloadRunningUserManagers() error {
	sockets, _ := filepath.Glob(userManagerSockets)
	var firstErr error
	for _, socket := range sockets {
		uid := filepath.Base(filepath.Dir(filepath.Dir(socket)))
		account, err := user.LookupId(uid)
		if err != nil {
			continue
		}
		if err := reloadUserManager(account.Username); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
