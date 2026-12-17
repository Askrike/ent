package acp

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"
	"time"
)

const (
	StatusStarting = "starting"
	StatusIdle     = "idle"
	StatusBusy     = "busy"
	StatusWaiting  = "waiting"
	StatusStopped  = "stopped"
	StatusFailed   = "failed"
)

type PermissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

type Permission struct {
	ToolCallID string             `json:"toolCallId,omitempty"`
	Title      string             `json:"title"`
	Detail     string             `json:"detail,omitempty"`
	Options    []PermissionOption `json:"options"`
}

type State struct {
	SessionID      string      `json:"sessionId"`
	PID            int         `json:"pid"`
	AdapterPID     int         `json:"adapterPid,omitempty"`
	Cwd            string      `json:"cwd,omitempty"`
	Status         string      `json:"status"`
	Permission     *Permission `json:"permission,omitempty"`
	Error          string      `json:"error,omitempty"`
	StopReason     string      `json:"stopReason,omitempty"`
	TurnMessageID  string      `json:"turnMessageId,omitempty"`
	TurnStartedAt  *time.Time  `json:"turnStartedAt,omitempty"`
	TurnFirstAt    *time.Time  `json:"turnFirstAt,omitempty"`
	TurnEndedAt    *time.Time  `json:"turnEndedAt,omitempty"`
	StartedAt      time.Time   `json:"startedAt"`
	ReadyAt        *time.Time  `json:"readyAt,omitempty"`
	UpdatedAt      time.Time   `json:"updatedAt"`
	AdapterVersion string      `json:"adapterVersion,omitempty"`
}

var sessionIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func ValidSessionID(id string) bool { return sessionIDPattern.MatchString(id) }

type Paths struct {
	Home string
}

func DefaultPaths() Paths {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = "/home/user"
	}
	return Paths{Home: home}
}

func (p Paths) Dir() string                    { return filepath.Join(p.Home, ".cache", "ent", "acp") }
func (p Paths) StateFile(sid string) string    { return filepath.Join(p.Dir(), sid+".json") }
func (p Paths) Socket(sid string) string       { return filepath.Join(p.Dir(), sid+".sock") }
func (p Paths) EngineMarker(sid string) string { return filepath.Join(p.Dir(), sid+".engine") }
func (p Paths) Log(name string) string         { return filepath.Join(p.Dir(), name+".log") }
func (p Paths) StartingFile(sid string) string {
	return filepath.Join(p.Home, ".cache", "ent", "sessions", sid+".starting")
}

func (p Paths) MarkEngine(sid string) error {
	if err := os.MkdirAll(p.Dir(), 0o700); err != nil {
		return err
	}
	return os.WriteFile(p.EngineMarker(sid), []byte("acp\n"), 0o600)
}

func (p Paths) UsesACP(sid string) bool {
	if !ValidSessionID(sid) {
		return false
	}
	_, err := os.Stat(p.EngineMarker(sid))
	return err == nil
}

func (p Paths) Forget(sid string) {
	os.Remove(p.EngineMarker(sid))
}

func (p Paths) ReadState(sid string) (State, error) {
	var st State
	if !ValidSessionID(sid) {
		return st, errors.New("invalid session id")
	}
	raw, err := os.ReadFile(p.StateFile(sid))
	if err != nil {
		return st, err
	}
	err = json.Unmarshal(raw, &st)
	return st, err
}

func (p Paths) writeState(st State) error {
	if err := os.MkdirAll(p.Dir(), 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(p.Dir(), ".state-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	tmp.Close()
	return os.Rename(tmp.Name(), p.StateFile(st.SessionID))
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	_, err := os.Stat(filepath.Join("/proc", strconv.Itoa(pid)))
	return err == nil
}

func (p Paths) Live(sid string) (State, bool) {
	st, err := p.ReadState(sid)
	if err != nil {
		return st, false
	}
	if st.Status == StatusStopped || st.Status == StatusFailed || !processAlive(st.PID) {
		return st, false
	}
	return st, true
}

func (p Paths) lock(name string, wait bool) (*os.File, bool) {
	if err := os.MkdirAll(p.Dir(), 0o700); err != nil {
		return nil, false
	}
	f, err := os.OpenFile(filepath.Join(p.Dir(), name+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false
	}
	how := syscall.LOCK_EX
	if !wait {
		how |= syscall.LOCK_NB
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		f.Close()
		return nil, false
	}
	return f, true
}

func (p Paths) runLock(sid string) (*os.File, bool) { return p.lock(sid+".run", false) }

func (p Paths) startLock(sid string) (*os.File, bool) { return p.lock(sid+".start", true) }
