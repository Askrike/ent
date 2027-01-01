package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
	"github.com/Askrike/ent/internal/tuipane"
)

const (
	recordSeparator       = "\x1e"
	sessionListLimit      = 60
	sessionPreviewLength  = 280
	sessionTextLimit      = 20000
	sessionToolLimit      = 4000
	sessionInputLimit     = 24000
	sessionMaxKeys        = 24
	sessionImageLimit     = 1 << 20
	sessionImageFetchMax  = 64 << 20
	sessionDefaultTail    = 300
	sessionMaxTail        = 2000
	sessionMaxLineBytes   = 32 << 20
	sessionListTimeout    = 20 * time.Second
	sessionInputTimeout   = 15 * time.Second
	sessionStreamKeepWarm = 20 * time.Second
	sessionStartingMaxAge = 2 * time.Minute
)

var sessionIDPattern = regexp.MustCompile(`^[0-9a-fA-F-]{8,64}$`)

var planSlugTitle = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)+$`)

const sessionFileLines = `grep -m 4 '"type":"user"' -- "$f"
    grep '"type":"user"' -- "$f" | grep -v '"type":"tool_result"' | grep -v '"isMeta":true' | tail -n 1
    grep '"type":"ai-title"' -- "$f" | grep -Ev '"aiTitle":"[a-z0-9]+(-[a-z0-9]+)+"' | tail -n 1
    grep '"type":"custom-title"' -- "$f" | tail -n 1
    grep '"type":"last-prompt"' -- "$f" | tail -n 1
    grep '"type":"assistant"' -- "$f" | grep '"type":"text"' | tail -n 3`

const sessionFileRecord = `  meta=$(stat -c '%s %Y' -- "$f")
  printf '\036file %s %s\n' "$meta" "$f"
  lines="$HOME/.cache/ent/session-lines/$(printf '%s' "$f" | tr '/ ' '__').$(printf '%s' "$meta" | tr ' ' .)"
  if [ ! -f "$lines" ] && mkdir -p "${lines%/*}" 2>/dev/null; then
    rm -f "${lines%.*.*}".*
    { ` + sessionFileLines + `
    } > "$lines.$$" 2>/dev/null && mv -f "$lines.$$" "$lines"
  fi
  cat -- "$lines" 2>/dev/null || {
    ` + sessionFileLines + `
  }
`

var sessionListScript = `printf '\036live\n'
for p in "$HOME"/.claude/sessions/*.json; do
  [ -f "$p" ] || continue
  pid=$(basename "$p" .json)
  [ -d "/proc/$pid" ] || continue
  ent-agent session status "$p" 2>/dev/null || { tr -d '\n' < "$p"; echo; }
done
cd "$HOME/.claude/projects" 2>/dev/null && ls -t -- */*.jsonl 2>/dev/null | head -n ` + strconv.Itoa(sessionListLimit) + ` | while IFS= read -r f; do
` + sessionFileRecord + `done
printf '\036starting\n'
for p in "$HOME"/.cache/ent/sessions/*.starting; do
  [ -s "$p" ] || continue
  grep -q '"waiting":true' -- "$p" && continue
  tr -d '\n' < "$p"; echo
done
` + startupQuestionsScript + `
printf '\036attached\n'
for p in "$HOME"/.claude/sessions/*.json; do
  [ -f "$p" ] || continue
  [ -d "/proc/$(basename "$p" .json)" ] || continue
  target=$(grep -o '"tmux":"[^"]*"' -- "$p" | cut -d'"' -f4)
  [ -n "$target" ] || continue
  tmux list-clients -t "${target%%:*}" 2>/dev/null | grep -q . && grep -o '"sessionId":"[^"]*"' -- "$p" | cut -d'"' -f4
done
printf '\036notices\n'
for p in "$HOME"/.claude/sessions/*.json; do
  [ -f "$p" ] || continue
  [ -d "/proc/$(basename "$p" .json)" ] || continue
  grep -q '"status":"waiting"' -- "$p" || continue
  target=$(grep -o '"tmux":"[^"]*"' -- "$p" | cut -d'"' -f4)
  case "$target" in *%*) pane="%${target##*%}" ;; *) continue ;; esac
  tmux capture-pane -p -t "$pane" 2>/dev/null | grep -Eq 'Closes in [0-9]+s' && grep -o '"sessionId":"[^"]*"' -- "$p" | cut -d'"' -f4
done
printf '\036parents\n'
for p in "$HOME"/.claude/sessions/*.json; do
  [ -r "/proc/$(basename "$p" .json)/environ" ] || continue
  parent=$(tr '\0' '\n' < "/proc/$(basename "$p" .json)/environ" 2>/dev/null | sed -n 's/^CLAUDE_CODE_SESSION_ID=//p')
  [ -n "$parent" ] && printf '%s %s\n' "$(grep -o '"sessionId":"[^"]*"' -- "$p" | cut -d'"' -f4)" "$parent"
done
printf '\036untouched\n'
for p in "$HOME"/.claude/sessions/*.json; do
  [ -f "$p" ] || continue
  [ -d "/proc/$(basename "$p" .json)" ] || continue
  grep -q '"kind":"interactive"' -- "$p" && grep -q '"tmux":"' -- "$p" || continue
  id=$(grep -o '"sessionId":"[^"]*"' -- "$p" | cut -d'"' -f4)
  set -- "$HOME"/.claude/projects/*/"$id.jsonl"
  [ -e "$1" ] || echo "$id"
done
printf '\036archived\n'
ls -- "$HOME/` + archivedSessionsDir + `" 2>/dev/null
true`

type transcriptLine struct {
	Type             string          `json:"type"`
	Subtype          string          `json:"subtype"`
	UUID             string          `json:"uuid"`
	ParentUUID       string          `json:"parentUuid"`
	Timestamp        time.Time       `json:"timestamp"`
	Cwd              string          `json:"cwd"`
	IsMeta           bool            `json:"isMeta"`
	IsSidechain      bool            `json:"isSidechain"`
	IsCompactSummary bool            `json:"isCompactSummary"`
	AITitle          string          `json:"aiTitle"`
	CustomTitle      string          `json:"customTitle"`
	LastPrompt       string          `json:"lastPrompt"`
	Content          json.RawMessage `json:"content"`
	Operation        string          `json:"operation"`
	PromptID         string          `json:"promptId"`
	Reason           string          `json:"reason"`
	Attachment       struct {
		Type        string          `json:"type"`
		Prompt      json.RawMessage `json:"prompt"`
		CommandMode string          `json:"commandMode"`
		Origin      struct {
			Kind string `json:"kind"`
		} `json:"origin"`
	} `json:"attachment"`
	Message struct {
		Model      string          `json:"model"`
		Content    json.RawMessage `json:"content"`
		StopReason string          `json:"stop_reason"`
	} `json:"message"`
}

type contentBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
	Source    struct {
		Type      string `json:"type"`
		MediaType string `json:"media_type"`
		Data      string `json:"data"`
	} `json:"source"`
}

type liveSession struct {
	PID        int    `json:"pid"`
	SessionID  string `json:"sessionId"`
	Cwd        string `json:"cwd"`
	Status     string `json:"status"`
	WaitingFor string `json:"waitingFor"`
	Tmux       string `json:"tmux"`
	StartedAt  int64  `json:"startedAt"`
	Engine     string `json:"engine"`
}

func parseSessionListing(out string, sb api.Sandbox) []api.ClaudeSession {
	live := map[string]liveSession{}
	var starting []api.ClaudeSession
	archived := map[string]bool{}
	attached := map[string]bool{}
	notices := map[string]bool{}
	spawnedBy := map[string]string{}
	var untouched []string
	var sessions []api.ClaudeSession
	for _, record := range strings.Split(out, recordSeparator) {
		header, body, _ := strings.Cut(record, "\n")
		switch {
		case header == "live":
			for _, line := range strings.Split(body, "\n") {
				var ls liveSession
				if json.Unmarshal([]byte(line), &ls) == nil && ls.SessionID != "" {
					live[ls.SessionID] = ls
				}
			}
		case header == "starting":
			for _, line := range strings.Split(body, "\n") {
				var placeholder api.ClaudeSession
				if json.Unmarshal([]byte(line), &placeholder) == nil && sessionIDPattern.MatchString(placeholder.ID) {
					starting = append(starting, placeholder)
				}
			}
		case header == "attached":
			for _, id := range strings.Fields(body) {
				attached[id] = true
			}
		case header == "notices":
			for _, id := range strings.Fields(body) {
				notices[id] = true
			}
		case header == "parents":
			for _, line := range strings.Split(body, "\n") {
				child, parent, ok := strings.Cut(strings.TrimSpace(line), " ")
				if ok && child != parent && sessionIDPattern.MatchString(child) && sessionIDPattern.MatchString(parent) {
					spawnedBy[child] = parent
				}
			}
		case header == "untouched":
			untouched = strings.Fields(body)
		case header == "archived":
			for _, id := range strings.Fields(body) {
				archived[id] = true
			}
		case strings.HasPrefix(header, "file "):
			if s, ok := parseSessionRecord(strings.TrimPrefix(header, "file "), body); ok {
				s.SandboxID, s.SandboxName = sb.ID, sb.Name
				sessions = append(sessions, s)
			}
		}
	}
	sessions = append(sessions, untouchedSessions(untouched, live, sessions, sb)...)
	for i := range sessions {
		sessions[i].Archived = archived[sessions[i].ID]
		if parent, ok := spawnedBy[sessions[i].ID]; ok {
			sessions[i].ParentID = parent
		}
		if sessions[i].ParentID != "" {
			sessions[i].ParentSandboxID = sb.ID
		}
		if ls, ok := live[sessions[i].ID]; ok {
			sessions[i].Archived = false
			sessions[i].Attached = attached[sessions[i].ID]
			sessions[i].Running = true
			sessions[i].Working = ls.Status == "busy"
			sessions[i].Waiting = ls.Status == "waiting" && !notices[sessions[i].ID]
			sessions[i].Tmux = tmuxPane(ls.Tmux)
			sessions[i].Engine = ls.Engine
			if sessions[i].Waiting {
				sessions[i].WaitingFor = ls.WaitingFor
			}
			if ls.Cwd != "" {
				sessions[i].Cwd = ls.Cwd
			}
		}
	}
	askingAtStartup(sessions, starting)
	keepStartingBusy(sessions, starting, time.Now())
	keepLaunchDetails(sessions, starting)
	return append(sessions, unlistedStarting(starting, sessions, sb, time.Now())...)
}

const startupQuestionsScript = `for p in "$HOME"/.cache/ent/sessions/*.starting; do
  grep -q '"waiting":true' -- "$p" 2>/dev/null || continue
  id=$(basename "$p" .starting)
  pane=$(grep -o '"tmux":"%[0-9]*"' -- "$p" | cut -d'"' -f4)
  [ -n "$pane" ] && [ "$(tmux display-message -p -t "$pane" '#{session_name}' 2>/dev/null)" = "ent-$(printf %.8s "$id")" ] || continue
  tr -d '\n' < "$p"; echo
done`

var startupPanePattern = regexp.MustCompile(`^%[0-9]+$`)

func startupPane(s api.ClaudeSession) string {
	if !s.Waiting || !startupPanePattern.MatchString(s.Tmux) {
		return ""
	}
	return s.Tmux
}

func askingAtStartup(sessions []api.ClaudeSession, starting []api.ClaudeSession) {
	asking := map[string]api.ClaudeSession{}
	for _, s := range starting {
		if startupPane(s) != "" {
			asking[s.ID] = s
		}
	}
	for i := range sessions {
		s := &sessions[i]
		question, ok := asking[s.ID]
		if !ok || s.Running {
			continue
		}
		s.Archived = false
		s.Running, s.Working, s.Waiting, s.Starting = true, false, true, true
		s.WaitingFor, s.Tmux = question.WaitingFor, startupPane(question)
	}
}

func keepStartingBusy(sessions, starting []api.ClaudeSession, now time.Time) {
	launched := map[string]bool{}
	for _, s := range starting {
		if s.FirstPrompt != "" && now.Sub(s.StartedAt) <= sessionStartingMaxAge {
			launched[s.ID] = true
		}
	}
	for i := range sessions {
		s := &sessions[i]
		if launched[s.ID] && !s.Waiting && !s.Archived && s.LastMessage == "" {
			s.Running, s.Working = true, true
		}
	}
}

func keepLaunchDetails(sessions, starting []api.ClaudeSession) {
	launched := map[string]api.ClaudeSession{}
	for _, s := range starting {
		launched[s.ID] = s
	}
	for i := range sessions {
		launch, ok := launched[sessions[i].ID]
		if ok && !launch.StartedAt.IsZero() && launch.StartedAt.Before(sessions[i].StartedAt) {
			sessions[i].StartedAt = launch.StartedAt
		}
		if sessions[i].Model == "" {
			sessions[i].Model = launched[sessions[i].ID].Model
		}
		if sessions[i].FirstPrompt == "" {
			sessions[i].FirstPrompt = launched[sessions[i].ID].FirstPrompt
		}
	}
}

func untouchedSessions(ids []string, live map[string]liveSession, listed []api.ClaudeSession, sb api.Sandbox) []api.ClaudeSession {
	known := map[string]bool{}
	for _, s := range listed {
		known[s.ID] = true
	}
	var out []api.ClaudeSession
	for _, id := range ids {
		ls, ok := live[id]
		if !ok || known[id] || !sessionIDPattern.MatchString(id) {
			continue
		}
		known[id] = true
		started := time.UnixMilli(ls.StartedAt).UTC()
		out = append(out, api.ClaudeSession{ID: id, SandboxID: sb.ID, SandboxName: sb.Name, Cwd: ls.Cwd, StartedAt: started, UpdatedAt: started})
	}
	return out
}

func unlistedStarting(starting, listed []api.ClaudeSession, sb api.Sandbox, now time.Time) []api.ClaudeSession {
	known := map[string]bool{}
	for _, s := range listed {
		known[s.ID] = true
	}
	var pending []api.ClaudeSession
	for _, s := range starting {
		pane := startupPane(s)
		asking := pane != ""
		if known[s.ID] || !asking && now.Sub(s.StartedAt) > sessionStartingMaxAge {
			continue
		}
		known[s.ID] = true
		s.SandboxID, s.SandboxName = sb.ID, sb.Name
		s.Running, s.Working, s.Starting = true, !asking, true
		s.Waiting, s.Tmux = asking, pane
		if !asking {
			s.WaitingFor = ""
		}
		pending = append(pending, s)
	}
	return pending
}

func parseSessionRecord(header, body string) (api.ClaudeSession, bool) {
	fields := strings.SplitN(header, " ", 3)
	if len(fields) != 3 {
		return api.ClaudeSession{}, false
	}
	size, _ := strconv.ParseInt(fields[0], 10, 64)
	mtime, _ := strconv.ParseInt(fields[1], 10, 64)
	path := fields[2]
	slash := strings.LastIndex(path, "/")
	id := strings.TrimSuffix(path[slash+1:], ".jsonl")
	if !sessionIDPattern.MatchString(id) {
		return api.ClaudeSession{}, false
	}
	s := api.ClaudeSession{ID: id, Size: size}
	customTitle := ""
	var lastMessageAt time.Time
	noteMessage := func(at time.Time) {
		if at.After(lastMessageAt) {
			lastMessageAt = at.UTC()
		}
	}
	for _, raw := range strings.Split(body, "\n") {
		var line transcriptLine
		if raw == "" || json.Unmarshal([]byte(raw), &line) != nil {
			continue
		}
		switch line.Type {
		case "user":
			if s.StartedAt.IsZero() && !line.Timestamp.IsZero() {
				s.StartedAt = line.Timestamp.UTC()
			}
			if s.Cwd == "" {
				s.Cwd = line.Cwd
				s.ParentID = scratchpadOwner(line.Cwd, id)
			}
			if line.IsSidechain || line.IsCompactSummary {
				continue
			}
			if line.IsMeta {
				if prompt := channelPrompt(line.Message.Content); prompt != "" && s.FirstPrompt == "" {
					s.FirstPrompt = preview(displayText(prompt))
				}
				continue
			}
			prompt := promptText(line.Message.Content)
			if prompt == "" || strings.HasPrefix(strings.TrimSpace(prompt), "[Request interrupted") {
				continue
			}
			noteMessage(line.Timestamp)
			if s.FirstPrompt == "" {
				s.FirstPrompt = preview(displayText(prompt))
			}
		case "ai-title":
			if customTitle == "" && !planSlugTitle.MatchString(line.AITitle) {
				s.Title = line.AITitle
			}
		case "custom-title":
			if title := strings.TrimSpace(line.CustomTitle); title != "" {
				customTitle = title
				s.Title = title
			}
		case "last-prompt":
			s.LastPrompt = preview(displayText(line.LastPrompt))
		case "assistant":
			if line.IsSidechain {
				continue
			}
			if line.Cwd != "" {
				s.Cwd = line.Cwd
			}
			if line.Message.Model != "" && !strings.HasPrefix(line.Message.Model, "<") {
				s.Model = line.Message.Model
			}
			if text := assistantText(line.Message.Content); text != "" && !resumePlaceholder(line) {
				s.LastMessage = replyPreview(text)
				if !line.Timestamp.IsZero() {
					s.LastReplyAt = line.Timestamp.UTC()
				}
				noteMessage(line.Timestamp)
			}
		}
	}
	s.UpdatedAt = lastMessageAt
	if s.UpdatedAt.IsZero() {
		s.UpdatedAt = time.Unix(mtime, 0).UTC()
	}
	if s.StartedAt.IsZero() {
		s.StartedAt = s.UpdatedAt
	}
	return s, true
}

func channelPrompt(content json.RawMessage) string {
	var text string
	if json.Unmarshal(content, &text) != nil {
		return ""
	}
	body, _, ok := channelMessage(text)
	if !ok {
		return ""
	}
	return strings.TrimSpace(body)
}

func promptText(content json.RawMessage) string {
	var text string
	if json.Unmarshal(content, &text) == nil {
		text = unwrapPastedContent(text)
		if strings.HasPrefix(strings.TrimSpace(text), "<") {
			return commandName(text)
		}
		return text
	}
	var blocks []contentBlock
	json.Unmarshal(content, &blocks)
	for _, b := range blocks {
		if b.Type != "text" {
			continue
		}
		if text := unwrapPastedContent(b.Text); !strings.HasPrefix(strings.TrimSpace(text), "<") {
			return text
		}
	}
	return ""
}

var pastedContentPattern = regexp.MustCompile(`(?s)<pasted_content(?:\s[^>]*)?>\n?(.*?)\n?</pasted_content(?:\s[^>]*)?>`)

func unwrapPastedContent(text string) string {
	if !strings.Contains(text, "<pasted_content") {
		return text
	}
	return strings.TrimSpace(pastedContentPattern.ReplaceAllString(text, "$1"))
}

func assistantText(content json.RawMessage) string {
	var blocks []contentBlock
	json.Unmarshal(content, &blocks)
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n\n")
}

var commandNamePattern = regexp.MustCompile(`<command-name>([^<]*)</command-name>`)
var commandArgsPattern = regexp.MustCompile(`(?s)<command-args>(.*?)</command-args>`)
var localCommandOutputPattern = regexp.MustCompile(`(?s)^<local-command-std(?:out|err)>(.*)</local-command-std(?:out|err)>$`)
var terminalEscapePattern = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

func commandName(text string) string {
	m := commandNamePattern.FindStringSubmatch(text)
	if m == nil {
		return ""
	}
	name := strings.TrimSpace(m[1])
	if a := commandArgsPattern.FindStringSubmatch(text); a != nil && strings.TrimSpace(a[1]) != "" {
		name += " " + strings.TrimSpace(a[1])
	}
	return name
}

func preview(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	return clip(text, sessionPreviewLength)
}

func replyPreview(text string) string {
	var lines []string
	for line := range strings.Lines(text) {
		if line = strings.Join(strings.Fields(line), " "); line != "" {
			lines = append(lines, line)
		}
	}
	return clip(strings.Join(lines, "\n"), sessionPreviewLength)
}

func clip(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8Start(text[cut]) {
		cut--
	}
	return text[:cut] + "…"
}

func utf8Start(b byte) bool {
	return b&0xC0 != 0x80
}

func limitText(text string, limit int) (string, bool) {
	if len(text) <= limit {
		return text, false
	}
	return clip(text, limit), true
}

func transcriptEvents(raw []byte) []api.SessionEvent {
	var line transcriptLine
	if json.Unmarshal(raw, &line) != nil {
		return nil
	}
	return lineEvents(line)
}

func lineEvents(line transcriptLine) []api.SessionEvent {
	if line.IsSidechain {
		return nil
	}
	if line.Type == "queue-operation" {
		return queueEvents(line)
	}
	base := line.UUID
	if base == "" {
		return nil
	}
	at := line.Timestamp.UTC()
	var events []api.SessionEvent
	add := func(e api.SessionEvent) {
		e.ID = base + ":" + strconv.Itoa(len(events))
		e.Time = at
		if e.Kind == api.SessionUser {
			e.PromptID = line.PromptID
		}
		events = append(events, e)
	}
	imageCount := 0
	nextImage := func(b contentBlock) (api.SessionImage, bool) {
		image, ok := blockImage(b, base, imageCount)
		if ok {
			imageCount++
		}
		return image, ok
	}
	switch line.Type {
	case "attachment":
		if line.Attachment.Type == "queued_command" && line.Attachment.Origin.Kind == "peer" {
			var prompt string
			if json.Unmarshal(line.Attachment.Prompt, &prompt) == nil {
				if e, ok := peerMessageEvent(prompt); ok {
					add(e)
				}
			}
			return events
		}
		if line.Attachment.Type != "queued_command" || line.Attachment.CommandMode != "prompt" || (line.Attachment.Origin.Kind != "" && line.Attachment.Origin.Kind != "human") {
			return nil
		}
		var prompt string
		if json.Unmarshal(line.Attachment.Prompt, &prompt) == nil {
			if e, ok := userTextEvent(prompt); ok {
				add(e)
			}
		}
	case "system":
		switch line.Subtype {
		case "compact_boundary":
			add(api.SessionEvent{Kind: api.SessionNotice, Text: "Context compacted"})
		case "turn_duration", "stop_hook_summary":
			add(api.SessionEvent{Kind: api.SessionTurnEnded})
		case "local_command":
			if e, ok := localCommandEvent(line.Content); ok {
				add(e)
			}
		}
	case "user":
		if line.IsMeta {
			var text string
			if json.Unmarshal(line.Message.Content, &text) == nil {
				if e, ok := channelEvent(text); ok {
					add(e)
				} else if e, ok := peerMessageEvent(text); ok {
					add(e)
				}
			}
			return events
		}
		if line.IsCompactSummary {
			return nil
		}
		var text string
		if json.Unmarshal(line.Message.Content, &text) == nil {
			if e, ok := peerMessageEvent(text); ok {
				add(e)
			} else if e, ok := userTextEvent(text); ok {
				add(e)
			}
			return events
		}
		var blocks []contentBlock
		json.Unmarshal(line.Message.Content, &blocks)
		for _, b := range blocks {
			switch b.Type {
			case "text":
				if e, ok := userTextEvent(b.Text); ok {
					add(e)
				}
			case "image":
				if image, ok := nextImage(b); ok {
					add(api.SessionEvent{Kind: api.SessionUser, Images: []api.SessionImage{image}})
				} else {
					add(api.SessionEvent{Kind: api.SessionUser, Text: "[image]"})
				}
			case "tool_result":
				out, truncated := limitText(toolResultText(b.Content), sessionToolLimit)
				add(api.SessionEvent{Kind: api.SessionToolResult, Text: out, ToolUseID: b.ToolUseID, IsError: b.IsError, Truncated: truncated, Images: toolResultImages(b.Content, nextImage)})
			}
		}
	case "assistant":
		if resumePlaceholder(line) {
			return nil
		}
		var blocks []contentBlock
		json.Unmarshal(line.Message.Content, &blocks)
		for _, b := range blocks {
			switch b.Type {
			case "text":
				if strings.TrimSpace(b.Text) == "" {
					continue
				}
				text, truncated := limitText(b.Text, sessionTextLimit)
				add(api.SessionEvent{Kind: api.SessionAssistant, Text: text, Truncated: truncated})
			case "tool_use":
				input, truncated := limitText(string(b.Input), sessionInputLimit)
				add(api.SessionEvent{Kind: api.SessionToolUse, Tool: b.Name, Input: input, ToolUseID: b.ID, Truncated: truncated})
			}
		}
		if len(events) > 0 && (line.Message.StopReason == "end_turn" || line.Message.StopReason == "stop_sequence") {
			add(api.SessionEvent{Kind: api.SessionTurnEnded})
		}
	}
	return events
}

const resumePlaceholderText = "No response requested."

func resumePlaceholder(line transcriptLine) bool {
	return line.Message.Model == "<synthetic>" && strings.TrimSpace(assistantText(line.Message.Content)) == resumePlaceholderText
}

func queueEvents(line transcriptLine) []api.SessionEvent {
	kinds := map[string]api.SessionEventKind{
		"enqueue": api.SessionQueued,
		"dequeue": api.SessionDequeued,
		"remove":  api.SessionUnqueued,
	}
	kind, ok := kinds[line.Operation]
	if !ok {
		return nil
	}
	var text string
	json.Unmarshal(line.Content, &text)
	at := line.Timestamp.UTC()
	id := "q:" + strconv.FormatInt(at.UnixNano(), 10) + ":" + line.Operation + contentMark(text)
	if peer, ok := peerMessageEvent(text); ok {
		return []api.SessionEvent{{ID: id, Time: at, Kind: kind, From: peer.From, Reason: line.Reason}}
	}
	if _, from, ok := channelMessage(text); ok {
		return []api.SessionEvent{{ID: id, Time: at, Kind: kind, From: &from, Reason: line.Reason}}
	}
	text = unwrapPastedContent(text)
	if strings.HasPrefix(strings.TrimSpace(text), "<") {
		text = ""
	}
	text, _ = limitText(text, sessionTextLimit)
	return []api.SessionEvent{{ID: id, Time: at, Kind: kind, Text: text, Reason: line.Reason}}
}

func contentMark(text string) string {
	if text == "" {
		return ""
	}
	h := fnv.New32a()
	h.Write([]byte(text))
	return ":" + strconv.FormatUint(uint64(h.Sum32()), 36)
}

func localCommandEvent(content json.RawMessage) (api.SessionEvent, bool) {
	var text string
	if json.Unmarshal(content, &text) != nil {
		return api.SessionEvent{}, false
	}
	trimmed := strings.TrimSpace(text)
	if strings.HasPrefix(trimmed, "<command-name>") {
		return api.SessionEvent{Kind: api.SessionUser, Text: commandName(trimmed), Command: true}, true
	}
	return localCommandOutput(trimmed)
}

func localCommandOutput(trimmed string) (api.SessionEvent, bool) {
	if m := localCommandOutputPattern.FindStringSubmatch(trimmed); m != nil {
		if output := strings.TrimSpace(terminalEscapePattern.ReplaceAllString(m[1], "")); output != "" {
			return api.SessionEvent{Kind: api.SessionNotice, Text: preview(output)}, true
		}
	}
	return api.SessionEvent{}, false
}

func userTextEvent(text string) (api.SessionEvent, bool) {
	text = unwrapPastedContent(text)
	trimmed := strings.TrimSpace(text)
	switch {
	case trimmed == "":
		return api.SessionEvent{}, false
	case strings.HasPrefix(trimmed, "[Request interrupted"):
		return api.SessionEvent{Kind: api.SessionNotice, Text: "Interrupted"}, true
	case strings.HasPrefix(trimmed, "<task-notification"):
		return api.SessionEvent{Kind: api.SessionNotice, Text: "Background task finished"}, true
	case strings.HasPrefix(trimmed, "<command-name>"):
		return api.SessionEvent{Kind: api.SessionUser, Text: commandName(trimmed), Command: true}, true
	case strings.HasPrefix(trimmed, "<local-command-std"):
		return localCommandOutput(trimmed)
	case strings.HasPrefix(trimmed, "<"):
		return api.SessionEvent{}, false
	}
	if shown := displayText(trimmed); shown != trimmed {
		out, truncated := limitText(shown, sessionTextLimit)
		return api.SessionEvent{Kind: api.SessionUser, Text: out, Truncated: truncated, From: &api.MessageFrom{Kind: string(api.KindRoutine)}}, true
	}
	out, truncated := limitText(text, sessionTextLimit)
	return api.SessionEvent{Kind: api.SessionUser, Text: out, Truncated: truncated}, true
}

func blockImage(b contentBlock, uuid string, ordinal int) (api.SessionImage, bool) {
	if b.Source.Type != "base64" || b.Source.Data == "" || !strings.HasPrefix(b.Source.MediaType, "image/") {
		return api.SessionImage{}, false
	}
	image := api.SessionImage{MediaType: b.Source.MediaType, Ref: uuid + ":" + strconv.Itoa(ordinal), Size: len(b.Source.Data) / 4 * 3}
	if len(b.Source.Data) <= sessionImageLimit {
		image.Data = b.Source.Data
	}
	return image, true
}

func imagesByReference(events []api.SessionEvent) []api.SessionEvent {
	for i, e := range events {
		if len(e.Images) == 0 {
			continue
		}
		images := make([]api.SessionImage, len(e.Images))
		for j, image := range e.Images {
			if image.Data != "" {
				image.Data = ""
				image.Preview = true
			}
			images[j] = image
		}
		events[i].Images = images
	}
	return events
}

func toolResultImages(content json.RawMessage, next func(contentBlock) (api.SessionImage, bool)) []api.SessionImage {
	var blocks []contentBlock
	if json.Unmarshal(content, &blocks) != nil {
		return nil
	}
	var images []api.SessionImage
	for _, b := range blocks {
		if b.Type != "image" {
			continue
		}
		if image, ok := next(b); ok {
			images = append(images, image)
		}
	}
	return images
}

func toolResultText(content json.RawMessage) string {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return text
	}
	var blocks []contentBlock
	json.Unmarshal(content, &blocks)
	var parts []string
	for _, b := range blocks {
		switch b.Type {
		case "text":
			parts = append(parts, b.Text)
		case "image":
			parts = append(parts, "[image]")
		}
	}
	return strings.Join(parts, "\n")
}

func (s *Server) runInSandbox(ctx context.Context, sandboxID, script string, stdout io.Writer) (int, error) {
	conn, err := s.hub.DialSandbox(ctx, sandboxID)
	if err != nil {
		return -1, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { abandon(conn) })
	defer stop()
	var stderr limitedBuffer
	stderr.limit = 64 << 10
	code, err := agentproto.RunExec(conn, agentproto.Exec{Shell: script}, agentproto.ExecIO{Stdout: stdout, Stderr: &stderr})
	if err == nil && code != 0 {
		err = fmt.Errorf("exit %d: %s", code, strings.TrimSpace(stderr.String()))
	}
	return code, err
}

func (s *Server) sandboxOutput(ctx context.Context, sandboxID, script string, limit int) (string, error) {
	var out limitedBuffer
	out.limit = limit
	_, err := s.runInSandbox(ctx, sandboxID, script, &out)
	return out.String(), err
}

func (s *Server) sandboxSessions(ctx context.Context, sb api.Sandbox) ([]api.ClaudeSession, error) {
	ctx, cancel := context.WithTimeout(ctx, sessionListTimeout)
	defer cancel()
	out, err := s.sandboxOutput(ctx, sb.ID, sessionListScript, 16<<20)
	if err != nil {
		return nil, err
	}
	sessions := parseSessionListing(out, sb)
	s.rememberInferredParents(ctx, sessions)
	return sessions, nil
}

func sortSessions(sessions []api.ClaudeSession) {
	sort.SliceStable(sessions, func(i, j int) bool {
		return sessions[i].UpdatedAt.After(sessions[j].UpdatedAt)
	})
}

func (s *Server) handleListAllSessions(w http.ResponseWriter, r *http.Request) {
	all, unlisted, err := fromRunningSandboxes(r.Context(), s, requestedScope(r), "list claude sessions", s.cachedSandboxSessions)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	elsewhere, err := s.guestSessionsElsewhere(r.Context(), requestedScope(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	all = append(all, elsewhere...)
	if unlisted > 0 && time.Since(s.started) < reconnectGrace {
		writeError(w, http.StatusServiceUnavailable, "sandboxes are reconnecting after an ent update; try again in a few seconds")
		return
	}
	s.applyReads(r.Context(), all)
	s.annotateSessions(r.Context(), all)
	s.applyParents(r.Context(), all)
	sortSessions(all)
	writeRevalidatedJSON(w, r, all)
}

func fromRunningSandboxes[T any](ctx context.Context, s *Server, scope sandboxScope, what string, list func(context.Context, api.Sandbox) ([]T, error)) ([]T, int, error) {
	recs, err := s.scopedSandboxes(ctx, scope)
	if err != nil {
		return nil, 0, err
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	all := []T{}
	unlisted := 0
	for _, rec := range recs {
		if rec.State != api.SandboxRunning {
			continue
		}
		wg.Add(1)
		go func(sb api.Sandbox) {
			defer wg.Done()
			found, err := list(ctx, sb)
			if err != nil {
				s.log.Debug(what, "sandbox", sb.Name, "err", err)
				if !s.mayStillReconnect(ctx, sb.NodeID) {
					return
				}
				mu.Lock()
				unlisted++
				mu.Unlock()
				return
			}
			mu.Lock()
			all = append(all, found...)
			mu.Unlock()
		}(rec.Sandbox)
	}
	wg.Wait()
	return all, unlisted, nil
}

func (s *Server) handleListSandboxSessions(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	if rec.State != api.SandboxRunning {
		sessions := []api.ClaudeSession{}
		if r.URL.Query().Get("known") != "" {
			sessions = s.knownSessions(r.Context(), rec.Sandbox)
		}
		writeJSON(w, http.StatusOK, sessions)
		return
	}
	if r.URL.Query().Get("fresh") != "" {
		s.sessionsChanged(rec.ID)
	}
	sessions, err := s.cachedSandboxSessions(r.Context(), rec.Sandbox)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if sessions == nil {
		sessions = []api.ClaudeSession{}
	}
	s.applyReads(r.Context(), sessions)
	s.annotateSessions(r.Context(), sessions)
	s.applyParents(r.Context(), sessions)
	sortSessions(sessions)
	writeRevalidatedJSON(w, r, sessions)
}

func (s *Server) sessionTarget(w http.ResponseWriter, r *http.Request) (store.SandboxRecord, string, bool) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return rec, "", false
	}
	sid := r.PathValue("sid")
	if !sessionIDPattern.MatchString(sid) {
		writeError(w, http.StatusBadRequest, "invalid session id")
		return rec, "", false
	}
	if !requireRunning(w, rec.Sandbox) {
		return rec, "", false
	}
	return rec, sid, true
}

func sessionStreamScript(sid string, tail int) string {
	return fmt.Sprintf(`transcript() { ls -- "$HOME"/.claude/projects/*/%[1]s.jsonl 2>/dev/null | head -n 1; }
live() {
  for p in $(grep -l '"sessionId":"%[1]s"' -- "$HOME"/.claude/sessions/*.json 2>/dev/null); do
    [ -d "/proc/$(basename "$p" .json)" ] && return 0
  done
  return 1
}
starting() { [ -e "$HOME/.cache/ent/sessions/%[1]s.starting" ] && tmux has-session -t "=ent-%[3]s" 2>/dev/null; }
for attempt in $(seq 1 120); do
  f=$(transcript)
  [ -n "$f" ] && break
  [ -e "$HOME/.cache/ent/sessions/%[1]s.starting" ] || break
  sleep 0.5
done
if [ -z "$f" ] && { live || starting; }; then
  echo '`+sessionBacklogEnd+`'
  until f=$(transcript) && [ -n "$f" ]; do
    live || starting || { echo "session not found" >&2; exit 3; }
    sleep 1
  done
  exec tail -c +1 -F -- "$f"
fi
[ -n "$f" ] || { echo "session not found" >&2; exit 3; }
size=$(stat -c %%s -- "$f")
lines='"type":"(user|assistant|system|queue-operation)"|"type":"queued_command"'
if [ "$(head -c "$size" -- "$f" | grep -cE "$lines")" -gt %[2]d ]; then echo '`+sessionBacklogEarlier+`'; fi
head -c "$size" -- "$f" | grep -E "$lines" | tail -n %[2]d
echo '`+sessionBacklogEnd+`'
exec tail -c +$((size + 1)) -F -- "$f"`, sid, tail, sid[:8])
}

const (
	sessionBacklogEnd     = "ent:backlog-end"
	sessionBacklogEarlier = "ent:backlog-earlier"
)

func (s *Server) handleSessionEvents(w http.ResponseWriter, r *http.Request) {
	rec, sid, ok := s.sessionTarget(w, r)
	if !ok {
		return
	}
	s.streamSessionEvents(w, r, rec.ID, sid)
}

func (s *Server) streamSessionEvents(w http.ResponseWriter, r *http.Request, sandboxID, sid string) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	tail := sessionDefaultTail
	if v, err := strconv.Atoi(r.URL.Query().Get("tail")); err == nil && v >= 0 {
		tail = min(v, sessionMaxTail)
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	pr, pw := io.Pipe()
	execErr := make(chan error, 1)
	go func() {
		_, err := s.runInSandbox(ctx, sandboxID, sessionStreamScript(sid, tail), pw)
		pw.CloseWithError(io.EOF)
		execErr <- err
	}()
	lines := make(chan []byte, 256)
	go func() {
		defer close(lines)
		reader := bufio.NewReaderSize(pr, 1<<20)
		for {
			line, err := readLongLine(reader)
			if line != nil {
				select {
				case lines <- line:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()
	keepWarm := time.NewTicker(sessionStreamKeepWarm)
	defer keepWarm.Stop()
	branches := newBranchTracker()
	peers := &peerNames{store: s.store, sandboxID: sandboxID}
	backlog := true
	for {
		select {
		case <-ctx.Done():
			return
		case <-keepWarm.C:
			fmt.Fprint(w, "event: ping\ndata: {}\n\n")
			flusher.Flush()
		case line, open := <-lines:
			if !open {
				err := <-execErr
				if err != nil && ctx.Err() == nil {
					msg, _ := json.Marshal(map[string]string{"error": err.Error()})
					fmt.Fprintf(w, "event: error\ndata: %s\n\n", msg)
					flusher.Flush()
				}
				return
			}
			if string(bytes.TrimSpace(line)) == sessionBacklogEarlier {
				fmt.Fprint(w, "event: earlier\ndata: {}\n\n")
				continue
			}
			if string(bytes.TrimSpace(line)) == sessionBacklogEnd {
				backlog = false
				fmt.Fprint(w, "event: ready\ndata: {}\n\n")
				flusher.Flush()
				continue
			}
			var parsed transcriptLine
			if json.Unmarshal(line, &parsed) != nil {
				continue
			}
			events := lineEvents(parsed)
			if backlog {
				events = imagesByReference(events)
			}
			if removed := branches.observe(parsed, events); len(removed) > 0 {
				b, _ := json.Marshal(api.SessionEvent{ID: "rewound:" + parsed.UUID, Time: parsed.Timestamp.UTC(), Kind: api.SessionRewound, Removed: removed})
				fmt.Fprintf(w, "data: %s\n\n", b)
			}
			for _, e := range events {
				if e.From != nil && e.From.PeerPID > 0 {
					peers.name(ctx, e.From)
				}
				b, _ := json.Marshal(e)
				fmt.Fprintf(w, "data: %s\n\n", b)
			}
			if len(lines) == 0 {
				flusher.Flush()
			}
		}
	}
}

func readLongLine(r *bufio.Reader) ([]byte, error) {
	var buf []byte
	tooLong := false
	for {
		chunk, isPrefix, err := r.ReadLine()
		if len(buf)+len(chunk) > sessionMaxLineBytes {
			tooLong = true
			buf = nil
		}
		if !tooLong {
			buf = append(buf, chunk...)
		}
		if err != nil {
			if len(buf) > 0 {
				return buf, nil
			}
			return nil, err
		}
		if !isPrefix {
			if tooLong {
				return []byte{}, nil
			}
			return bytes.Clone(buf), nil
		}
	}
}

var tmuxPanePattern = regexp.MustCompile(`^[A-Za-z0-9_.:@%$-]+$`)

func (s *Server) handleSessionInput(w http.ResponseWriter, r *http.Request) {
	rec, sid, ok := s.sessionTarget(w, r)
	if !ok {
		return
	}
	var in api.SessionInput
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(in.Text) == "" {
		writeError(w, http.StatusBadRequest, "text is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), sessionInputTimeout)
	defer cancel()
	ls, running, err := s.findLiveSession(ctx, rec.ID, sid)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if !running {
		s.resumeSession(ctx, w, rec.ID, sid, in.Text)
		return
	}
	pane := tmuxPane(ls.Tmux)
	if pane == "" {
		writeError(w, http.StatusConflict, notInTmux)
		return
	}
	if in.Expect != nil && !s.promptOnScreen(ctx, w, rec.ID, pane, *in.Expect) {
		return
	}
	script := tmuxPasteScript(pane, in.Text)
	if draft, _ := s.paneDraft(ctx, rec.ID, pane); draft != "" {
		script = tmuxKeysScript(pane, clearDraftKeys(draft)) + script
	}
	s.sendToPane(ctx, w, rec.ID, script)
}

func clearDraftKeys(draft string) []string {
	if draft == "" {
		return nil
	}
	lines := strings.Count(draft, "\n")
	var keys []string
	for range lines {
		keys = append(keys, "Down")
	}
	keys = append(keys, "C-e", "C-u")
	for range lines {
		keys = append(keys, "BSpace", "C-u")
	}
	if tuipane.InShellMode(draft) {
		keys = append(keys, "BSpace")
	}
	return keys
}

func (s *Server) sendToPane(ctx context.Context, w http.ResponseWriter, sandboxID, script string) {
	if _, err := s.runInSandbox(ctx, sandboxID, script, io.Discard); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

const notInTmux = "this session isn't running inside tmux, so ent can't type into it"

func (s *Server) findLiveSession(ctx context.Context, sandboxID, sid string) (liveSession, bool, error) {
	var out limitedBuffer
	out.limit = 1 << 20
	code, err := s.runInSandbox(ctx, sandboxID, findLiveSessionScript(sid), &out)
	if code == 4 {
		return liveSession{}, false, nil
	}
	if err != nil {
		return liveSession{}, false, err
	}
	var ls liveSession
	json.Unmarshal(bytes.TrimSpace(out.Bytes()), &ls)
	return ls, true, nil
}

func (s *Server) livePane(ctx context.Context, w http.ResponseWriter, sandboxID, sid string) (string, bool) {
	ls, running, err := s.findLiveSession(ctx, sandboxID, sid)
	return writePaneOf(w, ls, running, err)
}

func writePaneOf(w http.ResponseWriter, ls liveSession, running bool, err error) (string, bool) {
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return "", false
	}
	if !running {
		writeError(w, http.StatusConflict, "this session isn't running")
		return "", false
	}
	pane := tmuxPane(ls.Tmux)
	if pane == "" {
		writeError(w, http.StatusConflict, notInTmux)
		return "", false
	}
	return pane, true
}

func (s *Server) answerPane(ctx context.Context, w http.ResponseWriter, sandboxID, sid string) (string, bool) {
	ls, running, err := s.findLiveSession(ctx, sandboxID, sid)
	if err == nil && !running {
		if pane, ok := s.startupQuestionPane(ctx, sandboxID, sid); ok {
			return pane, true
		}
	}
	return writePaneOf(w, ls, running, err)
}

func (s *Server) startupQuestionPane(ctx context.Context, sandboxID, sid string) (string, bool) {
	if !sessionIDPattern.MatchString(sid) {
		return "", false
	}
	out, err := s.sandboxOutput(ctx, sandboxID, startupQuestionPaneScript(sid), 1<<10)
	if err != nil {
		return "", false
	}
	pane := tmuxPane(strings.TrimSpace(out))
	return pane, pane != ""
}

func startupQuestionPaneScript(sid string) string {
	return fmt.Sprintf(`p="$HOME/.cache/ent/sessions/%[1]s.starting"
grep -q '"waiting":true' -- "$p" 2>/dev/null || exit 0
pane=$(grep -o '"tmux":"%%[0-9]*"' -- "$p" | cut -d'"' -f4)
[ -n "$pane" ] && [ "$(tmux display-message -p -t "$pane" '#{session_name}' 2>/dev/null)" = "ent-%[2]s" ] && printf '%%s\n' "$pane"
true`, sid, sid[:8])
}

var allowedKeys = map[string]bool{
	"Escape": true, "Enter": true, "Up": true, "Down": true, "Left": true, "Right": true,
	"Tab": true, "BTab": true, "Space": true, "BSpace": true,
}

func validKey(key string) bool {
	if allowedKeys[key] {
		return true
	}
	return len(key) == 1 && strings.Contains("0123456789yn", key)
}

func (s *Server) handleSessionKeys(w http.ResponseWriter, r *http.Request) {
	rec, sid, ok := s.sessionTarget(w, r)
	if !ok {
		return
	}
	var in api.SessionKeys
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(in.Keys) == 0 || len(in.Keys) > sessionMaxKeys {
		writeError(w, http.StatusBadRequest, "between 1 and 24 keys are required")
		return
	}
	for _, key := range in.Keys {
		if !validKey(key) {
			writeError(w, http.StatusBadRequest, "unsupported key "+strconv.Quote(key))
			return
		}
	}
	if s.keysACP(w, r, rec, sid, in.Keys) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), sessionInputTimeout)
	defer cancel()
	pane, ok := s.answerPane(ctx, w, rec.ID, sid)
	if !ok {
		return
	}
	if in.Expect != nil && !s.promptOnScreen(ctx, w, rec.ID, pane, *in.Expect) {
		return
	}
	s.sendToPane(ctx, w, rec.ID, tmuxKeysScript(pane, in.Keys))
}

func (s *Server) promptOnScreen(ctx context.Context, w http.ResponseWriter, sandboxID, pane string, expect api.PromptOnScreen) bool {
	screen, err := s.sandboxOutput(ctx, sandboxID, colourCaptureScript(pane), paneScreenLimit)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return false
	}
	if !promptStillShown(colourScreenPrompt(screen), expect) {
		writeError(w, http.StatusConflict, "that question is no longer on Claude's screen")
		return false
	}
	return true
}

func promptStillShown(prompt api.SessionPrompt, expect api.PromptOnScreen) bool {
	if prompt.Title != expect.Title || prompt.Question != expect.Question || len(prompt.Options) != len(expect.Options) {
		return false
	}
	for index, option := range prompt.Options {
		if option.Label != expect.Options[index] {
			return false
		}
	}
	return true
}

func tmuxKeysScript(pane string, keys []string) string {
	var script strings.Builder
	for i, key := range keys {
		if i > 0 {
			script.WriteString("sleep 0.15\n")
		}
		fmt.Fprintf(&script, "tmux send-keys -t '%s' %s\n", pane, key)
	}
	return script.String()
}

func findLiveSessionScript(sid string) string {
	return fmt.Sprintf(`for p in "$HOME"/.claude/sessions/*.json; do
  [ -f "$p" ] || continue
  pid=$(basename "$p" .json)
  [ -d "/proc/$pid" ] || continue
  grep -q '"sessionId":"%s"' -- "$p" && { tr -d '\n' < "$p"; echo; exit 0; }
done
exit 4`, sid)
}

func tmuxPane(target string) string {
	if target == "" {
		return ""
	}
	if i := strings.LastIndex(target, "%"); i >= 0 {
		target = target[i:]
	}
	if !tmuxPanePattern.MatchString(target) {
		return ""
	}
	return target
}

func tmuxPasteScript(pane, text string) string {
	return tmuxInsertScript(pane, text) + fmt.Sprintf(` &&
sleep 0.4 &&
tmux send-keys -t '%[1]s' Enter`, pane)
}

func tmuxInsertScript(pane, text string) string {
	encoded := base64.StdEncoding.EncodeToString([]byte(text))
	return fmt.Sprintf(`printf %%s '%[2]s' | base64 -d | tmux load-buffer -b '%[3]s' - &&
tmux paste-buffer -p -d -b '%[3]s' -t '%[1]s'`, pane, encoded, "ent-input-"+randomID(12))
}

var imageRefPattern = regexp.MustCompile(`^([0-9a-fA-F-]{8,64}):(\d{1,3})$`)

func sessionImageScript(sid, uuid, ordinal string) string {
	return fmt.Sprintf(`f=$(ls -- "$HOME"/.claude/projects/*/%[1]s.jsonl 2>/dev/null | head -n 1)
[ -n "$f" ] || exit 3
grep -F -m 1 '"uuid":"%[2]s"' -- "$f" | python3 -c '
import sys, json, base64
ordinal = %[3]s
raw = sys.stdin.readline()
if not raw:
    sys.exit(4)
images = []
def walk(content):
    if isinstance(content, list):
        for block in content:
            if not isinstance(block, dict):
                continue
            if block.get("type") == "image":
                images.append(block)
            elif block.get("type") == "tool_result":
                walk(block.get("content"))
walk(json.loads(raw).get("message", {}).get("content"))
if ordinal >= len(images):
    sys.exit(4)
source = images[ordinal]["source"]
sys.stdout.write(source.get("media_type", "image/png") + "\n")
sys.stdout.flush()
sys.stdout.buffer.write(base64.b64decode(source["data"]))
'`, sid, uuid, ordinal)
}

func (s *Server) handleSessionImage(w http.ResponseWriter, r *http.Request) {
	rec, sid, ok := s.sessionTarget(w, r)
	if !ok {
		return
	}
	s.serveSessionImage(w, r, rec.ID, sid)
}

func (s *Server) serveSessionImage(w http.ResponseWriter, r *http.Request, sandboxID, sid string) {
	match := imageRefPattern.FindStringSubmatch(r.PathValue("ref"))
	if match == nil {
		writeError(w, http.StatusBadRequest, "invalid image reference")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), sessionListTimeout)
	defer cancel()
	var out limitedBuffer
	out.limit = sessionImageFetchMax
	if _, err := s.runInSandbox(ctx, sandboxID, sessionImageScript(sid, match[1], match[2]), &out); err != nil {
		writeError(w, http.StatusNotFound, "image not found")
		return
	}
	mediaType, body, found := bytes.Cut(out.Bytes(), []byte("\n"))
	if !found || !strings.HasPrefix(string(mediaType), "image/") || strings.ContainsAny(string(mediaType), "; \r") {
		writeError(w, http.StatusNotFound, "image not found")
		return
	}
	w.Header().Set("Content-Type", string(mediaType))
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox; frame-ancestors 'none'")
	w.Write(body)
}

type branchTracker struct {
	order    []string
	position map[string]int
}

func newBranchTracker() *branchTracker {
	return &branchTracker{position: map[string]int{}}
}

func (b *branchTracker) observe(line transcriptLine, events []api.SessionEvent) []string {
	if line.UUID == "" || line.IsSidechain {
		return nil
	}
	var removed []string
	if startsBranch(line, events) {
		if at, seen := b.position[line.ParentUUID]; seen && at < len(b.order)-1 {
			removed = append(removed, b.order[at+1:]...)
			for _, id := range removed {
				delete(b.position, id)
			}
			b.order = b.order[:at+1]
		}
	}
	b.position[line.UUID] = len(b.order)
	b.order = append(b.order, line.UUID)
	return removed
}

func startsBranch(line transcriptLine, events []api.SessionEvent) bool {
	if line.ParentUUID == "" {
		return false
	}
	return (line.Type == "user" && typedPrompt(events)) || (line.Type == "system" && line.Subtype == "local_command")
}

func typedPrompt(events []api.SessionEvent) bool {
	for _, e := range events {
		if e.Kind == api.SessionUser {
			return true
		}
	}
	return false
}

func (s *Server) knownSessions(ctx context.Context, sb api.Sandbox) []api.ClaudeSession {
	records, err := s.store.SandboxSessions(ctx, sb.ID)
	if err != nil {
		return []api.ClaudeSession{}
	}
	sessions := make([]api.ClaudeSession, 0, len(records))
	for _, rec := range records {
		sessions = append(sessions, api.ClaudeSession{
			ID:          rec.ClaudeID,
			SandboxID:   sb.ID,
			SandboxName: sb.Name,
			Title:       rec.Title,
			Cwd:         rec.Cwd,
			StartedAt:   rec.CreatedAt,
			UpdatedAt:   rec.UpdatedAt,
		})
	}
	return sessions
}
