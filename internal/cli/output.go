package cli

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/term"
)

func isTTY(f *os.File) bool {
	return term.IsTerminal(int(f.Fd()))
}

func wantJSON() bool {
	return jsonOutput || os.Getenv("BAT_JSON") == "1" || !isTTY(os.Stdout)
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
	line := func(cells []string) string {
		var b strings.Builder
		for i, cell := range cells {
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

func info(format string, a ...any) {
	fmt.Fprintf(os.Stderr, dim("› ")+format+"\n", a...)
}

func success(format string, a ...any) {
	fmt.Fprintf(os.Stderr, green("✓ ")+format+"\n", a...)
}
