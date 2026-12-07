package server

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/anforsm/bat.dev/internal/api"
)

var (
	promptOptionPattern = regexp.MustCompile(`^\s*(❯\s*)?(\d{1,2})\.\s+(\S.*?)\s*$`)
	promptFooterMarkers = []string{"Esc to cancel", "Enter to select", "Enter to confirm", "Esc to exit"}
	promptRuleRunes     = "─╌━-═ "
)

func parsePrompt(pane string) api.SessionPrompt {
	lines := strings.Split(strings.TrimRight(pane, "\n "), "\n")
	prompt := api.SessionPrompt{Options: []api.SessionPromptOption{}}
	start, end := lastOptionRun(lines)
	if start < 0 || !hasPromptFooter(lines[end+1:]) {
		return prompt
	}
	for index := start; index <= end; index++ {
		match := promptOptionPattern.FindStringSubmatch(lines[index])
		if match == nil {
			continue
		}
		prompt.Options = append(prompt.Options, api.SessionPromptOption{Key: match[2], Label: match[3], Selected: match[1] != ""})
	}
	for index := start - 1; index >= 0; index-- {
		text := strings.TrimSpace(lines[index])
		if text == "" || strings.Trim(text, promptRuleRunes) == "" {
			continue
		}
		prompt.Question = text
		break
	}
	return prompt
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

func hasPromptFooter(lines []string) bool {
	for _, line := range lines {
		for _, marker := range promptFooterMarkers {
			if strings.Contains(line, marker) {
				return true
			}
		}
	}
	return false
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
	var out limitedBuffer
	out.limit = 1 << 18
	if _, err := s.runInSandbox(ctx, rec.ID, fmt.Sprintf("tmux capture-pane -p -t '%s' -S -60", pane), &out); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, parsePrompt(out.String()))
}
