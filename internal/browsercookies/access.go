package browsercookies

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const FullDiskAccessSettings = "x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles"

func OpenFullDiskAccess() error {
	if runtime.GOOS != "darwin" {
		return errors.New("System Settings only exists on macOS")
	}
	return exec.Command("open", FullDiskAccessSettings).Run()
}

var appsByBundle = map[string]string{
	"com.apple.Terminal":            "Terminal",
	"com.googlecode.iterm2":         "iTerm",
	"com.mitchellh.ghostty":         "Ghostty",
	"com.microsoft.VSCode":          "Visual Studio Code",
	"com.microsoft.VSCodeInsiders":  "Visual Studio Code - Insiders",
	"com.todesktop.230313mzl4w4u92": "Cursor",
	"com.exafunction.windsurf":      "Windsurf",
	"dev.warp.Warp-Stable":          "Warp",
	"com.github.wez.wezterm":        "WezTerm",
	"net.kovidgoyal.kitty":          "kitty",
	"org.alacritty":                 "Alacritty",
	"dev.zed.Zed":                   "Zed",
	"co.zeit.hyper":                 "Hyper",
	"com.apple.dt.Xcode":            "Xcode",
}

var appsByTermProgram = map[string]string{
	"Apple_Terminal": "Terminal",
	"iTerm.app":      "iTerm",
	"ghostty":        "Ghostty",
	"WezTerm":        "WezTerm",
	"WarpTerminal":   "Warp",
	"Hyper":          "Hyper",
	"Tabby":          "Tabby",
	"rio":            "Rio",
	"zed":            "Zed",
	"kitty":          "kitty",
	"Alacritty":      "Alacritty",
}

func TerminalApp() string {
	return terminalApp(os.Getenv, os.Getpid(), parentProcess)
}

func terminalApp(getenv func(string) string, pid int, parent func(pid int) (int, string, bool)) string {
	if app := appsByBundle[getenv("__CFBundleIdentifier")]; app != "" {
		return app
	}
	program := getenv("TERM_PROGRAM")
	if program == "vscode" {
		return codeEditor(getenv)
	}
	if app := appsByTermProgram[program]; app != "" {
		return app
	}
	for range 40 {
		ppid, command, ok := parent(pid)
		if !ok {
			break
		}
		if app := appFromPath(command); app != "" {
			return app
		}
		if ppid <= 1 || ppid == pid {
			break
		}
		pid = ppid
	}
	if getenv("KITTY_WINDOW_ID") != "" {
		return "kitty"
	}
	return ""
}

func codeEditor(getenv func(string) string) string {
	for _, hint := range []string{getenv("VSCODE_GIT_ASKPASS_NODE"), getenv("GIT_ASKPASS"), getenv("VSCODE_IPC_HOOK_CLI")} {
		if app := appFromPath(hint); app != "" {
			return app
		}
	}
	return "Visual Studio Code"
}

func appFromPath(path string) string {
	i := strings.Index(path, ".app/")
	if i < 0 {
		if !strings.HasSuffix(path, ".app") {
			return ""
		}
		i = len(path) - len(".app")
	}
	return filepath.Base(path[:i])
}

func parentProcess(pid int) (int, string, bool) {
	out, err := exec.Command("ps", "-o", "ppid=", "-o", "comm=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return 0, "", false
	}
	return parsePS(string(out))
}

func parsePS(line string) (int, string, bool) {
	ppidText, command, ok := strings.Cut(strings.TrimSpace(line), " ")
	if !ok {
		return 0, "", false
	}
	ppid, err := strconv.Atoi(ppidText)
	if err != nil {
		return 0, "", false
	}
	return ppid, strings.TrimSpace(command), true
}
