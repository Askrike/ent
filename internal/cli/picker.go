package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/term"
)

var errPickCancelled = errors.New("cancelled")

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
	width, height, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || width < 20 {
		width, height = 80, 24
	}
	visible := min(len(items), max(height-4, 3))
	first := 0
	drawn := 0
	render := func() {
		if drawn > 0 {
			fmt.Fprintf(os.Stderr, "\x1b[%dA", drawn)
		}
		lines := []string{bold(title) + dim("  ↑↓ move · enter select · q quit")}
		first = min(max(first, selected-visible+1), selected)
		for i := first; i < first+visible; i++ {
			marker := "  "
			line := clip(items[i], width-4)
			if i == selected {
				marker = cyan("❯ ")
				line = bold(line)
			}
			lines = append(lines, marker+line)
		}
		for _, l := range lines {
			fmt.Fprintf(os.Stderr, "\r\x1b[2K%s\r\n", l)
		}
		drawn = len(lines)
	}
	clear := func() {
		fmt.Fprintf(os.Stderr, "\x1b[%dA\x1b[J", drawn)
	}
	fmt.Fprint(os.Stderr, "\x1b[?25l")
	defer fmt.Fprint(os.Stderr, "\x1b[?25h")
	render()
	buf := make([]byte, 8)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil {
			clear()
			return -1, err
		}
		for _, key := range splitKeys(buf[:n]) {
			switch {
			case key == "\r" || key == "\n":
				clear()
				return selected, nil
			case key == "\x03" || key == "q" || key == "\x1b":
				clear()
				return -1, errPickCancelled
			case key == "\x1b[A" || key == "\x1bOA" || key == "k" || key == "\x10":
				selected = (selected - 1 + len(items)) % len(items)
			case key == "\x1b[B" || key == "\x1bOB" || key == "j" || key == "\x0e":
				selected = (selected + 1) % len(items)
			case key == "\x1b[H" || key == "g":
				selected = 0
			case key == "\x1b[F" || key == "G":
				selected = len(items) - 1
			case len(key) == 1 && key[0] >= '1' && key[0] <= '9' && int(key[0]-'1') < len(items):
				clear()
				return int(key[0] - '1'), nil
			}
		}
		render()
	}
}

func splitKeys(b []byte) []string {
	var keys []string
	for len(b) > 0 {
		size := 1
		if len(b) >= 3 && b[0] == 0x1b && (b[1] == '[' || b[1] == 'O') {
			size = 3
		}
		keys = append(keys, string(b[:size]))
		b = b[size:]
	}
	return keys
}

func clip(s string, width int) string {
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		return r
	}, s)
	runes := []rune(s)
	if len(runes) <= width {
		return s
	}
	return string(runes[:max(width-1, 0)]) + "…"
}
