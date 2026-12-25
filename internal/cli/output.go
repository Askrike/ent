package cli

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"golang.org/x/term"
)

func isTTY(f *os.File) bool {
	return term.IsTerminal(int(f.Fd()))
}

func wantJSON() bool {
	return jsonOutput || os.Getenv("ENT_JSON") == "1" || !isTTY(os.Stdout)
}

func colorOn() bool {
	return os.Getenv("NO_COLOR") == "" && isTTY(os.Stdout) && isTTY(os.Stderr)
}

func paint(code, s string) string {
	if !colorOn() {
		return s
	}
	return "\033[" + code + "m" + s + "\033[0m"
}

func red(s string) string    { return paint("31", s) }
func green(s string) string  { return paint("32", s) }
func yellow(s string) string { return paint("33", s) }
func cyan(s string) string   { return paint("36", s) }
func dim(s string) string    { return paint("2", s) }
func bold(s string) string   { return paint("1", s) }

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.Encode(v)
}

var ansiEscape = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func visibleWidth(s string) int {
	return utf8.RuneCountInString(ansiEscape.ReplaceAllString(s, ""))
}

func table(header []string, rows [][]string) {
	printTable(header, rows, true)
}

func withoutEmptyColumns(header []string, rows [][]string, optional ...string) ([]string, [][]string) {
	for _, name := range optional {
		i := slices.Index(header, name)
		if i < 0 || slices.ContainsFunc(rows, func(r []string) bool { return i < len(r) && r[i] != "" }) {
			continue
		}
		header = slices.Delete(slices.Clone(header), i, i+1)
		trimmed := make([][]string, len(rows))
		for j, r := range rows {
			trimmed[j] = slices.Delete(slices.Clone(r), i, i+1)
		}
		rows = trimmed
	}
	return header, rows
}

func wholeValuesTable(header []string, rows [][]string) {
	printTable(header, rows, false)
}

func printTable(header []string, rows [][]string, fitTerminal bool) {
	head := make([]string, len(header))
	for i, h := range header {
		head[i] = strings.ToUpper(h)
	}
	widths := make([]int, len(head))
	for _, r := range append([][]string{head}, rows...) {
		for i, cell := range r {
			if i < len(widths) {
				widths[i] = max(widths[i], visibleWidth(cell))
			}
		}
	}
	if cols, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil && fitTerminal {
		shrinkColumns(widths, cols)
	}
	line := func(cells []string) string {
		var b strings.Builder
		for i, cell := range cells {
			if visibleWidth(cell) > widths[i] {
				cell = truncateCell(cell, widths[i])
			}
			b.WriteString(cell)
			if i < len(cells)-1 {
				b.WriteString(strings.Repeat(" ", widths[i]-visibleWidth(cell)+3))
			}
		}
		return b.String()
	}
	fmt.Println(dim(line(head)))
	for _, r := range rows {
		fmt.Println(line(r))
	}
}

const narrowestShrunkColumn = 16

func shrinkColumns(widths []int, cols int) {
	total := 3 * (len(widths) - 1)
	for _, w := range widths {
		total += w
	}
	for total > cols {
		widest := -1
		for i, w := range widths {
			if i > 0 && w > narrowestShrunkColumn && (widest < 0 || w > widths[widest]) {
				widest = i
			}
		}
		if widest < 0 {
			shrinkLastColumn(widths, total-cols)
			return
		}
		next := narrowestShrunkColumn
		for i, w := range widths {
			if i > 0 && i != widest && w > next {
				next = w
			}
		}
		cut := min(total-cols, max(widths[widest]-next, 1))
		widths[widest] -= cut
		total -= cut
	}
}

const narrowestLastColumn = 6

func shrinkLastColumn(widths []int, over int) {
	last := len(widths) - 1
	if last < 1 {
		return
	}
	if widths[last]-over >= narrowestLastColumn {
		widths[last] -= over
	}
}

func truncateCell(cell string, width int) string {
	var b strings.Builder
	styled := false
	visible := 0
	for rest := cell; rest != ""; {
		if loc := ansiEscape.FindStringIndex(rest); loc != nil && loc[0] == 0 {
			b.WriteString(rest[:loc[1]])
			styled = rest[:loc[1]] != "\x1b[0m"
			rest = rest[loc[1]:]
			continue
		}
		r, size := utf8.DecodeRuneInString(rest)
		if visible == width-1 {
			b.WriteString("…")
			break
		}
		b.WriteRune(r)
		visible++
		rest = rest[size:]
	}
	if styled {
		b.WriteString("\x1b[0m")
	}
	return b.String()
}

func gb(mb int) string {
	return strconv.FormatFloat(math.Round(float64(mb)/1024*10)/10, 'f', -1, 64)
}

func stateColor(state string) string {
	switch state {
	case "running", "online", "ready":
		return green(state)
	case "error", "offline":
		return red(state)
	case "stopped":
		return dim(state)
	default:
		return yellow(state)
	}
}

func ago(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

func uptimeSince(t time.Time) string {
	if time.Since(t) < time.Minute {
		return "<1m"
	}
	return strings.TrimSuffix(ago(t), " ago")
}

func info(format string, a ...any) {
	fmt.Fprintf(os.Stderr, dim("› ")+format+"\n", a...)
}

func success(format string, a ...any) {
	fmt.Fprintf(os.Stderr, green("✓ ")+format+"\n", a...)
}

var rawTerminals atomic.Int32

func makeRaw(fd int) (func(), error) {
	state, err := term.MakeRaw(fd)
	if err != nil {
		return nil, err
	}
	rawTerminals.Add(1)
	var once sync.Once
	return func() {
		once.Do(func() {
			term.Restore(fd, state)
			rawTerminals.Add(-1)
		})
	}, nil
}

var saidStillWaiting sync.Once

func stillWaitingNotice(server string) func() {
	return func() {
		if rawTerminals.Load() > 0 {
			return
		}
		saidStillWaiting.Do(func() { info("still waiting for %s to answer; Ctrl+C stops", server) })
	}
}
