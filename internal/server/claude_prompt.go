package server

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/anforsm/bat.dev/internal/api"
)

const (
	promptMaxChoices     = 9
	promptMaxHeaderLines = 40
	promptMinRuleWidth   = 20
)

var (
	promptOptionPattern = regexp.MustCompile(`^\s*(❯\s*)?(\d{1,2})\.\s+(\S.*?)\s*$`)
	promptChoicePattern = regexp.MustCompile(`^(\s*)(❯\s+)?(\S.*?)\s*$`)
	promptClosesPattern = regexp.MustCompile(`Closes in (\d+)s`)
	promptFooterMarkers = []string{"Esc to cancel", "Enter to select", "Enter to confirm", "Esc to exit", "Esc to close"}
	promptRuleRunes     = "─╌━-═ "
	promptTabRunes      = "←☐☒✔"
)

func parsePrompt(pane string) api.SessionPrompt {
	lines := strings.Split(strings.TrimRight(pane, "\n "), "\n")
	prompt := api.SessionPrompt{Options: []api.SessionPromptOption{}}
	footer := lastFooter(lines)
	if footer < 0 {
		return prompt
	}
	options, start := choiceOptions(lines[:footer])
	if start < 0 {
		options, start = numberedOptions(lines[:footer])
	}
	if start < 0 {
		return prompt
	}
	prompt.Options = options
	if match := promptClosesPattern.FindStringSubmatch(lines[footer]); match != nil {
		prompt.ClosesIn, _ = strconv.Atoi(match[1])
	}
	describePrompt(&prompt, lines[:start])
	return prompt
}

func lastFooter(lines []string) int {
	for index := len(lines) - 1; index >= 0; index-- {
		for _, marker := range promptFooterMarkers {
			if strings.Contains(lines[index], marker) {
				return index
			}
		}
	}
	return -1
}

func numberedOptions(lines []string) ([]api.SessionPromptOption, int) {
	start, end := lastOptionRun(lines)
	if start < 0 {
		return nil, -1
	}
	var options []api.SessionPromptOption
	for index := start; index <= end; index++ {
		match := promptOptionPattern.FindStringSubmatch(lines[index])
		if match == nil {
			continue
		}
		option := api.SessionPromptOption{Key: match[2], Label: match[3], Selected: match[1] != ""}
		if validKey(option.Key) {
			option.Keys = []string{option.Key}
		}
		options = append(options, option)
	}
	return options, start
}

func lastOptionRun(lines []string) (int, int) {
	start, end, next := -1, -1, 1
	bestStart, bestEnd := -1, -1
	for index, line := range lines {
		match := promptOptionPattern.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		number := 0
		fmt.Sscanf(match[2], "%d", &number)
		if number == 1 {
			start, next = index, 1
		}
		if start >= 0 && number == next {
			end = index
			next++
			bestStart, bestEnd = start, end
		}
	}
	return bestStart, bestEnd
}

func choiceOptions(lines []string) ([]api.SessionPromptOption, int) {
	end := len(lines) - 1
	for end >= 0 && strings.TrimSpace(lines[end]) == "" {
		end--
	}
	start := end
	for start > 0 && strings.TrimSpace(lines[start-1]) != "" {
		start--
	}
	if end < 0 || end-start+1 < 2 || end-start+1 > promptMaxChoices {
		return nil, -1
	}
	column, selected := -1, -1
	var options []api.SessionPromptOption
	for index := start; index <= end; index++ {
		line := lines[index]
		if promptOptionPattern.MatchString(line) || isPromptRule(strings.TrimSpace(line)) {
			return nil, -1
		}
		match := promptChoicePattern.FindStringSubmatch(line)
		textColumn := utf8.RuneCountInString(match[1]) + utf8.RuneCountInString(match[2])
		if column >= 0 && textColumn != column {
			return nil, -1
		}
		column = textColumn
		if match[2] != "" {
			if selected >= 0 {
				return nil, -1
			}
			selected = len(options)
		}
		options = append(options, api.SessionPromptOption{Label: match[3], Selected: match[2] != ""})
	}
	if selected < 0 {
		return nil, -1
	}
	for index := range options {
		options[index].Keys = arrowKeys(index - selected)
	}
	return options, start
}

func arrowKeys(steps int) []string {
	key := "Down"
	if steps < 0 {
		key, steps = "Up", -steps
	}
	keys := make([]string, 0, steps+1)
	for range steps {
		keys = append(keys, key)
	}
	return append(keys, "Enter")
}

func describePrompt(prompt *api.SessionPrompt, lines []string) {
	top := lastFullRule(lines)
	if top < 0 {
		for index := len(lines) - 1; index >= 0; index-- {
			if text := strings.TrimSpace(lines[index]); text != "" && !isPromptRule(text) {
				prompt.Question = text
				return
			}
		}
		return
	}
	width := utf8.RuneCountInString(strings.TrimSpace(lines[top]))
	header := lines[top+1:]
	if len(header) > promptMaxHeaderLines {
		header = header[len(header)-promptMaxHeaderLines:]
	}
	paragraphs := promptParagraphs(header, width)
	if len(paragraphs) == 0 {
		return
	}
	last := len(paragraphs) - 1
	prompt.Question = paragraphs[last]
	if last > 0 {
		prompt.Title = paragraphs[0]
	}
	if last > 1 {
		prompt.Body = paragraphs[1:last]
	}
}

func lastFullRule(lines []string) int {
	for index := len(lines) - 1; index >= 0; index-- {
		text := strings.TrimSpace(lines[index])
		if utf8.RuneCountInString(text) >= promptMinRuleWidth && strings.Trim(text, "─") == "" {
			return index
		}
	}
	return -1
}

func promptParagraphs(lines []string, width int) []string {
	var paragraphs []string
	var current strings.Builder
	previous := ""
	flush := func() {
		if current.Len() > 0 {
			paragraphs = append(paragraphs, current.String())
			current.Reset()
		}
	}
	for _, line := range lines {
		line = strings.TrimRight(line, " \u00a0")
		text := strings.TrimSpace(line)
		if text == "" || isPromptRule(text) {
			flush()
			continue
		}
		if strings.ContainsRune(promptTabRunes, []rune(text)[0]) {
			continue
		}
		if current.Len() > 0 {
			if softWrapped(previous, text, width) {
				current.WriteString(" ")
			} else {
				current.WriteString("\n")
			}
		}
		current.WriteString(text)
		previous = line
	}
	flush()
	return paragraphs
}

func softWrapped(previous, next string, width int) bool {
	word, _, _ := strings.Cut(next, " ")
	return utf8.RuneCountInString(previous)+1+utf8.RuneCountInString(word) > width
}

func isPromptRule(text string) bool {
	return strings.Trim(text, promptRuleRunes) == ""
}

func (s *Server) handleSessionPrompt(w http.ResponseWriter, r *http.Request) {
	rec, sid, ok := s.sessionTarget(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), sessionInputTimeout)
	defer cancel()
	pane, ok := s.livePane(ctx, w, rec.ID, sid)
	if !ok {
		return
	}
	screen, err := s.paneScreen(ctx, rec.ID, pane)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, parsePrompt(screen))
}

func (s *Server) paneScreen(ctx context.Context, sandboxID, pane string) (string, error) {
	return s.sandboxOutput(ctx, sandboxID, fmt.Sprintf("tmux capture-pane -p -t '%s'", pane), 1<<18)
}
