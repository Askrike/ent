package sandboxtools

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/secretredact"
)

const (
	ChromeDebugPort     = 9222
	chromeLauncher      = "/usr/local/bin/ent-chrome"
	devToolsMCPPackage  = "chrome-devtools-mcp@latest"
	browserMCPPackage   = "@playwright/mcp@latest"
	browserInitPage     = "/usr/local/lib/ent/browser-init-page.ts"
	BrowserOutputDir    = "/home/user/.cache/ent-browser"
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
	if _, err := chromeVersion(context.Background()); err != nil {
		return err
	}
	closeAbandonedWindows()
	proxy, err := startWindowProxy(newWindowRegistry())
	if err != nil {
		return err
	}
	args := []string{
		"--cdp-endpoint", proxy.endpoint(),
		"--timeout-action", "15000",
		"--caps", "vision,pdf",
		"--output-dir", BrowserOutputDir,
	}
	if _, err := os.Stat(browserInitPage); err == nil {
		args = append(args, "--init-page", browserInitPage)
	}
	return serveRedactedMCPThen(proxy.shutdown, "playwright-mcp", browserMCPPackage, append(args, withoutIsolationFlags(extra)...), []string{BrowserOutputDir})
}

func withoutIsolationFlags(args []string) []string {
	var kept []string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--storage-state" || args[i] == "--isolated":
			if args[i] == "--storage-state" {
				i++
			}
		case strings.HasPrefix(args[i], "--storage-state="):
		default:
			kept = append(kept, args[i])
		}
	}
	return kept
}

func serveRedactedMCP(command, pkg string, args, fileDirs []string) error {
	return serveRedactedMCPThen(func() {}, command, pkg, args, fileDirs)
}

func serveRedactedMCPThen(beforeExit func(), command, pkg string, args, fileDirs []string) error {
	if path, err := exec.LookPath(command); err == nil {
		return secretredact.ServeMCP(path, args, fileDirs, beforeExit)
	}
	npx, err := exec.LookPath("npx")
	if err != nil {
		beforeExit()
		return fmt.Errorf("%s is not installed and npx is missing: %w", command, err)
	}
	return secretredact.ServeMCP(npx, append([]string{"-y", pkg}, args...), fileDirs, beforeExit)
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
