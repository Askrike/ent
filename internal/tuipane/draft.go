package tuipane

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	dimRun          = regexp.MustCompile(`\x1b\[(?:0;)?2m.*?(\x1b\[(0|22)m|$)`)
	cursorOnDimText = regexp.MustCompile(`\x1b\[7m[^\x1b]\x1b\[(?:0;)?2m`)
	csi             = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
	osc             = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)
	busyFooter      = regexp.MustCompile(`esc to interrupt`)
)

func stripLine(l string) string {
	l = cursorOnDimText.ReplaceAllString(l, "\x1b[2m")
	return csi.ReplaceAllString(dimRun.ReplaceAllString(l, ""), "")
}

func Plain(screen string) string {
	return csi.ReplaceAllString(osc.ReplaceAllString(screen, ""), "")
}

func isRule(l string) bool {
	return IsBoxRule(l)
}

func IsBoxRule(l string) bool {
	t := strings.TrimSpace(l)
	if utf8.RuneCountInString(t) >= 20 && strings.Trim(t, "─") == "" {
		return true
	}
	return strings.HasPrefix(t, strings.Repeat("─", 20)) && strings.HasSuffix(t, " ─") && !strings.Contains(strings.Trim(t, "─"), "  ")
}

func InputDraft(screen string) (draft string, ok bool) {
	lines := strings.Split(screen, "\n")
	var rules []int
	for i, l := range lines {
		if isRule(stripLine(l)) {
			rules = append(rules, i)
		}
	}
	if len(rules) < 2 {
		return "", false
	}
	top, bottom := rules[len(rules)-2], rules[len(rules)-1]
	var parts []string
	for i, l := range lines[top+1 : bottom] {
		t := stripLine(l)
		if i == 0 {
			rest, mode, found := cutBoxPrompt(t)
			if !found {
				return "", false
			}
			t = rest
			parts = append(parts, mode)
		}
		parts = append(parts, strings.TrimSpace(strings.ReplaceAll(t, " ", " ")))
	}
	return strings.TrimSpace(parts[0] + strings.Join(parts[1:], "\n")), true
}

func cutBoxPrompt(line string) (rest, mode string, found bool) {
	line = strings.TrimLeft(line, " ")
	if rest, found := strings.CutPrefix(line, "❯"); found {
		return rest, "", true
	}
	if rest, found := CutShellPrompt(line); found {
		return rest, ShellModePrefix, true
	}
	return "", "", false
}

func CutShellPrompt(line string) (string, bool) {
	rest, found := strings.CutPrefix(line, ShellModePrefix)
	if !found || rest != "" && !strings.HasPrefix(rest, " ") && !strings.HasPrefix(rest, "\u00a0") {
		return "", false
	}
	return rest, true
}

const ShellModePrefix = "!"

func InShellMode(draft string) bool {
	return strings.HasPrefix(draft, ShellModePrefix)
}

func AtInputBox(screen string) bool {
	_, ok := InputDraft(screen)
	return ok && !busyFooter.MatchString(Plain(screen))
}
