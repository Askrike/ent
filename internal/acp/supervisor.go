package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/claudelive"
)

type StartRequest struct {
	Cwd            string          `json:"cwd"`
	Prompt         string          `json:"prompt,omitempty"`
	MessageID      string          `json:"messageId,omitempty"`
	Model          string          `json:"model,omitempty"`
	SubagentModel  string          `json:"subagentModel,omitempty"`
	PermissionMode string          `json:"permissionMode,omitempty"`
	Resume         string          `json:"resume,omitempty"`
	Placeholder    json.RawMessage `json:"placeholder,omitempty"`
}

type Supervisor struct {
	Paths   Paths
	Command []string
	Env     []string
	Confirm time.Duration

	mu         sync.Mutex
	saveMu     sync.Mutex
	conn       *Conn
	cmd        *exec.Cmd
	state      State
	turn       *turn
	permission *pendingPermission
	delivered  map[string]api.DeliverResult
	stopping   chan struct{}
	stopOnce   sync.Once
	ctx        context.Context
	cancel     context.CancelFunc
}

type turn struct {
	messageID string
	done      chan struct{}
}

type pendingPermission struct {
	info   Permission
	answer chan string
}

var stderrSessionID = regexp.MustCompile(`sessionId=([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})`)

func (s *Supervisor) Run(req StartRequest, announce func(string)) error {
	s.ctx, s.cancel = context.WithCancel(context.Background())
	defer s.cancel()
	s.delivered = map[string]api.DeliverResult{}
	s.stopping = make(chan struct{})
	if s.Confirm == 0 {
		s.Confirm = 4 * time.Second
	}
	if req.Resume != "" {
		lock, ok := s.Paths.runLock(req.Resume)
		if !ok {
			return ErrRunning
		}
		defer lock.Close()
	}
	now := time.Now().UTC()
	s.state = State{SessionID: req.Resume, PID: os.Getpid(), Cwd: req.Cwd, Status: StatusStarting, StartedAt: now, UpdatedAt: now, AdapterVersion: AdapterVersion}
	if req.Resume != "" {
		s.save()
	}
	cmd := exec.Command(s.Command[0], s.Command[1:]...)
	cmd.Dir = req.Cwd
	cmd.Env = s.Env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	s.cmd = cmd
	s.state.AdapterPID = cmd.Process.Pid
	var once sync.Once
	announced := make(chan string, 1)
	tell := func(id string) {
		once.Do(func() {
			announced <- id
			if announce != nil {
				announce(id)
			}
		})
	}
	if req.Resume != "" {
		tell(req.Resume)
	}
	go s.logStderr(stderr, cmpOr(req.Resume, "new-"+strconv.Itoa(os.Getpid())), req.Resume == "", tell)
	s.conn = NewConn(stdout, stdin, s)
	exited := make(chan struct{})
	go func() {
		<-s.conn.Done()
		cmd.Wait()
		close(exited)
	}()
	sid, err := s.open(req)
	if err != nil {
		tell("")
		s.fail(sid, err)
		s.kill(exited)
		return err
	}
	tell(sid)
	if req.Resume == "" {
		lock, ok := s.Paths.runLock(sid)
		if !ok {
			s.kill(exited)
			return ErrRunning
		}
		defer lock.Close()
	}
	ln, err := s.listen(sid)
	if err != nil {
		s.fail(sid, err)
		s.kill(exited)
		return err
	}
	defer ln.Close()
	defer os.Remove(s.Paths.Socket(sid))
	s.Paths.MarkEngine(sid)
	time.AfterFunc(startingKeep, func() { os.Remove(s.Paths.StartingFile(sid)) })
	ready := time.Now().UTC()
	s.mu.Lock()
	s.state.SessionID = sid
	s.state.Status = StatusIdle
	s.state.ReadyAt = &ready
	s.mu.Unlock()
	s.save()
	if strings.TrimSpace(req.Prompt) != "" {
		s.mu.Lock()
		s.startTurnLocked(req.Prompt, req.MessageID)
		s.mu.Unlock()
		s.save()
	}
	select {
	case <-exited:
	case <-s.stopping:
		s.kill(exited)
	}
	s.mu.Lock()
	s.state.Status = StatusStopped
	s.state.Permission = nil
	if s.permission != nil {
		close(s.permission.answer)
		s.permission = nil
	}
	s.mu.Unlock()
	s.save()
	return nil
}

func (s *Supervisor) kill(exited chan struct{}) {
	if s.cmd == nil || s.cmd.Process == nil {
		return
	}
	pgid := s.cmd.Process.Pid
	syscall.Kill(-pgid, syscall.SIGTERM)
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		syscall.Kill(-pgid, syscall.SIGKILL)
		<-exited
	}
}

func (s *Supervisor) logStderr(r io.Reader, name string, scanForID bool, tell func(string)) {
	f, _ := os.OpenFile(s.Paths.Log(name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if f != nil {
		defer f.Close()
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for sc.Scan() {
		line := sc.Text()
		if f != nil {
			f.WriteString(line + "\n")
		}
		if scanForID && strings.HasPrefix(line, "[session/create]") {
			if m := stderrSessionID.FindStringSubmatch(line); m != nil {
				tell(m[1])
				scanForID = false
			}
		}
	}
}

func (s *Supervisor) fail(sid string, err error) {
	s.mu.Lock()
	if sid != "" {
		s.state.SessionID = sid
	}
	s.state.Status = StatusFailed
	s.state.Error = err.Error()
	s.mu.Unlock()
	if s.state.SessionID != "" {
		s.save()
	}
}

type initializeParams struct {
	ProtocolVersion    int            `json:"protocolVersion"`
	ClientCapabilities map[string]any `json:"clientCapabilities"`
	ClientInfo         map[string]any `json:"clientInfo,omitempty"`
}

func (s *Supervisor) open(req StartRequest) (string, error) {
	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Minute)
	defer cancel()
	var init struct {
		ProtocolVersion int `json:"protocolVersion"`
	}
	err := s.conn.Call(ctx, "initialize", initializeParams{
		ProtocolVersion:    1,
		ClientCapabilities: map[string]any{"fs": map[string]bool{"readTextFile": false, "writeTextFile": false}, "terminal": false},
		ClientInfo:         map[string]any{"name": "ent", "version": "1"},
	}, &init)
	if err != nil {
		return req.Resume, err
	}
	var opened struct {
		SessionID string `json:"sessionId"`
	}
	if req.Resume != "" {
		err = s.conn.Call(ctx, "session/resume", map[string]any{"sessionId": req.Resume, "cwd": req.Cwd, "mcpServers": []any{}}, &opened)
		opened.SessionID = req.Resume
	} else {
		options := map[string]any{}
		if req.Model != "" {
			options["model"] = req.Model
		}
		if req.SubagentModel != "" {
			options["env"] = map[string]string{"CLAUDE_CODE_SUBAGENT_MODEL": req.SubagentModel}
		}
		err = s.conn.Call(ctx, "session/new", map[string]any{"cwd": req.Cwd, "mcpServers": []any{}, "_meta": map[string]any{"claudeCode": map[string]any{"options": options}}}, &opened)
	}
	if err != nil {
		return req.Resume, err
	}
	if !ValidSessionID(opened.SessionID) {
		return "", errors.New("the agent answered without a session id")
	}
	if req.PermissionMode != "" {
		s.conn.Call(ctx, "session/set_mode", map[string]any{"sessionId": opened.SessionID, "modeId": req.PermissionMode}, nil)
	}
	return opened.SessionID, nil
}

func (s *Supervisor) save() {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	s.mu.Lock()
	s.state.UpdatedAt = time.Now().UTC()
	st := s.state
	if st.Permission != nil {
		copied := *st.Permission
		st.Permission = &copied
	}
	s.mu.Unlock()
	if st.SessionID != "" {
		s.Paths.writeState(st)
	}
}

func (s *Supervisor) startTurnLocked(text, messageID string) {
	t := &turn{messageID: messageID, done: make(chan struct{})}
	s.turn = t
	now := time.Now().UTC()
	s.state.Status = StatusBusy
	s.state.TurnMessageID = messageID
	s.state.TurnStartedAt = &now
	s.state.TurnFirstAt = nil
	s.state.TurnEndedAt = nil
	s.state.StopReason = ""
	s.state.Error = ""
	sid := s.state.SessionID
	go func() {
		var res struct {
			StopReason string `json:"stopReason"`
		}
		err := s.conn.Call(s.ctx, "session/prompt", map[string]any{"sessionId": sid, "prompt": []map[string]string{{"type": "text", "text": text}}}, &res)
		ended := time.Now().UTC()
		s.mu.Lock()
		if s.turn == t {
			s.turn = nil
			s.state.Status = StatusIdle
			s.state.TurnEndedAt = &ended
			s.state.StopReason = res.StopReason
			if err != nil {
				s.state.Error = err.Error()
			}
		}
		s.mu.Unlock()
		close(t.done)
		s.save()
	}()
}

func (s *Supervisor) Request(ctx context.Context, method string, params json.RawMessage) (any, *RPCError) {
	if method != "session/request_permission" {
		return nil, &RPCError{Code: errMethodNotFound, Message: "ent does not offer " + method}
	}
	var req struct {
		ToolCall struct {
			ToolCallID string          `json:"toolCallId"`
			Title      string          `json:"title"`
			Kind       string          `json:"kind"`
			RawInput   json.RawMessage `json:"rawInput"`
		} `json:"toolCall"`
		Options []PermissionOption `json:"options"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, &RPCError{Code: -32602, Message: err.Error()}
	}
	p := &pendingPermission{info: Permission{ToolCallID: req.ToolCall.ToolCallID, Title: cmpOr(req.ToolCall.Title, req.ToolCall.Kind, "a tool"), Detail: permissionDetail(req.ToolCall.RawInput), Options: req.Options}, answer: make(chan string, 1)}
	s.mu.Lock()
	if s.permission != nil {
		close(s.permission.answer)
	}
	s.permission = p
	s.state.Permission = &p.info
	s.state.Status = StatusWaiting
	s.mu.Unlock()
	s.save()
	var choice string
	var ok bool
	select {
	case choice, ok = <-p.answer:
	case <-s.ctx.Done():
	}
	s.mu.Lock()
	if s.permission == p {
		s.permission = nil
		s.state.Permission = nil
		if s.turn != nil {
			s.state.Status = StatusBusy
		} else {
			s.state.Status = StatusIdle
		}
	}
	s.mu.Unlock()
	s.save()
	if !ok || choice == "" {
		return map[string]any{"outcome": map[string]string{"outcome": "cancelled"}}, nil
	}
	return map[string]any{"outcome": map[string]string{"outcome": "selected", "optionId": choice}}, nil
}

func permissionDetail(raw json.RawMessage) string {
	var input map[string]any
	if json.Unmarshal(raw, &input) != nil {
		return ""
	}
	for _, key := range []string{"command", "file_path", "path", "url", "pattern", "description"} {
		if v, ok := input[key].(string); ok && v != "" {
			return clip(v, 600)
		}
	}
	return ""
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func cmpOr(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func (s *Supervisor) Notification(method string, params json.RawMessage) {
	if method != "session/update" {
		return
	}
	var n struct {
		Update struct {
			SessionUpdate string `json:"sessionUpdate"`
		} `json:"update"`
	}
	if json.Unmarshal(params, &n) != nil {
		return
	}
	switch n.Update.SessionUpdate {
	case "agent_message_chunk", "agent_thought_chunk", "tool_call", "plan":
	default:
		return
	}
	s.mu.Lock()
	first := s.turn != nil && s.state.TurnFirstAt == nil
	if first {
		now := time.Now().UTC()
		s.state.TurnFirstAt = &now
	}
	s.mu.Unlock()
	if first {
		s.save()
	}
}

func (s *Supervisor) Prompt(req Command) api.DeliverResult {
	s.mu.Lock()
	if prior, ok := s.delivered[req.MessageID]; ok && req.MessageID != "" {
		s.mu.Unlock()
		return prior
	}
	if s.state.Status == StatusStarting {
		s.mu.Unlock()
		return api.DeliverResult{Result: api.DeliverWait, Reason: "starting Claude"}
	}
	if s.turn != nil && req.Interrupt {
		t := s.turn
		s.cancelLocked()
		s.mu.Unlock()
		select {
		case <-t.done:
		case <-time.After(15 * time.Second):
		}
		s.mu.Lock()
	}
	if s.turn != nil {
		reason := "Claude is working"
		if s.permission != nil {
			reason = "Claude is waiting for permission"
		}
		s.mu.Unlock()
		return api.DeliverResult{Result: api.DeliverWait, Reason: reason}
	}
	since := time.Now().Add(-2 * time.Second)
	s.startTurnLocked(req.Text, req.MessageID)
	sid := s.state.SessionID
	s.mu.Unlock()
	s.save()
	res := api.DeliverResult{Result: api.DeliverDelivered, Route: "acp", PID: os.Getpid()}
	res.PromptID = s.confirmPrompt(sid, req.Text, req.MessageID, since)
	s.mu.Lock()
	if req.MessageID != "" {
		s.delivered[req.MessageID] = res
	}
	s.mu.Unlock()
	return res
}

func (s *Supervisor) confirmPrompt(sid, text, messageID string, since time.Time) string {
	deadline := time.Now().Add(s.Confirm)
	wanted := claudelive.Wanted{MessageID: messageID, PasteText: text, Since: since}
	for time.Now().Before(deadline) {
		if path := transcriptPath(s.Paths.Home, sid); path != "" {
			if m := claudelive.ScanTranscriptFile(path, wanted); m.Found == claudelive.FoundDelivered && m.PromptID != "" {
				return m.PromptID
			}
		}
		time.Sleep(150 * time.Millisecond)
	}
	return ""
}

func transcriptPath(home, sid string) string {
	matches, _ := filepath.Glob(home + "/.claude/projects/*/" + sid + ".jsonl")
	if len(matches) == 0 {
		return ""
	}
	return matches[0]
}

func (s *Supervisor) cancelLocked() {
	if s.permission != nil {
		close(s.permission.answer)
		s.permission = nil
		s.state.Permission = nil
	}
	if s.turn != nil {
		s.conn.Notify("session/cancel", map[string]string{"sessionId": s.state.SessionID})
	}
}

func (s *Supervisor) Cancel() {
	s.mu.Lock()
	s.cancelLocked()
	s.mu.Unlock()
	s.save()
}

var errNoQuestion = errors.New("Claude is not asking anything")

func (s *Supervisor) Answer(cmd Command) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.permission
	if p == nil {
		return errNoQuestion
	}
	choice := ""
	switch {
	case cmd.Option != "":
		for _, o := range p.info.Options {
			if o.OptionID == cmd.Option {
				choice = o.OptionID
			}
		}
	case cmd.Index > 0 && cmd.Index <= len(p.info.Options):
		choice = p.info.Options[cmd.Index-1].OptionID
	case cmd.Reject:
		for _, o := range p.info.Options {
			if strings.HasPrefix(o.Kind, "reject") {
				choice = o.OptionID
				break
			}
		}
	}
	if choice == "" && !cmd.Reject {
		return errors.New("that option is not offered")
	}
	p.answer <- choice
	s.permission = nil
	s.state.Permission = nil
	s.state.Status = StatusBusy
	return nil
}

func (s *Supervisor) Status() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *Supervisor) Stop() {
	s.stopOnce.Do(func() {
		s.mu.Lock()
		s.cancelLocked()
		s.mu.Unlock()
		close(s.stopping)
	})
}
