//go:build !windows

package cli

import (
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func watchTerminalResize() (<-chan os.Signal, func()) {
	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	return winch, func() { signal.Stop(winch) }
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

func lineTyped(wait time.Duration) bool {
	if promptReader.Buffered() > 0 {
		return true
	}
	fd := int(os.Stdin.Fd())
	var set unix.FdSet
	set.Zero()
	set.Set(fd)
	timeout := unix.NsecToTimeval(wait.Nanoseconds())
	n, err := unix.Select(fd+1, &set, nil, nil, &timeout)
	if err != nil {
		time.Sleep(wait)
		return false
	}
	return n > 0
}
