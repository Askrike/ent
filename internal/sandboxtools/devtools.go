package sandboxtools

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"syscall"
	"time"
)

const (
	ChromeDebugPort     = 9222
	chromeLauncher      = "/usr/local/bin/bat-chrome"
	devToolsMCPPackage  = "chrome-devtools-mcp@latest"
	chromeStartAttempts = 60
)

func ServeDevToolsMCP(extra []string) error {
	if err := ensureChrome(); err != nil {
		return err
	}
	args := append([]string{
		"--browser-url", fmt.Sprintf("http://127.0.0.1:%d", ChromeDebugPort),
		"--no-usage-statistics",
		"--no-performance-crux",
	}, extra...)
	if path, err := exec.LookPath("chrome-devtools-mcp"); err == nil {
		return syscall.Exec(path, append([]string{path}, args...), os.Environ())
	}
	npx, err := exec.LookPath("npx")
	if err != nil {
		return fmt.Errorf("chrome-devtools-mcp is not installed and npx is missing: %w", err)
	}
	return syscall.Exec(npx, append([]string{npx, "-y", devToolsMCPPackage}, args...), os.Environ())
}

func ensureChrome() error {
	if debuggerUp(ChromeDebugPort) {
		return nil
	}
	if os.Getenv("DISPLAY") == "" {
		os.Setenv("DISPLAY", ":1")
	}
	launch := exec.Command(chromeLauncher)
	launch.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := launch.Start(); err != nil {
		return fmt.Errorf("start Chrome: %w", err)
	}
	launch.Process.Release()
	for range chromeStartAttempts {
		if debuggerUp(ChromeDebugPort) {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("Chrome did not open its debugging port %d", ChromeDebugPort)
}

func debuggerUp(port int) bool {
	client := http.Client{Timeout: time.Second}
	res, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/json/version", port))
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode == http.StatusOK
}
