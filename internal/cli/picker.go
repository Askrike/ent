package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/term"
	"golang.org/x/text/width"
)

var errPickCancelled = errors.New("cancelled")

const (
	keyUp       = "\x1b[A"
	keyDown     = "\x1b[B"
	keyHome     = "\x1b[H"
	keyEnd      = "\x1b[F"
	keyPageUp   = "\x1b[5~"
	keyPageDown = "\x1b[6~"
	keyEscape   = "\x1b"
	pickHint    = "  ↑↓ move · enter select · q quit"
)

func pick(title string, items []string, selected int) (int, error) {
	if len(items) == 0 {
		return -1, errors.New("nothing to choose from")
	}
	fd := int(os.Stdin.Fd())
	state, err := term.MakeRaw(fd)
	if err != nil {
		return -1, err
	}
	defer term.Restore(fd, state)
	first := 0
	var drawn []string
	drawnWidth := 0
	visible := 1
	render := func() {
		cols, rows := pickerSize()
		if len(drawn) > 0 {
			fmt.Fprintf(os.Stderr, "\r\x1b[%dA\x1b[J", rowsTaken(drawn, cols, drawnWidth))
		}
		visible = min(len(items), max(rows-3, 1))
		first = min(max(first, selected-visible+1), selected)
		lines := []string{pickerTitle(title, selected, len(items), visible, cols-1)}
		for i := first; i < first+visible; i++ {
			marker := "  "
			line := clip(items[i], cols-3)
			if i == selected {
				marker = cyan("❯ ")
				line = bold(line)
			}
			lines = append(lines, marker+line)
		}
		for _, l := range lines {
			fmt.Fprintf(os.Stderr, "%s\r\n", l)
		}
		drawn, drawnWidth = lines, cols
	}
	clear := func() {
		cols, _ := pickerSize()
		fmt.Fprintf(os.Stderr, "\r\x1b[%dA\x1b[J", rowsTaken(drawn, cols, drawnWidth))
	}
	fmt.Fprint(os.Stderr, "\x1b[?25l")
	defer fmt.Fprint(os.Stderr, "\x1b[?25h")
	render()
	readKeys, stop := keyReader(fd)
	defer stop()
	for {
		keys, err := readKeys()
		if err != nil {
			clear()
			return -1, err
		}
		for _, key := range keys {
			switch {
			case key == "\r" || key == "\n":
				clear()
				return selected, nil
			case key == "\x03" || key == "q" || key == keyEscape:
				clear()
				return -1, errPickCancelled
			case key == keyUp || key == "k" || key == "\x10":
				selected = (selected - 1 + len(items)) % len(items)
			case key == keyDown || key == "j" || key == "\x0e":
				selected = (selected + 1) % len(items)
			case key == keyHome || key == "g":
				selected = 0
			case key == keyEnd || key == "G":
				selected = len(items) - 1
			case key == keyPageUp:
				selected = max(selected-visible, 0)
			case key == keyPageDown:
				selected = min(selected+visible, len(items)-1)
			case len(key) == 1 && key[0] >= '1' && key[0] <= '9' && int(key[0]-'1') < len(items):
				clear()
				return int(key[0] - '1'), nil
			}
		}
		render()
	}
}

func pickerSize() (int, int) {
	for _, f := range []*os.File{os.Stderr, os.Stdout, os.Stdin} {
		if cols, rows, err := term.GetSize(int(f.Fd())); err == nil && cols > 0 && rows > 0 {
			return max(cols, 8), rows
		}
	}
	return 80, 24
}

func pickerTitle(title string, selected, total, visible, room int) string {
	position := ""
	if visible < total {
		position = fmt.Sprintf("  %d/%d", selected+1, total)
	}
	title = clip(title, room)
	for _, hint := range []string{position + pickHint, position} {
		if displayWidth(title)+displayWidth(hint) <= room {
			return bold(title) + dim(hint)
		}
	}
	return bold(title)
}

func rowsTaken(lines []string, cols, drawnCols int) int {
	if cols >= drawnCols {
		return len(lines)
	}
	rows := 0
	for _, l := range lines {
		rows += max(1, (displayWidth(stripANSI(l))+cols-1)/cols)
	}
	return rows
}

func stripANSI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			i += 2
			for i < len(s) && (s[i] < 0x40 || s[i] > 0x7e) {
				i++
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func splitKeys(b []byte) []string {
	var keys []string
	for len(b) > 0 {
		size, key := nextKey(b)
		if key != "" {
			keys = append(keys, key)
		}
		b = b[size:]
	}
	return keys
}

func nextKey(b []byte) (int, string) {
	if b[0] != 0x1b || len(b) == 1 {
		return 1, string(b[:1])
	}
	switch b[1] {
	case 'O':
		if len(b) < 3 {
			return len(b), ""
		}
		return 3, controlKey(b[2], "")
	case '[':
		end := 2
		for end < len(b) && (b[end] < 0x40 || b[end] > 0x7e) {
			end++
		}
		if end == len(b) {
			return len(b), ""
		}
		return end + 1, controlKey(b[end], string(b[2:end]))
	}
	return 2, ""
}

func controlKey(final byte, params string) string {
	switch final {
	case 'A':
		return keyUp
	case 'B':
		return keyDown
	case 'H':
		return keyHome
	case 'F':
		return keyEnd
	case '~':
		switch params {
		case "1", "7":
			return keyHome
		case "4", "8":
			return keyEnd
		case "5":
			return keyPageUp
		case "6":
			return keyPageDown
		}
	}
	return ""
}

func displayWidth(s string) int {
	n := 0
	for _, r := range s {
		n += runeWidth(r)
	}
	return n
}

func runeWidth(r rune) int {
	switch width.LookupRune(r).Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return 2
	}
	return 1
}

func clip(s string, room int) string {
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		return r
	}, s)
	if displayWidth(s) <= room {
		return s
	}
	var b strings.Builder
	used := 0
	for _, r := range s {
		if used+runeWidth(r) > room-1 {
			break
		}
		b.WriteRune(r)
		used += runeWidth(r)
	}
	return b.String() + "…"
}
