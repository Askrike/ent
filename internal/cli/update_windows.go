package cli

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
)

const executableSuffix = ".exe"

func swapBinary(next, exe string) error {
	previous := freeOldName(exe)
	if err := os.Rename(exe, previous); err != nil {
		return err
	}
	if err := os.Rename(next, exe); err != nil {
		os.Rename(previous, exe)
		return err
	}
	return nil
}

func freeOldName(exe string) string {
	stale, _ := filepath.Glob(exe + ".*.old")
	for _, path := range append(stale, exe+".old") {
		os.Remove(path)
	}
	previous := exe + ".old"
	if _, err := os.Stat(previous); errors.Is(err, fs.ErrNotExist) {
		return previous
	}
	return exe + "." + strconv.Itoa(os.Getpid()) + ".old"
}

func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000008 | 0x00000200, HideWindow: true}
}
