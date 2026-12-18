package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/claudelive"
)

const (
	AdapterPackage = "@agentclientprotocol/claude-agent-acp"
	AdapterVersion = "0.118.1"
	adapterBin     = "claude-agent-acp"
	installTimeout = 6 * time.Minute
	startingKeep   = 90 * time.Second
)

var (
	ErrFolderMissing = errors.New("folder does not exist")
	ErrRunning       = errors.New("this session is already running")
)

var droppedEnv = []string{"TMUX", "TMUX_PANE", "CLAUDECODE", "CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_SSE_PORT"}

func adapterEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		drop := false
		for _, d := range droppedEnv {
			if name == d {
				drop = true
			}
		}
		if !drop {
			env = append(env, kv)
		}
	}
	return env
}

const claudeEnvFileVar = "CLAUDE_ENV_FILE"

func (p Paths) ToolEnvFile() string { return filepath.Join(p.Dir(), "tool-env.sh") }

func (p Paths) subscriptionEnv(env []string, accountConnected bool) []string {
	if !accountConnected {
		return env
	}
	key, ownEnvFile := "", ""
	kept := env[:0:0]
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		switch name {
		case claudelive.APIKeyVar:
			key = value
		case claudeEnvFileVar:
			ownEnvFile = value
		default:
			kept = append(kept, kv)
		}
	}
	if strings.TrimSpace(key) == "" {
		return env
	}
	var script strings.Builder
	if ownEnvFile != "" {
		script.WriteString(". " + shellQuote(ownEnvFile) + "\n")
	}
	script.WriteString("export " + claudelive.APIKeyVar + "=" + shellQuote(key) + "\n")
	if os.MkdirAll(p.Dir(), 0o700) != nil || os.WriteFile(p.ToolEnvFile(), []byte(script.String()), 0o600) != nil {
		return env
	}
	os.Chmod(p.ToolEnvFile(), 0o600)
	return append(kept, claudeEnvFileVar+"="+p.ToolEnvFile())
}

func shellQuote(v string) string {
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

func (p Paths) adapterDir() string {
	return filepath.Join(p.Dir(), "adapter", AdapterVersion)
}

func (p Paths) AdapterPath() string {
	if path := os.Getenv("ENT_ACP_ADAPTER"); path != "" {
		return path
	}
	return filepath.Join(p.adapterDir(), "node_modules", ".bin", adapterBin)
}

func (p Paths) EnsureAdapter() (string, error) {
	path := p.AdapterPath()
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	if err := os.MkdirAll(p.adapterDir(), 0o700); err != nil {
		return "", err
	}
	lock, err := os.OpenFile(filepath.Join(p.Dir(), "install.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return "", err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return "", err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), installTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "-lc", `npm install --prefix "$0" --omit=optional --no-audit --no-fund --loglevel=error "$1"`, p.adapterDir(), AdapterPackage+"@"+AdapterVersion)
	cmd.Env = adapterEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("installing the ACP adapter failed: %v: %s", err, clip(strings.TrimSpace(string(out)), 400))
	}
	if _, err := os.Stat(path); err != nil {
		return "", errors.New("the ACP adapter installed without its program")
	}
	return path, nil
}

func AdapterCommand(adapter string) []string {
	return []string{"bash", "-lc", `unset TMUX TMUX_PANE; export CLAUDE_CODE_EXECUTABLE="${CLAUDE_CODE_EXECUTABLE:-$(command -v claude)}"; exec "$0"`, adapter}
}

func (p Paths) Start(req StartRequest, wait time.Duration) (string, error) {
	if info, err := os.Stat(req.Cwd); err != nil || !info.IsDir() {
		return "", ErrFolderMissing
	}
	if req.Resume != "" {
		if !ValidSessionID(req.Resume) {
			return "", errors.New("invalid session id")
		}
		lock, ok := p.startLock(req.Resume)
		if !ok {
			return "", errors.New("could not lock the session")
		}
		defer lock.Close()
		if _, live := p.Live(req.Resume); live {
			return "", ErrRunning
		}
	}
	if err := os.MkdirAll(p.Dir(), 0o700); err != nil {
		return "", err
	}
	raw, _ := json.Marshal(req)
	f, err := os.CreateTemp(p.Dir(), "start-*.json")
	if err != nil {
		return "", err
	}
	f.Write(raw)
	f.Close()
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	logFile, _ := os.OpenFile(p.Log("supervisor"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	cmd := exec.Command(exe, "acp", "run", f.Name())
	cmd.Dir = req.Cwd
	cmd.Env = adapterEnv()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if logFile != nil {
		cmd.Stderr = logFile
		defer logFile.Close()
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	if req.Resume != "" {
		now := time.Now().UTC()
		p.writeState(State{SessionID: req.Resume, PID: cmd.Process.Pid, Cwd: req.Cwd, Status: StatusStarting, StartedAt: now, UpdatedAt: now, AdapterVersion: AdapterVersion})
	}
	lines := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(stdout).ReadString('\n')
		lines <- strings.TrimSpace(line)
	}()
	defer cmd.Process.Release()
	select {
	case sid := <-lines:
		if !ValidSessionID(sid) {
			if st, err := p.ReadState(req.Resume); err == nil && st.Error != "" {
				return "", errors.New(st.Error)
			}
			return "", errors.New("the ACP agent did not start; see ~/.cache/ent/acp/supervisor.log")
		}
		p.writeStarting(sid, req.Placeholder)
		return sid, nil
	case <-time.After(wait):
		return "", errors.New("the ACP agent took too long to start")
	}
}

func (p Paths) writeStarting(sid string, placeholder json.RawMessage) {
	if len(placeholder) == 0 {
		return
	}
	var fields map[string]any
	if json.Unmarshal(placeholder, &fields) != nil {
		return
	}
	fields["id"] = sid
	fields["engine"] = "acp"
	raw, _ := json.Marshal(fields)
	os.MkdirAll(filepath.Dir(p.StartingFile(sid)), 0o700)
	os.WriteFile(p.StartingFile(sid), raw, 0o600)
}

func (p Paths) RunSupervisor(requestFile string) error {
	raw, err := os.ReadFile(requestFile)
	os.Remove(requestFile)
	if err != nil {
		return err
	}
	var req StartRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return err
	}
	announce := func(sid string) {
		fmt.Fprintln(os.Stdout, sid)
		os.Stdout.Close()
	}
	adapter, err := p.EnsureAdapter()
	if err != nil {
		if req.Resume != "" {
			now := time.Now().UTC()
			p.writeState(State{SessionID: req.Resume, PID: os.Getpid(), Status: StatusFailed, Error: err.Error(), StartedAt: now, UpdatedAt: now})
		}
		announce("")
		return err
	}
	sup := &Supervisor{Paths: p, Command: AdapterCommand(adapter), Env: p.subscriptionEnv(adapterEnv(), claudelive.SignedIn(p.Home))}
	return sup.Run(req, announce)
}

func (p Paths) Stop(sid string, forget bool) error {
	st, live := p.Live(sid)
	if forget {
		p.Forget(sid)
	}
	if !live {
		return nil
	}
	p.Send(sid, Command{Op: "stop"}, 5*time.Second)
	deadline := time.Now().Add(10 * time.Second)
	for processAlive(st.PID) && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	if processAlive(st.PID) {
		if st.AdapterPID > 0 {
			syscall.Kill(-st.AdapterPID, syscall.SIGKILL)
		}
		syscall.Kill(st.PID, syscall.SIGKILL)
	}
	return nil
}

const resumeBackoff = 20 * time.Second

func (p Paths) Deliver(req api.DeliverRequest) (api.DeliverResult, bool) {
	if !p.UsesACP(req.ClaudeID) {
		return api.DeliverResult{}, false
	}
	reply, err := p.Send(req.ClaudeID, Command{Op: "prompt", Text: req.Text, MessageID: req.MessageID, Interrupt: req.Interrupt}, 40*time.Second)
	if err == nil && reply.Deliver != nil {
		return *reply.Deliver, true
	}
	if err != nil && !errors.Is(err, ErrNotRunning) {
		return api.DeliverResult{Result: api.DeliverWait, Reason: "the ACP agent did not answer: " + err.Error()}, true
	}
	st, live := p.Live(req.ClaudeID)
	if live {
		return api.DeliverResult{Result: api.DeliverWait, Reason: "starting Claude", PID: st.PID}, true
	}
	if time.Since(st.StartedAt) < resumeBackoff {
		reason := "starting Claude"
		if st.Error != "" {
			reason = "Claude could not start: " + st.Error
		}
		return api.DeliverResult{Result: api.DeliverWait, Reason: reason}, true
	}
	cwd := st.Cwd
	if cwd == "" {
		cwd = transcriptCwd(p.Home, req.ClaudeID)
	}
	if cwd == "" {
		cwd = p.Home
	}
	if _, err := p.Start(StartRequest{Cwd: cwd, Resume: req.ClaudeID}, 2*time.Second); err != nil && !strings.Contains(err.Error(), "too long") {
		return api.DeliverResult{Result: api.DeliverWait, Reason: "Claude could not start: " + err.Error()}, true
	}
	return api.DeliverResult{Result: api.DeliverWait, Reason: "starting Claude"}, true
}

func transcriptCwd(home, sid string) string {
	path := transcriptPath(home, sid)
	if path == "" {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 16<<20)
	for i := 0; sc.Scan() && i < 50; i++ {
		var line struct {
			Cwd string `json:"cwd"`
		}
		if json.Unmarshal(sc.Bytes(), &line) == nil && line.Cwd != "" {
			return line.Cwd
		}
	}
	return ""
}

func (p Paths) Overlay(line []byte) []byte {
	var fields map[string]any
	if json.Unmarshal(line, &fields) != nil {
		return line
	}
	sid, _ := fields["sessionId"].(string)
	if !p.UsesACP(sid) {
		return line
	}
	fields["engine"] = "acp"
	if st, live := p.Live(sid); live {
		switch st.Status {
		case StatusWaiting:
			fields["status"] = "waiting"
			if st.Permission != nil {
				fields["waitingFor"] = "permission: " + st.Permission.Title
			}
		case StatusBusy, StatusStarting:
			fields["status"] = "busy"
			delete(fields, "waitingFor")
		case StatusIdle:
			fields["status"] = "idle"
			delete(fields, "waitingFor")
		}
	}
	out, err := json.Marshal(fields)
	if err != nil {
		return line
	}
	return out
}

func SessionPromptFor(st State) api.SessionPrompt {
	prompt := api.SessionPrompt{Options: []api.SessionPromptOption{}}
	if st.Permission == nil {
		return prompt
	}
	prompt.Title = "Permission"
	prompt.Question = "Allow " + st.Permission.Title + "?"
	if st.Permission.Detail != "" {
		prompt.Body = []string{st.Permission.Detail}
	}
	for i, o := range st.Permission.Options {
		key := strconv.Itoa(i + 1)
		prompt.Options = append(prompt.Options, api.SessionPromptOption{Key: key, Label: o.Name, Keys: []string{key}})
	}
	return prompt
}

func (p Paths) PressKeys(sid string, keys []string) error {
	for _, key := range keys {
		var cmd Command
		switch {
		case key == "Escape":
			cmd = Command{Op: "answer", Reject: true}
		case len(key) == 1 && key[0] >= '1' && key[0] <= '9':
			cmd = Command{Op: "answer", Index: int(key[0] - '0')}
		case key == "y":
			cmd = Command{Op: "answer", Index: 1}
		case key == "n":
			cmd = Command{Op: "answer", Reject: true}
		default:
			continue
		}
		if _, err := p.Send(sid, cmd, 5*time.Second); err != nil {
			if errors.Is(err, ErrNotRunning) {
				return err
			}
			if key == "Escape" {
				_, err = p.Send(sid, Command{Op: "cancel"}, 5*time.Second)
			}
			return err
		}
		return nil
	}
	return errors.New("no key that answers Claude's question")
}
