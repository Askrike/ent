//go:build !windows

package sandboxtools

import "syscall"

func detachedSession() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true}
}
