package claudelive

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Session struct {
	PID             int    `json:"pid"`
	SessionID       string `json:"sessionId"`
	Status          string `json:"status"`
	WaitingFor      string `json:"waitingFor"`
	Tmux            string `json:"tmux"`
	StatusUpdatedAt int64  `json:"statusUpdatedAt"`
	UpdatedAt       int64  `json:"updatedAt"`
}

func (s Session) StatusSince() time.Time {
	ms := s.StatusUpdatedAt
	if ms == 0 {
		ms = s.UpdatedAt
	}
	return time.UnixMilli(ms)
}

func (s Session) Pane() string {
	t := s.Tmux
	if i := strings.LastIndex(t, "%"); i >= 0 {
		t = t[i:]
	}
	if len(t) < 2 || t[0] != '%' {
		return ""
	}
	if _, err := strconv.Atoi(t[1:]); err != nil {
		return ""
	}
	return t
}

func (s Session) TmuxSession() string {
	name, _, found := strings.Cut(s.Tmux, ":")
	if !found || name == "" {
		return ""
	}
	return name
}

type Env struct {
	Home   string
	Proc   string
	Screen func(pane string) (string, error)
}

func DefaultEnv() Env {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = "/home/user"
	}
	return Env{Home: home, Proc: "/proc", Screen: capturePane}
}

func capturePane(pane string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), paneCaptureTimeout)
	defer cancel()
	return Tmux{}.Capture(ctx, pane)
}

func (e Env) sessionsDir() string {
	return filepath.Join(e.Home, ".claude", "sessions")
}

func (e Env) SessionFile(pid int) string {
	return filepath.Join(e.sessionsDir(), strconv.Itoa(pid)+".json")
}

func (e Env) Session(pid int) (Session, error) {
	var s Session
	b, err := os.ReadFile(e.SessionFile(pid))
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return s, err
	}
	if s.PID == 0 {
		s.PID = pid
	}
	return s, nil
}

func (e Env) Alive(pid int) bool {
	_, err := os.Stat(filepath.Join(e.Proc, strconv.Itoa(pid)))
	return err == nil
}

func (e Env) FindLive(claudeID string) (Session, bool) {
	if claudeID == "" {
		return Session{}, false
	}
	entries, err := os.ReadDir(e.sessionsDir())
	if err != nil {
		return Session{}, false
	}
	for _, ent := range entries {
		name, isJSON := strings.CutSuffix(ent.Name(), ".json")
		if !isJSON {
			continue
		}
		pid, err := strconv.Atoi(name)
		if err != nil || !e.Alive(pid) {
			continue
		}
		s, err := e.Session(pid)
		if err == nil && s.SessionID == claudeID {
			return s, true
		}
	}
	return Session{}, false
}

func (e Env) ParentPID(pid int) int {
	b, err := os.ReadFile(filepath.Join(e.Proc, strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return 0
	}
	fields := strings.Fields(s[i+1:])
	if len(fields) < 2 {
		return 0
	}
	ppid, _ := strconv.Atoi(fields[1])
	return ppid
}

func (e Env) command(pid int) string {
	b, _ := os.ReadFile(filepath.Join(e.Proc, strconv.Itoa(pid), "comm"))
	return strings.TrimSpace(string(b))
}

func (e Env) ClaudeAncestor(pid int) int {
	named := 0
	for range 32 {
		if pid <= 1 {
			break
		}
		if _, err := os.Stat(e.SessionFile(pid)); err == nil {
			return pid
		}
		if named == 0 && e.command(pid) == "claude" {
			named = pid
		}
		pid = e.ParentPID(pid)
	}
	return named
}

func (e Env) ClaudeIDOf(pid int) string {
	s, err := e.Session(pid)
	if err != nil {
		return ""
	}
	return s.SessionID
}

func (e Env) Transcript(claudeID string) string {
	if claudeID == "" || strings.ContainsAny(claudeID, "/*?[") {
		return ""
	}
	matches, _ := filepath.Glob(filepath.Join(e.Home, ".claude", "projects", "*", claudeID+".jsonl"))
	if len(matches) == 0 {
		return ""
	}
	return matches[0]
}

func (e Env) ChannelDir() string {
	return filepath.Join(e.Home, ".cache", "ent", "channels")
}

func (e Env) PasteMark(messageID string) string {
	if messageID == "" || strings.ContainsAny(messageID, "/\\.") {
		return ""
	}
	return filepath.Join(e.Home, ".cache", "ent", "pasted", messageID)
}

func (e Env) ChannelSocket(pid int) string {
	return filepath.Join(e.ChannelDir(), strconv.Itoa(pid)+".sock")
}

func (e Env) ListensToChannels(pid int) bool {
	b, err := os.ReadFile(filepath.Join(e.Proc, strconv.Itoa(pid), "cmdline"))
	if err != nil {
		return false
	}
	return slices.Contains(strings.Split(string(b), "\x00"), "--channels")
}
