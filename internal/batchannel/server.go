package batchannel

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/brand"
	"github.com/Askrike/ent/internal/claudelive"
	"github.com/Askrike/ent/internal/version"
)

const (
	ChannelNotification = "notifications/claude/channel"
	fallbackProtocol    = "2025-06-18"
	maxPushBytes        = 1 << 20
	toolTimeout         = 30 * time.Second
	fillSecretTimeout   = 90 * time.Second
)

type Server struct {
	Env       claudelive.Env
	ClaudePID int
	Post      Poster
	Out       io.Writer

	mu          sync.Mutex
	stateMu     sync.Mutex
	nextID      int64
	waiting     map[string]chan rpcMessage
	running     map[string]context.CancelFunc
	elicitation clientElicitation
}

type clientElicitation struct {
	form bool
	url  bool
}

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type initializeParams struct {
	ProtocolVersion string `json:"protocolVersion"`
	Capabilities    struct {
		Elicitation *struct {
			Form *json.RawMessage `json:"form"`
			URL  *json.RawMessage `json:"url"`
		} `json:"elicitation"`
	} `json:"capabilities"`
}

type cancelledParams struct {
	RequestID json.RawMessage `json:"requestId"`
}

type callParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
	Meta      map[string]any  `json:"_meta"`
}

type textContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type callResult struct {
	Content []textContent `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}

func (s *Server) send(m rpcMessage) error {
	m.JSONRPC = "2.0"
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.Out.Write(append(b, '\n'))
	return err
}

func (s *Server) Notify(p claudelive.ChannelPush) error {
	params, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return s.send(rpcMessage{Method: ChannelNotification, Params: params})
}

func (s *Server) caller(meta map[string]any) api.ToolCaller {
	c := api.ToolCaller{PID: s.ClaudePID, ClaudeID: s.Env.ClaudeIDOf(s.ClaudePID)}
	if id, ok := meta["claudecode/toolUseId"].(string); ok {
		c.ToolUseID = id
	}
	return c
}

func (s *Server) handle(ctx context.Context, m rpcMessage) {
	if m.Method == "notifications/cancelled" {
		var p cancelledParams
		json.Unmarshal(m.Params, &p)
		s.cancelCall(string(p.RequestID))
		return
	}
	if len(m.ID) == 0 {
		return
	}
	reply := rpcMessage{ID: m.ID}
	switch m.Method {
	case "initialize":
		var p initializeParams
		json.Unmarshal(m.Params, &p)
		if p.ProtocolVersion == "" {
			p.ProtocolVersion = fallbackProtocol
		}
		if e := p.Capabilities.Elicitation; e != nil {
			s.stateMu.Lock()
			s.elicitation = clientElicitation{form: e.URL == nil || e.Form != nil, url: e.URL != nil}
			s.stateMu.Unlock()
		}
		reply.Result = map[string]any{
			"protocolVersion": p.ProtocolVersion,
			"capabilities": map[string]any{
				"tools":        map[string]any{},
				"experimental": map[string]any{"claude/channel": map[string]any{}},
			},
			"serverInfo":   map[string]any{"name": "ent", "version": version.Version, "icons": brand.MCPIcons()},
			"instructions": Instructions,
		}
	case "ping":
		reply.Result = map[string]any{}
	case "tools/list":
		reply.Result = map[string]any{"tools": s.Tools()}
	case "tools/call":
		var p callParams
		if err := json.Unmarshal(m.Params, &p); err != nil {
			reply.Error = &rpcError{Code: -32602, Message: "invalid params"}
			break
		}
		callCtx, cancel := context.WithTimeout(ctx, timeoutFor(p.Name))
		s.trackCall(string(m.ID), cancel)
		text, err := s.callTool(callCtx, p, s.caller(p.Meta))
		cancelled := errors.Is(callCtx.Err(), context.Canceled) && ctx.Err() == nil
		s.untrackCall(string(m.ID))
		cancel()
		if cancelled {
			return
		}
		if err != nil {
			reply.Result = callResult{Content: []textContent{{Type: "text", Text: err.Error()}}, IsError: true}
		} else {
			reply.Result = callResult{Content: []textContent{{Type: "text", Text: text}}}
		}
	default:
		reply.Error = &rpcError{Code: -32601, Message: "method not found: " + m.Method}
	}
	s.send(reply)
}

func (s *Server) Serve(ctx context.Context, in io.Reader) error {
	var calls sync.WaitGroup
	defer calls.Wait()
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 64<<10), 64<<20)
	for sc.Scan() {
		var m rpcMessage
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			s.send(rpcMessage{ID: json.RawMessage("null"), Error: &rpcError{Code: -32700, Message: "parse error"}})
			continue
		}
		if m.Method == "" && len(m.ID) > 0 {
			s.deliverResponse(m)
			continue
		}
		if m.Method == "tools/call" {
			calls.Add(1)
			go func() {
				defer calls.Done()
				s.handle(ctx, m)
			}()
			continue
		}
		s.handle(ctx, m)
	}
	return sc.Err()
}

func (s *Server) Listen() (net.Listener, error) {
	dir := s.Env.ChannelDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	os.Chmod(dir, 0o700)
	path := s.Env.ChannelSocket(s.ClaudePID)
	os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	os.Chmod(path, 0o600)
	return ln, nil
}

func (s *Server) AcceptPushes(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go s.takePush(conn)
	}
}

func (s *Server) takePush(conn net.Conn) {
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	answer := func(a claudelive.PushAnswer) {
		b, _ := json.Marshal(a)
		conn.Write(append(b, '\n'))
	}
	line, err := bufio.NewReader(io.LimitReader(conn, maxPushBytes)).ReadBytes('\n')
	if err != nil && !(errors.Is(err, io.EOF) && len(line) > 0) {
		answer(claudelive.PushAnswer{Error: "read a single JSON line"})
		return
	}
	var p claudelive.ChannelPush
	if err := json.Unmarshal(line, &p); err != nil || p.Content == "" {
		answer(claudelive.PushAnswer{Error: "expected {\"content\": \"...\", \"meta\": {...}}"})
		return
	}
	if err := s.Notify(p); err != nil {
		answer(claudelive.PushAnswer{Error: err.Error()})
		return
	}
	answer(claudelive.PushAnswer{OK: true})
}

func (s *Server) trackCall(id string, cancel context.CancelFunc) {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	if s.running == nil {
		s.running = map[string]context.CancelFunc{}
	}
	s.running[id] = cancel
}

func (s *Server) untrackCall(id string) {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	delete(s.running, id)
}

func (s *Server) cancelCall(id string) {
	s.stateMu.Lock()
	cancel := s.running[id]
	s.stateMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *Server) canElicit() clientElicitation {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	return s.elicitation
}

func (s *Server) deliverResponse(m rpcMessage) {
	s.stateMu.Lock()
	ch := s.waiting[string(m.ID)]
	delete(s.waiting, string(m.ID))
	s.stateMu.Unlock()
	if ch != nil {
		ch <- m
	}
}

func (s *Server) request(ctx context.Context, method string, params any, out any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	s.stateMu.Lock()
	s.nextID++
	id := json.RawMessage(fmt.Sprintf(`"bat-%d"`, s.nextID))
	if s.waiting == nil {
		s.waiting = map[string]chan rpcMessage{}
	}
	ch := make(chan rpcMessage, 1)
	s.waiting[string(id)] = ch
	s.stateMu.Unlock()
	forget := func() {
		s.stateMu.Lock()
		delete(s.waiting, string(id))
		s.stateMu.Unlock()
	}
	if err := s.send(rpcMessage{ID: id, Method: method, Params: raw}); err != nil {
		forget()
		return err
	}
	select {
	case <-ctx.Done():
		forget()
		cancel, _ := json.Marshal(map[string]any{"requestId": id, "reason": "no longer needed"})
		s.send(rpcMessage{Method: "notifications/cancelled", Params: cancel})
		return ctx.Err()
	case reply := <-ch:
		if reply.Error != nil {
			return errors.New(reply.Error.Message)
		}
		resultRaw, err := json.Marshal(reply.Result)
		if err != nil {
			return err
		}
		return json.Unmarshal(resultRaw, out)
	}
}

func (s *Server) progress(token any, step float64, message string) {
	if token == nil {
		return
	}
	params, _ := json.Marshal(map[string]any{"progressToken": token, "progress": step, "message": message})
	s.send(rpcMessage{Method: "notifications/progress", Params: params})
}
