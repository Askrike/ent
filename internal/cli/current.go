package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"

	"github.com/anforsm/bat.dev/internal/client"
)

const currentRef = "current"

var errNoTerminal = errors.New("current only works in an interactive terminal: pass the sandbox name")

func currentPath() string {
	return filepath.Join(filepath.Dir(client.ConfigPath()), "current.json")
}

func terminalSession() (string, error) {
	if !isTTY(os.Stdin) && !isTTY(os.Stderr) {
		return "", errNoTerminal
	}
	sid, err := unix.Getsid(0)
	if err != nil {
		return "", errNoTerminal
	}
	return strconv.Itoa(sid), nil
}

func sessionAlive(sid string) bool {
	pid, err := strconv.Atoi(sid)
	if err != nil {
		return false
	}
	return syscall.Kill(pid, 0) != syscall.ESRCH
}

func loadCurrent() map[string]string {
	terminals := map[string]string{}
	b, err := os.ReadFile(currentPath())
	if err == nil {
		json.Unmarshal(b, &terminals)
	}
	return terminals
}

func saveCurrent(terminals map[string]string) error {
	for sid := range terminals {
		if !sessionAlive(sid) {
			delete(terminals, sid)
		}
	}
	b, err := json.MarshalIndent(terminals, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(currentPath()), 0o700); err != nil {
		return err
	}
	return os.WriteFile(currentPath(), b, 0o600)
}

func currentSandbox() (string, error) {
	sid, err := terminalSession()
	if err != nil {
		return "", err
	}
	name := loadCurrent()[sid]
	if name == "" {
		return "", errors.New("no current sandbox in this terminal: run bat use <sandbox> or bat new, or pass the sandbox name")
	}
	return name, nil
}

func setCurrentSandbox(name string) error {
	sid, err := terminalSession()
	if err != nil {
		return err
	}
	terminals := loadCurrent()
	terminals[sid] = name
	return saveCurrent(terminals)
}

func clearCurrentSandbox() error {
	sid, err := terminalSession()
	if err != nil {
		return err
	}
	terminals := loadCurrent()
	delete(terminals, sid)
	return saveCurrent(terminals)
}

func replaceCurrentSandbox(from, to string) {
	terminals := loadCurrent()
	changed := false
	for sid, name := range terminals {
		if name == from {
			if to == "" {
				delete(terminals, sid)
			} else {
				terminals[sid] = to
			}
			changed = true
		}
	}
	if changed {
		saveCurrent(terminals)
	}
}

func resolveCurrent(ref string) (string, error) {
	if ref != currentRef {
		return ref, nil
	}
	return currentSandbox()
}

func sandboxArgPositions(cmd *cobra.Command) (first, all bool) {
	fields := strings.Fields(cmd.Use)
	if len(fields) < 2 {
		return false, false
	}
	switch fields[1] {
	case "<sandbox>", "[sandbox]":
		return true, false
	case "<sandbox>...":
		return true, true
	}
	return false, false
}

func acceptCurrent(cmd *cobra.Command) {
	for _, sub := range cmd.Commands() {
		acceptCurrent(sub)
	}
	first, all := sandboxArgPositions(cmd)
	if !first || cmd.RunE == nil {
		return
	}
	run := cmd.RunE
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		sandboxArgs := len(args)
		if !all {
			sandboxArgs = min(sandboxArgs, 1)
		}
		if dash := cmd.ArgsLenAtDash(); dash >= 0 {
			sandboxArgs = min(sandboxArgs, dash)
		}
		resolved := append([]string(nil), args...)
		for i := range sandboxArgs {
			name, err := resolveCurrent(resolved[i])
			if err != nil {
				return err
			}
			resolved[i] = name
		}
		return run(cmd, resolved)
	}
}
