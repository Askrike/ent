//go:build !windows

package cli

import (
	"os"
	"os/exec"
	"syscall"
)

const executableSuffix = ""

func swapBinary(next, exe string) error {
	return os.Rename(next, exe)
}

func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
