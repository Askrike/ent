package server

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/tuipane"
)

const (
	promptMaxChoices      = 9
	promptMaxGroups       = 40
	promptMaxHeaderLines  = 40
	promptWrapMargin      = 8
	promptMinRuleWidth    = 20
	promptFooterReach     = 3
	promptMaxScreenLines  = 40
	promptDraftMaxLines   = 60
	promptLinkMaxSegments = 12
	promptProblemReach    = 2
)

var (
	promptOptionPattern   = regexp.MustCompile(`^\s*(❯\s*)?(\d{1,2})\.\s+(\S.*?)\s*$`)
	promptChoicePattern   = regexp.MustCompile(`^(\s*)(❯\s+)?(\S.*?)\s*$`)
	promptClosesPattern   = regexp.MustCompile(`Closes in (\d+)s`)
	promptFooterPattern   = regexp.MustCompile(`\b(Enter|Esc) to [a-z]|\besc to (cancel|close|reject)\b|\benter to confirm\b`)
	promptFieldPattern    = regexp.MustCompile(`^\s*>(\s|$)`)
	promptLinkPattern     = regexp.MustCompile(`https?://\S+`)
	promptProblemPattern  = regexp.MustCompile(`^(✘|✗|⚠|×|Error\b)`)
	promptKeyHintPattern  = regexp.MustCompile(`^(?:[↑↓] \d+ more lines?|shift\+tab to .*)$`)
	promptPlanFilePattern = regexp.MustCompile(`\.claude/plans/([A-Za-z0-9_-]+)\.md\b`)
	promptRuleRunes       = "─╌━-═▔ "
	promptTabRunes        = "←☐☒✔"
	promptQuoteBar        = "│"
)

func parsePrompt(pane string) api.SessionPrompt {
	return parsePromptLines(pane, nil)
}

func parseColourPrompt(screen string) api.SessionPrompt {
	coloured := strings.Split(screen, "\n")
	plain := tuipane.Plain(screen)
	plainLines := strings.Split(plain, "\n")
	width := screenWidth(plainLines)
	described := map[int]bool{}
	for index, line := range coloured {
		starts, _ := greyEnds(line)
		_, previousEnds := greyEnds(strings.Join(coloured[max(index-1, 0):index], ""))
		described[index] = starts && (!previousEnds || index < len(plainLines) && !roomlessWrap(plainLines[index-1], plainLines[index], width))
	}
	return parsePromptLines(plain, described)
}

var tabGaps = regexp.MustCompile(`[ \x{a0}]{2,}`)

var sgrSequence = regexp.MustCompile(`^\x1b\[([0-9;]*)m`)

func greyEnds(line string) (first, last bool) {
	grey, seen := false, false
	for index := 0; index < len(line); index++ {
		if match := sgrSequence.FindStringSubmatch(line[index:]); match != nil {
			grey = greyAfter(grey, strings.Split(match[1], ";"))
			index += len(match[0]) - 1
			continue
		}
		if line[index] == ' ' || line[index] == 0x1b {
			continue
		}
		if !seen {
			first, seen = grey, true
		}
		last = grey
	}
	return first, last
}

func greyAfter(grey bool, codes []string) bool {
	for index := 0; index < len(codes); index++ {
		switch code := codes[index]; {
		case code == "" || code == "0" || code == "39" || code == "22":
			grey = false
		case code == "2" || code == "90":
			grey = true
		case code == "38" && index+2 < len(codes) && codes[index+1] == "5":
			n, _ := strconv.Atoi(codes[index+2])
			grey = n == 8 || n >= 232
			index += 2
		case code == "38" && index+4 < len(codes) && codes[index+1] == "2":
			grey = codes[index+2] == codes[index+3] && codes[index+3] == codes[index+4]
			index += 4
		case code >= "30" && code <= "37" && len(code) == 2, code >= "91" && code <= "97" && len(code) == 2:
			grey = false
		}
	}
	return grey
}

func parsePromptLines(pane string, described map[int]bool) api.SessionPrompt {
	lines := strings.Split(strings.TrimRight(pane, "\n "), "\n")
	prompt := api.SessionPrompt{Options: []api.SessionPromptOption{}}
	footer := lastFooter(lines)
	if footer < 0 {
		footer = footerlessMenu(lines)
	}
	if footer < 0 {
		prompt.Draft = inputDraft(lines)
		return prompt
	}
	body := lines[:footer]
	options, start := choiceOptions(body)
	if start < 0 {
		options, start = numberedOptions(body, described)
	}
	if start < 0 {
		options, start = groupedChoices(body)
	}
	if start >= 0 {
		prompt.Options = options
		if footer < len(lines) {
			if match := promptClosesPattern.FindStringSubmatch(lines[footer]); match != nil {
				prompt.ClosesIn, _ = strconv.Atoi(match[1])
			}
		}
		describePrompt(&prompt, lines[:start])
		return prompt
	}
	if field, problem := inputField(body); field >= 0 {
		prompt.Input = true
		prompt.Problem = problem
		links, linkLines := paneLinks(body[:field])
		prompt.Links = links
		describePrompt(&prompt, withoutLines(body[:field], linkLines))
		return prompt
	}
	prompt.Screen = dialogScreen(lines, footer)
	return prompt
}

func lastFooter(lines []string) int {
	seen := 0
	for index := len(lines) - 1; index >= 0 && seen < promptFooterReach; index-- {
		if strings.TrimSpace(lines[index]) == "" {
			continue
		}
		seen++
		if promptFooterPattern.MatchString(lines[index]) {
			return index
		}
	}
	return -1
}

func footerlessMenu(lines []string) int {
	last := len(lines) - 1
	for last >= 0 && strings.TrimSpace(lines[last]) == "" {
		last--
	}
	start, end := lastOptionRun(lines)
	if start < 0 || end != last {
		return -1
	}
	for index := start; index <= end; index++ {
		if match := promptOptionPattern.FindStringSubmatch(lines[index]); match != nil && match[1] != "" {
			return end + 1
		}
	}
	return -1
}

type choiceGroup struct {
	first  int
	lines  []string
	column int
	marked bool
}

func groupedChoices(lines []string) ([]api.SessionPromptOption, int) {
	var groups []choiceGroup
	end := len(lines) - 1
	for len(groups) < promptMaxGroups {
		for end >= 0 && strings.TrimSpace(lines[end]) == "" {
			end--
		}
		if end < 0 {
			break
		}
		start := end
		for start > 0 && strings.TrimSpace(lines[start-1]) != "" {
			start--
		}
		match := promptChoicePattern.FindStringSubmatch(lines[start])
		if isPromptRule(strings.TrimSpace(lines[start])) || promptOptionPattern.MatchString(lines[start]) {
			break
		}
		column := utf8.RuneCountInString(match[1]) + utf8.RuneCountInString(match[2])
		if len(groups) > 0 && column != groups[0].column {
			break
		}
		groups = append(groups, choiceGroup{first: start, lines: lines[start : end+1], column: column, marked: match[2] != ""})
		end = start - 1
	}
	if len(groups) < 2 {
		return nil, -1
	}
	selected := -1
	options := make([]api.SessionPromptOption, len(groups))
	for index := range groups {
		group := groups[len(groups)-1-index]
		if group.marked {
			if selected >= 0 {
				return nil, -1
			}
			selected = index
		}
		var details []string
		for _, line := range group.lines[1:] {
			details = append(details, strings.TrimSpace(line))
		}
		options[index] = api.SessionPromptOption{
			Label:    promptChoicePattern.FindStringSubmatch(group.lines[0])[3],
			Detail:   strings.Join(details, " · "),
			Selected: group.marked,
		}
	}
	if selected < 0 {
		return nil, -1
	}
	for index := range options {
		options[index].Keys = arrowKeys(index - selected)
	}
	return options, groups[len(groups)-1].first
}

func inputField(lines []string) (int, string) {
	var problems []string
	for index := len(lines) - 1; index >= 0; index-- {
		text := strings.TrimSpace(lines[index])
		switch {
		case text == "":
		case promptFieldPattern.MatchString(lines[index]):
			return index, strings.Join(problems, " ")
		case len(problems) < promptProblemReach && promptProblemPattern.MatchString(text):
			problems = append([]string{strings.TrimSpace(strings.TrimLeft(text, "✘✗⚠×! "))}, problems...)
		default:
			return -1, ""
		}
	}
	return -1, ""
}

func paneLinks(lines []string) ([]string, map[int]bool) {
	var links []string
	used := map[int]bool{}
	for index := 0; index < len(lines); index++ {
		line := strings.TrimRight(lines[index], " ")
		location := promptLinkPattern.FindStringIndex(line)
		if location == nil {
			continue
		}
		link := line[location[0]:location[1]]
		used[index] = true
		if location[1] == len(line) {
			for segment := 0; segment < promptLinkMaxSegments && index+1 < len(lines); segment++ {
				next := strings.TrimRight(lines[index+1], " ")
				if next == "" || strings.ContainsAny(next, " \t") {
					break
				}
				link += next
				index++
				used[index] = true
			}
		}
		links = append(links, link)
	}
	return links, used
}

func withoutLines(lines []string, drop map[int]bool) []string {
	kept := make([]string, 0, len(lines))
	for index, line := range lines {
		if !drop[index] {
			kept = append(kept, line)
		}
	}
	return kept
}

func dialogScreen(lines []string, footer int) []string {
	end := min(footer, len(lines)-1)
	start := lastFullRule(lines[:max(footer, 0)]) + 1
	var screen []string
	blank := false
	for _, line := range lines[start : end+1] {
		line = strings.TrimRight(line, " \u00a0")
		if strings.TrimSpace(line) == "" {
			blank = len(screen) > 0
			continue
		}
		if blank {
			screen = append(screen, "")
			blank = false
		}
		screen = append(screen, line)
	}
	if len(screen) > promptMaxScreenLines {
		screen = screen[len(screen)-promptMaxScreenLines:]
	}
	return screen
}

func inputDraft(lines []string) string {
	bottom := -1
	for index := len(lines) - 1; index >= 0; index-- {
		if isFullRule(lines[index]) {
			bottom = index
			break
		}
	}
	if bottom < 1 {
		return ""
	}
	top := -1
	for index := bottom - 1; index >= 0 && bottom-index <= promptDraftMaxLines; index-- {
		if isFullRule(lines[index]) || tuipane.IsBoxRule(lines[index]) {
			top = index
			break
		}
	}
	if top < 0 {
		return ""
	}
	box := lines[top+1 : bottom]
	if len(box) == 0 {
		return ""
	}
	first, shell := tuipane.CutShellPrompt(strings.TrimLeft(box[0], " "))
	mode := ""
	if shell {
		mode = tuipane.ShellModePrefix
	} else if first, shell = strings.CutPrefix(strings.TrimLeft(box[0], " "), "❯"); !shell {
		return ""
	}
	text := []string{strings.TrimSpace(first)}
	for _, line := range box[1:] {
		text = append(text, strings.TrimSpace(line))
	}
	return strings.TrimSpace(mode + strings.Join(text, "\n"))
}

func isFullRule(line string) bool {
	text := strings.TrimSpace(line)
	return utf8.RuneCountInString(text) >= promptMinRuleWidth && (strings.Trim(text, "─") == "" || strings.Trim(text, "▔") == "")
}

func numberedOptions(lines []string, described map[int]bool) ([]api.SessionPromptOption, int) {
	start, end := lastOptionRun(lines)
	if start < 0 {
		return nil, -1
	}
	var options []api.SessionPromptOption
	for index := start; index < len(lines); index++ {
		match := promptOptionPattern.FindStringSubmatch(lines[index])
		if match == nil {
			text := strings.TrimSpace(lines[index])
			if text == "" || isPromptRule(text) {
				if index > end {
					break
				}
				continue
			}
			if promptKeyHintPattern.MatchString(text) {
				continue
			}
			last := len(options) - 1
			switch {
			case last < 0 || !strings.HasPrefix(lines[index], " ") || text == options[last].Label:
			case described != nil && !described[index] && options[last].Detail == "":
				options[last].Label += " " + text
			default:
				options[last].Detail = strings.TrimSpace(options[last].Detail + " " + text)
			}
			continue
		}
		if index > end {
			break
		}
		option := api.SessionPromptOption{Key: match[2], Label: match[3], Selected: match[1] != ""}
		if validKey(option.Key) {
			option.Keys = []string{option.Key}
		}
		options = append(options, option)
	}
	return options, start
}

func roomlessWrap(previous, next string, width int) bool {
	return softWrapped(strings.TrimRight(previous, " \u00a0"), strings.TrimSpace(next), width-promptWrapMargin)
}

func screenWidth(lines []string) int {
	width := 0
	for _, line := range lines {
		width = max(width, utf8.RuneCountInString(strings.TrimRight(line, " \u00a0")))
	}
	return width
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
	outer := outerBorder(lines, top)
	if outer >= 0 {
		header = lines[outer+1:]
	}
	if outer < 0 && len(header) > promptMaxHeaderLines {
		header = header[len(header)-promptMaxHeaderLines:]
	}
	paragraphs := promptParagraphs(header, width)
	if len(paragraphs) == 0 {
		return
	}
	last := len(paragraphs) - 1
	prompt.Question = paragraphs[last]
	if last > 0 {
		prompt.Title = tabGaps.ReplaceAllString(paragraphs[0], " · ")
	}
	if last > 1 {
		prompt.Body = paragraphs[1:last]
	}
}

func outerBorder(lines []string, inner int) int {
	if !strings.HasPrefix(lines[inner], " ") {
		return -1
	}
	for index := inner - 1; index >= 0; index-- {
		if isFullRule(lines[index]) {
			if strings.HasPrefix(lines[index], " ") {
				return -1
			}
			return index
		}
	}
	return -1
}

func lastFullRule(lines []string) int {
	for index := len(lines) - 1; index >= 0; index-- {
		if isFullRule(lines[index]) {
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
		if unquoted, quoted := strings.CutPrefix(text, promptQuoteBar); quoted && strings.TrimSpace(unquoted) != "" {
			text = strings.TrimSpace(unquoted)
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
	if s.promptACP(w, r, rec, sid) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), sessionInputTimeout)
	defer cancel()
	pane, ok := s.answerPane(ctx, w, rec.ID, sid)
	if !ok {
		return
	}
	screen, err := s.sandboxOutput(ctx, rec.ID, colourCaptureScript(pane), paneScreenLimit)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	prompt := colourScreenPrompt(screen)
	if name := planFileOnScreen(screen, prompt); name != "" {
		if plan, err := s.sandboxOutput(ctx, rec.ID, planFileScript(name), planFileLimit); err == nil {
			prompt.Plan = strings.TrimSpace(plan)
		}
	}
	writeJSON(w, http.StatusOK, prompt)
}

const planFileLimit = 1 << 16

func planFileOnScreen(screen string, prompt api.SessionPrompt) string {
	if len(prompt.Options) == 0 {
		return ""
	}
	lines := strings.Split(strings.TrimRight(screen, "\n"), "\n")
	for index := len(lines) - 1; index >= 0 && index >= len(lines)-8; index-- {
		if match := promptPlanFilePattern.FindStringSubmatch(lines[index]); match != nil {
			return match[1]
		}
	}
	return ""
}

func planFileScript(name string) string {
	return fmt.Sprintf(`cat "$HOME/.claude/plans/%s.md"`, name)
}

const paneScreenLimit = 1 << 18

func colourCaptureScript(pane string) string {
	return fmt.Sprintf("tmux capture-pane -e -p -t '%s'", pane)
}

func colourScreenPrompt(screen string) api.SessionPrompt {
	prompt := parseColourPrompt(screen)
	if prompt.Draft != "" {
		if draft, ok := tuipane.InputDraft(screen); ok {
			prompt.Draft = draft
		}
	}
	return prompt
}

func (s *Server) paneScreen(ctx context.Context, sandboxID, pane string) (string, error) {
	return s.sandboxOutput(ctx, sandboxID, fmt.Sprintf("tmux capture-pane -p -t '%s'", pane), paneScreenLimit)
}

func (s *Server) paneDraft(ctx context.Context, sandboxID, pane string) (string, bool) {
	screen, err := s.sandboxOutput(ctx, sandboxID, colourCaptureScript(pane), paneScreenLimit)
	if err != nil {
		return "", false
	}
	return tuipane.InputDraft(screen)
}
