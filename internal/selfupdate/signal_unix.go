//go:build !windows

package selfupdate

import "syscall"

func signalHangup(pid int) error {
	return syscall.Kill(pid, syscall.SIGHUP)
}
