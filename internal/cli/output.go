package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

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

func table(header []string, rows [][]string) {
	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 3, ' ', 0)
	for i := range header {
		header[i] = dim(strings.ToUpper(header[i]))
	}
	fmt.Fprintln(tw, strings.Join(header, "\t"))
	for _, r := range rows {
		fmt.Fprintln(tw, strings.Join(r, "\t"))
	}
	tw.Flush()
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
