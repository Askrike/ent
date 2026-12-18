package claudelive

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/Askrike/ent/internal/tuipane"
)

const (
	StartupStuck      = "Claude has not started yet"
	startupPoll       = time.Second
	startupAskAfter   = 2 * time.Second
	startupStuckAfter = 90 * time.Second
	startupKeep       = 90 * time.Second
	startupPaneMisses = 3
)

type StartWatch struct {
	Env
	SessionID  string
	Pane       string
	Poll       time.Duration
	AskAfter   time.Duration
	StuckAfter time.Duration
	Keep       time.Duration
	Now        func() time.Time
	Sleep      func(time.Duration)
}

func NewStartWatch(sid, pane string) StartWatch {
	return StartWatch{
		Env: DefaultEnv(), SessionID: sid, Pane: pane,
		Poll: startupPoll, AskAfter: startupAskAfter, StuckAfter: startupStuckAfter, Keep: startupKeep,
		Now: time.Now, Sleep: time.Sleep,
	}
}

func (e Env) StartingFile(sid string) string {
	return filepath.Join(e.Home, ".cache", "ent", "sessions", sid+".starting")
}

func (w StartWatch) Run() {
	placeholder := w.StartingFile(w.SessionID)
	launch, _ := os.ReadFile(placeholder)
	began := w.Now()
	waiting := ""
	misses := 0
	for {
		if _, up := w.FindLive(w.SessionID); up {
			if waiting != "" {
				w.restore(placeholder, launch)
			}
			w.Sleep(began.Add(w.Keep).Sub(w.Now()))
			os.Remove(placeholder)
			return
		}
		if _, err := os.Stat(placeholder); err != nil {
			return
		}
		screen, err := w.Screen(w.Pane)
		if err != nil {
			if misses++; misses >= startupPaneMisses {
				os.Remove(placeholder)
				return
			}
			w.Sleep(w.Poll)
			continue
		}
		misses = 0
		now := w.startupState(screen, w.Now().Sub(began))
		if now != waiting {
			if now == "" {
				w.restore(placeholder, launch)
			} else {
				w.markWaiting(placeholder, launch, now)
			}
			waiting = now
		}
		w.Sleep(w.Poll)
	}
}

func (w StartWatch) startupState(screen string, waited time.Duration) string {
	if title, asks := tuipane.StartupQuestion(screen); asks && waited >= w.AskAfter {
		if title == "" {
			return StartupStuck
		}
		return title
	}
	if waited >= w.StuckAfter {
		return StartupStuck
	}
	return ""
}

func (w StartWatch) markWaiting(path string, launch []byte, waitingFor string) {
	fields := map[string]any{}
	if len(bytes.TrimSpace(launch)) > 0 {
		json.Unmarshal(launch, &fields)
	}
	fields["id"] = w.SessionID
	fields["running"] = true
	fields["working"] = false
	fields["waiting"] = true
	fields["waitingFor"] = waitingFor
	fields["tmux"] = w.Pane
	raw, err := json.Marshal(fields)
	if err != nil {
		return
	}
	writeReplacing(path, raw)
}

func (w StartWatch) restore(path string, launch []byte) {
	writeReplacing(path, launch)
}

func writeReplacing(path string, content []byte) {
	if _, err := os.Stat(path); err != nil {
		return
	}
	tmp := path + ".tmp"
	if os.WriteFile(tmp, content, 0o600) != nil {
		return
	}
	if os.Rename(tmp, path) != nil {
		os.Remove(tmp)
	}
}
