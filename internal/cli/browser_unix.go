//go:build !windows

package cli

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
)

func openBrowser(url string) error {
	cmd := browserCommand(url)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

func browserCommand(url string) *exec.Cmd {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", url)
	}
	if insideWSL() {
		if path, err := exec.LookPath("wslview"); err == nil {
			return exec.Command(path, url)
		}
		return exec.Command("cmd.exe", "/c", "start", "", strings.ReplaceAll(url, "&", "^&"))
	}
	return exec.Command("xdg-open", url)
}

func insideWSL() bool {
	if os.Getenv("WSL_DISTRO_NAME") != "" {
		return true
	}
	version, err := os.ReadFile("/proc/sys/kernel/osrelease")
	return err == nil && strings.Contains(strings.ToLower(string(version)), "microsoft")
}
