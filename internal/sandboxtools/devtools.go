package sandboxtools

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"time"

	"github.com/Askrike/ent/internal/secretredact"
)

const (
	ChromeDebugPort     = 9222
	chromeLauncher      = "/usr/local/bin/bat-chrome"
	devToolsMCPPackage  = "chrome-devtools-mcp@latest"
	browserMCPPackage   = "@playwright/mcp@latest"
	browserInitPage     = "/usr/local/lib/bat/browser-init-page.ts"
	BrowserOutputDir    = "/home/user/.cache/bat-browser"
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
	return serveRedactedMCP("chrome-devtools-mcp", devToolsMCPPackage, args, nil)
}

func ServeBrowserMCP(extra []string) error {
	if err := ensureChrome(); err != nil {
		return err
	}
	args := []string{
		"--cdp-endpoint", fmt.Sprintf("http://127.0.0.1:%d", ChromeDebugPort),
		"--isolated",
		"--timeout-action", "15000",
		"--caps", "vision,pdf",
		"--output-dir", BrowserOutputDir,
	}
	if _, err := os.Stat(browserInitPage); err == nil {
		args = append(args, "--init-page", browserInitPage)
	}
	return serveRedactedMCP("playwright-mcp", browserMCPPackage, append(args, extra...), []string{BrowserOutputDir})
}

func serveRedactedMCP(command, pkg string, args, fileDirs []string) error {
	if path, err := exec.LookPath(command); err == nil {
		return secretredact.ServeMCP(path, args, fileDirs)
	}
	npx, err := exec.LookPath("npx")
	if err != nil {
		return fmt.Errorf("%s is not installed and npx is missing: %w", command, err)
	}
	return secretredact.ServeMCP(npx, append([]string{"-y", pkg}, args...), fileDirs)
}

func ensureChrome() error {
	if debuggerUp(ChromeDebugPort) {
		return nil
	}
	if os.Getenv("DISPLAY") == "" {
		os.Setenv("DISPLAY", ":1")
	}
	launch := exec.Command(chromeLauncher)
	launch.SysProcAttr = detachedSession()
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
