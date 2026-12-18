package tuipane

import (
	"regexp"
	"strings"
)

var questionFooter = regexp.MustCompile(`(?i)\b(enter|return) to (confirm|select|continue|submit|choose)\b|\besc to (cancel|exit|go back|close|skip)\b|\bpress (enter|return)\b|\(y/n\)`)

func StartupQuestion(screen string) (title string, ok bool) {
	plain := Plain(screen)
	if AtInputBox(screen) || !questionFooter.MatchString(plain) {
		return "", false
	}
	return ScreenTitle(plain), true
}

func ScreenTitle(screen string) string {
	for _, line := range strings.Split(Plain(screen), "\n") {
		text := strings.TrimSpace(line)
		if text == "" || strings.Trim(text, "─━═╌-▔ ") == "" || strings.ContainsAny(string([]rune(text)[0]), "╭╰│┌└") {
			continue
		}
		return strings.TrimSuffix(text, ":")
	}
	return ""
}
