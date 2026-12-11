package claudelive

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"time"
)

const turnTailBytes = 512 << 10

type turnRecord struct {
	Type        string    `json:"type"`
	Subtype     string    `json:"subtype"`
	Operation   string    `json:"operation"`
	IsSidechain bool      `json:"isSidechain"`
	Timestamp   time.Time `json:"timestamp"`
}

func (r turnRecord) startsOrContinuesTurn() bool {
	switch r.Type {
	case "user", "assistant", "progress", "attachment":
		return !r.IsSidechain
	case "queue-operation":
		return r.Operation == "enqueue"
	case "system":
		return r.Subtype == "scheduled_task_fire"
	}
	return false
}

func LastTurnEnd(tail []byte) (time.Time, bool) {
	lines := bytes.Split(tail, []byte{'\n'})
	for i := len(lines) - 1; i >= 0; i-- {
		var r turnRecord
		if json.Unmarshal(lines[i], &r) != nil {
			continue
		}
		if r.Type == "system" && r.Subtype == "turn_duration" && !r.IsSidechain {
			return r.Timestamp, true
		}
		if r.startsOrContinuesTurn() {
			return time.Time{}, false
		}
	}
	return time.Time{}, false
}

func LastTurnEndFile(path string) (time.Time, bool) {
	if path == "" {
		return time.Time{}, false
	}
	f, err := os.Open(path)
	if err != nil {
		return time.Time{}, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return time.Time{}, false
	}
	offset := max(info.Size()-turnTailBytes, 0)
	tail := make([]byte, info.Size()-offset)
	if _, err := f.ReadAt(tail, offset); err != nil && err != io.EOF {
		return time.Time{}, false
	}
	if offset > 0 {
		if cut := bytes.IndexByte(tail, '\n'); cut >= 0 {
			tail = tail[cut+1:]
		}
	}
	return LastTurnEnd(tail)
}

func (e Env) AtPrompt(s Session) Session {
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
