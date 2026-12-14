package cli

import (
	"os"
	"strconv"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/term"
)

const terminalResizePollInterval = 250 * time.Millisecond

func watchTerminalResize() (<-chan os.Signal, func()) {
	changes := make(chan os.Signal, 1)
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(terminalResizePollInterval)
		defer ticker.Stop()
		lastCols, lastRows, _ := term.GetSize(int(os.Stdout.Fd()))
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				cols, rows, err := term.GetSize(int(os.Stdout.Fd()))
				if err != nil || (cols == lastCols && rows == lastRows) {
					continue
				}
				lastCols, lastRows = cols, rows
				select {
				case changes <- syscall.Signal(0):
				default:
				}
			}
		}
	}()
	return changes, func() { close(done) }
}

func terminalSession() (string, error) {
	if !isTTY(os.Stdin) && !isTTY(os.Stderr) {
		return "", errNoTerminal
	}
	return strconv.Itoa(os.Getppid()), nil
}

func sessionAlive(sid string) bool {
	pid, err := strconv.Atoi(sid)
	if err != nil {
		return false
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(process)
	var code uint32
	if windows.GetExitCodeProcess(process, &code) != nil {
		return false
	}
	return code == stillActive
}

const (
	stillActive      = 259
	keyEventType     = 1
	returnKeyCode    = 0x0D
	consoleBatchSize = 64
)

type consoleKeyInput struct {
	EventType       uint16
	_               uint16
	KeyDown         int32
	RepeatCount     uint16
	VirtualKeyCode  uint16
	VirtualScanCode uint16
	Char            uint16
	ControlKeyState uint32
}

var peekConsoleInput = windows.NewLazySystemDLL("kernel32.dll").NewProc("PeekConsoleInputW")

func enterPending(console windows.Handle) (bool, error) {
	var records [consoleBatchSize]consoleKeyInput
	var read uint32
	ok, _, err := peekConsoleInput.Call(uintptr(console), uintptr(unsafe.Pointer(&records[0])), consoleBatchSize, uintptr(unsafe.Pointer(&read)))
	if ok == 0 {
		return false, err
	}
	for _, r := range records[:read] {
		if r.EventType == keyEventType && r.KeyDown != 0 && r.VirtualKeyCode == returnKeyCode {
			return true, nil
		}
	}
	return false, nil
}

func lineTyped(wait time.Duration) bool {
	if promptReader.Buffered() > 0 {
		return true
	}
	console := windows.Handle(os.Stdin.Fd())
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		pending, err := enterPending(console)
		if err != nil {
			time.Sleep(time.Until(deadline))
			return false
		}
		if pending {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

func init() {
	for _, f := range []*os.File{os.Stdout, os.Stderr} {
		console := windows.Handle(f.Fd())
		var mode uint32
		if windows.GetConsoleMode(console, &mode) == nil {
			windows.SetConsoleMode(console, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING)
		}
	}
}
