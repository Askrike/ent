package cli

import (
	"os"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var readConsoleInput = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReadConsoleInputW")

var virtualKeySequences = map[uint16]string{
	0x26: "\x1b[A",
	0x28: "\x1b[B",
	0x24: "\x1b[H",
	0x23: "\x1b[F",
	0x21: "\x1b[5~",
	0x22: "\x1b[6~",
}

func keyReader(fd int) (func() ([]string, error), func()) {
	console := windows.Handle(fd)
	var mode uint32
	if windows.GetConsoleMode(console, &mode) != nil {
		return pipeKeyReader(), func() {}
	}
	windows.SetConsoleMode(console, mode&^windows.ENABLE_VIRTUAL_TERMINAL_INPUT|windows.ENABLE_WINDOW_INPUT)
	return func() ([]string, error) {
		var records [consoleBatchSize]consoleKeyInput
		var read uint32
		ok, _, err := readConsoleInput.Call(uintptr(console), uintptr(unsafe.Pointer(&records[0])), consoleBatchSize, uintptr(unsafe.Pointer(&read)))
		if ok == 0 {
			return nil, err
		}
		return consoleKeys(records[:read]), nil
	}, func() {}
}

func consoleKeys(records []consoleKeyInput) []string {
	var keys []string
	var pendingSurrogate rune
	for _, r := range records {
		if r.EventType != keyEventType || r.KeyDown == 0 {
			continue
		}
		if sequence, ok := virtualKeySequences[r.VirtualKeyCode]; ok {
			keys = append(keys, sequence)
			continue
		}
		if r.Char == 0 {
			continue
		}
		char := rune(r.Char)
		if utf16.IsSurrogate(char) {
			if pendingSurrogate == 0 {
				pendingSurrogate = char
				continue
			}
			char = utf16.DecodeRune(pendingSurrogate, char)
			pendingSurrogate = 0
		}
		keys = append(keys, string(char))
	}
	return keys
}

func pipeKeyReader() func() ([]string, error) {
	buf := make([]byte, 8)
	return func() ([]string, error) {
		n, err := os.Stdin.Read(buf)
		if err != nil {
			return nil, err
		}
		return splitKeys(buf[:n]), nil
	}
}
