package claudelive

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/tuipane"
)

const (
	turnTailBytes      = 512 << 10
	paneCaptureTimeout = 2 * time.Second
)

type turnRecord struct {
	Type        string    `json:"type"`
	Subtype     string    `json:"subtype"`
	Operation   string    `json:"operation"`
	IsSidechain bool      `json:"isSidechain"`
	IsMeta      bool      `json:"isMeta"`
	Timestamp   time.Time `json:"timestamp"`
	Message     *struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

const interruptedMarker = "[Request interrupted by user"

func (r turnRecord) endsTurn() bool {
	if r.IsSidechain {
		return false
	}
	switch r.Type {
	case "system":
		return r.Subtype == "turn_duration"
	case "user":
		return r.Message != nil && strings.HasPrefix(strings.TrimSpace(messageText(r.Message.Content)), interruptedMarker)
	}
	return false
}

func (r turnRecord) startsOrContinuesTurn() bool {
	switch r.Type {
	case "user", "assistant", "progress", "attachment":
		return !r.IsSidechain
	case "system":
		return r.Subtype == "scheduled_task_fire"
	}
	return false
}

func LastTurnEnd(tail []byte) (time.Time, bool) {
	lines := bytes.Split(tail, []byte{'\n'})
	takenFromQueue := 0
	for i := len(lines) - 1; i >= 0; i-- {
		var r turnRecord
		if json.Unmarshal(lines[i], &r) != nil {
			continue
		}
		if r.Type == "queue-operation" {
			switch {
			case r.Operation == "enqueue" && takenFromQueue == 0:
				return time.Time{}, false
			case r.Operation == "enqueue":
				takenFromQueue--
			case r.Operation == "dequeue" || r.Operation == "remove":
				takenFromQueue++
			}
			continue
		}
		if r.endsTurn() {
			return r.Timestamp, true
		}
		if r.startsOrContinuesTurn() {
			return time.Time{}, false
		}
	}
	return time.Time{}, false
}

const (
	promptStartsTurnWithin = time.Minute
	quietTurnEnds          = time.Minute
)

func PromptAwaitingTurn(tail []byte, now time.Time) bool {
	lines := bytes.Split(tail, []byte{'\n'})
	for i := len(lines) - 1; i >= 0; i-- {
		var r turnRecord
		if json.Unmarshal(lines[i], &r) != nil || r.IsSidechain {
			continue
		}
		switch {
		case r.endsTurn(), r.Type == "assistant":
			return false
		case r.Type != "user" || r.IsMeta || r.Message == nil:
			continue
		}
		text := strings.TrimSpace(messageText(r.Message.Content))
		if text == "" || strings.HasPrefix(text, "<local-command-") {
			return false
		}
		return now.Sub(r.Timestamp) < promptStartsTurnWithin
	}
	return false
}

func AnsweredAfter(tail []byte, since time.Time) (time.Time, bool) {
	lines := bytes.Split(tail, []byte{'\n'})
	for i := len(lines) - 1; i >= 0; i-- {
		var r turnRecord
		if json.Unmarshal(lines[i], &r) != nil || r.Timestamp.IsZero() {
			continue
		}
		if !r.Timestamp.After(since) {
			return time.Time{}, false
		}
		if r.Type == "user" && !r.IsSidechain && !r.IsMeta {
			return r.Timestamp, true
		}
	}
	return time.Time{}, false
}

func LastTurnEndFile(path string) (time.Time, bool) {
	tail, ok := transcriptTail(path)
	if !ok {
		return time.Time{}, false
	}
	return LastTurnEnd(tail)
}

func transcriptTail(path string) ([]byte, bool) {
	if path == "" {
		return nil, false
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, false
	}
	offset := max(info.Size()-turnTailBytes, 0)
	tail := make([]byte, info.Size()-offset)
	if _, err := f.ReadAt(tail, offset); err != nil && err != io.EOF {
		return nil, false
	}
	if offset > 0 {
		if cut := bytes.IndexByte(tail, '\n'); cut >= 0 {
			tail = tail[cut+1:]
		}
	}
	return tail, true
}

func (e Env) AtPrompt(s Session) Session {
	if s.Status == "shell" {
		s.Status = "idle"
		return s
	}
	if s.Status == "waiting" {
		return e.dialogClosed(e.answered(s))
	}
	if s.Status != "busy" {
		return s
	}
	ended, ok := LastTurnEndFile(e.Transcript(s.SessionID))
	if !ok || ended.Before(s.StatusSince()) {
		return s
	}
	s.Status = "idle"
	s.StatusUpdatedAt = ended.UnixMilli()
	return s
}

func (e Env) dialogClosed(s Session) Session {
	if s.Status != "waiting" || e.Screen == nil || s.Pane() == "" {
		return s
	}
	screen, err := e.Screen(s.Pane())
	if err != nil || !tuipane.AtInputBox(screen) {
		return s
	}
	s.Status = "idle"
	s.WaitingFor = ""
	return s
}

func (e Env) answered(s Session) Session {
	tail, ok := transcriptTail(e.Transcript(s.SessionID))
	if !ok {
		return s
	}
	at, ok := AnsweredAfter(tail, s.StatusSince())
	if !ok {
		return s
	}
	s.Status = "busy"
	s.WaitingFor = ""
	s.StatusUpdatedAt = at.UnixMilli()
	return s
}

func (e Env) SessionLine(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s Session
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	if seen := e.AtPrompt(s); seen.Status != s.Status {
		fields["status"], _ = json.Marshal(seen.Status)
		fields["statusUpdatedAt"], _ = json.Marshal(seen.StatusUpdatedAt)
		if seen.WaitingFor == "" {
			delete(fields, "waitingFor")
		}
	}
	return json.Marshal(fields)
}
