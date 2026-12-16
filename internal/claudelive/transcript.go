package claudelive

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"strings"
	"time"
)

type Found int

const (
	NotFound Found = iota
	FoundAbsorbed
	FoundDelivered
)

type Match struct {
	Found    Found
	PromptID string
}

type Wanted struct {
	MessageID     string
	PasteText     string
	Since         time.Time
	CommandPasted time.Time
}

const commandClockSlack = 2 * time.Second

var channelSources = []string{`<channel source="plugin:ent:ent"`, `<channel source="ent"`}

func isEntChannelTag(head string) bool {
	for _, prefix := range channelSources {
		if strings.HasPrefix(strings.TrimSpace(head), prefix) {
			return true
		}
	}
	return false
}

func ChannelTagMarker(msgID string) string {
	return `msg_id="` + msgID + `"`
}

type transcriptEntry struct {
	Type       string          `json:"type"`
	Subtype    string          `json:"subtype"`
	Content    json.RawMessage `json:"content"`
	PromptID   string          `json:"promptId"`
	Timestamp  time.Time       `json:"timestamp"`
	IsMeta     bool            `json:"isMeta"`
	Message    *entryMessage   `json:"message"`
	Attachment json.RawMessage `json:"attachment"`
}

type entryMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type queuedCommand struct {
	Type   string          `json:"type"`
	Prompt json.RawMessage `json:"prompt"`
}

func messageText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func (w Wanted) carriesTag(text string) bool {
	if w.MessageID == "" {
		return false
	}
	head, _, _ := strings.Cut(text, ">")
	return isEntChannelTag(head) && strings.Contains(head, ChannelTagMarker(w.MessageID))
}

var (
	commandName = regexp.MustCompile(`<command-name>([^<]*)</command-name>`)
	commandArgs = regexp.MustCompile(`(?s)<command-args>(.*?)</command-args>`)
	pastedBlock = regexp.MustCompile(`(?s)<pasted_content id="[^"]*">\n?(.*?)\n?</pasted_content id="[^"]*">`)
)

func typedForm(text string) string {
	text = pastedBlock.ReplaceAllString(text, "$1")
	name := commandName.FindStringSubmatch(text)
	if name == nil {
		return strings.TrimSpace(text)
	}
	typed := strings.TrimSpace(name[1])
	if args := commandArgs.FindStringSubmatch(text); args != nil && strings.TrimSpace(args[1]) != "" {
		typed += " " + strings.TrimSpace(args[1])
	}
	return typed
}

func (w Wanted) isPaste(text string, at time.Time) bool {
	want := strings.TrimSpace(w.PasteText)
	if want == "" || at.Before(w.Since) {
		return false
	}
	typed := typedForm(text)
	return typed == want || w.isAliasedCommand(typed, at)
}

func (w Wanted) isAliasedCommand(typed string, at time.Time) bool {
	if w.CommandPasted.IsZero() || !IsSlashCommand(w.PasteText) || !IsSlashCommand(typed) {
		return false
	}
	return !at.Before(w.CommandPasted.Add(-commandClockSlack))
}

var (
	userEntry         = []byte(`"type":"user"`)
	attachmentEntry   = []byte(`"type":"attachment"`)
	localCommandEntry = []byte(`"subtype":"local_command"`)
)

func (w Wanted) mentioned(line []byte) bool {
	if w.MessageID != "" && bytes.Contains(line, []byte(w.MessageID)) {
		return true
	}
	if strings.TrimSpace(w.PasteText) == "" {
		return false
	}
	return bytes.Contains(line, userEntry) || bytes.Contains(line, attachmentEntry) || bytes.Contains(line, localCommandEntry)
}

func ScanTranscript(r io.Reader, w Wanted) Match {
	var best Match
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if !w.mentioned(line) {
			continue
		}
		var e transcriptEntry
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		switch e.Type {
		case "user":
			if e.Message == nil || e.Message.Role != "user" {
				continue
			}
			text := messageText(e.Message.Content)
			if w.carriesTag(text) || (!e.IsMeta && w.isPaste(text, e.Timestamp)) {
				return Match{Found: FoundDelivered, PromptID: e.PromptID}
			}
		case "system":
			if e.Subtype == "local_command" && w.isPaste(messageText(e.Content), e.Timestamp) {
				return Match{Found: FoundDelivered, PromptID: e.PromptID}
			}
		case "attachment":
			var q queuedCommand
			if json.Unmarshal(e.Attachment, &q) != nil || q.Type != "queued_command" {
				continue
			}
			text := messageText(q.Prompt)
			if w.carriesTag(text) || w.isPaste(text, e.Timestamp) {
				best = Match{Found: FoundAbsorbed, PromptID: e.PromptID}
			}
		}
	}
	return best
}

func ScanTranscriptFile(path string, w Wanted) Match {
	if path == "" {
		return Match{}
	}
	f, err := os.Open(path)
	if err != nil {
		return Match{}
	}
	defer f.Close()
	return ScanTranscript(f, w)
}
