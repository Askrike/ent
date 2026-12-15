package batchannel

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/claudelive"
	"github.com/Askrike/ent/internal/sandboxtools"
)

type recordedCall struct {
	Method, Path string
	Body         any
}

type fakeCP struct {
	mu    sync.Mutex
	calls []recordedCall
	fail  string
}

func (f *fakeCP) post(_ context.Context, method, path string, body, out any) error {
	f.mu.Lock()
	f.calls = append(f.calls, recordedCall{method, path, body})
	f.mu.Unlock()
	if f.fail != "" {
		return errors.New(f.fail)
	}
	if t, ok := out.(*toolText); ok {
		t.Text = "ok: " + path
	}
	return nil
}

type session struct {
	t      *testing.T
	in     *io.PipeWriter
	lines  chan map[string]any
	server *Server
	cp     *fakeCP
	done   chan struct{}
}

func testEnv(t *testing.T, claudeID string) claudelive.Env {
	home := t.TempDir()
	env := claudelive.Env{Home: home, Proc: filepath.Join(home, "proc")}
	os.MkdirAll(filepath.Dir(env.SessionFile(77)), 0o755)
	os.WriteFile(env.SessionFile(77), []byte(fmt.Sprintf(`{"pid":77,"sessionId":%q}`, claudeID)), 0o644)
	return env
}

func start(t *testing.T) *session {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	cp := &fakeCP{}
	s := &session{t: t, in: inW, lines: make(chan map[string]any, 16), cp: cp, done: make(chan struct{})}
	s.server = &Server{Env: testEnv(t, "claude-1"), ClaudePID: 77, Post: cp.post, Out: outW}
	go func() {
		s.server.Serve(context.Background(), inR)
		outW.Close()
		close(s.done)
	}()
	go func() {
		sc := bufio.NewScanner(outR)
		for sc.Scan() {
			var m map[string]any
			if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
				t.Errorf("server wrote invalid JSON %q", sc.Text())
			}
			s.lines <- m
		}
		close(s.lines)
	}()
	t.Cleanup(func() { inW.Close() })
	return s
}

func (s *session) send(line string) {
	if _, err := s.in.Write([]byte(line + "\n")); err != nil {
		s.t.Fatal(err)
	}
}

func (s *session) next() map[string]any {
	s.t.Helper()
	select {
	case m := <-s.lines:
		return m
	case <-time.After(3 * time.Second):
		s.t.Fatal("no answer")
		return nil
	}
}

func (s *session) call(id int, method string, params any) map[string]any {
	s.t.Helper()
	p, _ := json.Marshal(params)
	s.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":%q,"params":%s}`, id, method, p))
	m := s.next()
	if m["id"] != float64(id) {
		s.t.Fatalf("answer to %d: %v", id, m)
	}
	return m
}

func TestInitializeDeclaresTheChannel(t *testing.T) {
	s := start(t)
	m := s.call(1, "initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "claude-code"}})
	r := m["result"].(map[string]any)
	if r["protocolVersion"] != "2025-11-25" {
		t.Fatalf("protocol %v", r["protocolVersion"])
	}
	caps := r["capabilities"].(map[string]any)
	if _, ok := caps["tools"]; !ok {
		t.Fatal("no tools capability")
	}
	if _, ok := caps["experimental"].(map[string]any)["claude/channel"]; !ok {
		t.Fatal("no claude/channel capability")
	}
	if !strings.Contains(r["instructions"].(string), "Never promise to do something later") {
		t.Fatal("instructions missing")
	}
	s.send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	m = s.call(2, "ping", nil)
	if _, ok := m["result"]; !ok {
		t.Fatal(m)
	}
	m = s.call(3, "resources/list", nil)
	if m["error"].(map[string]any)["code"] != float64(-32601) {
		t.Fatal(m)
	}
}

func TestToolsList(t *testing.T) {
	s := start(t)
	m := s.call(1, "tools/list", map[string]any{})
	var names []string
	for _, tl := range m["result"].(map[string]any)["tools"].([]any) {
		names = append(names, tl.(map[string]any)["name"].(string))
	}
	if strings.Join(names, ",") != "schedule,create_routine,list_routines,cancel_routine,report_run,request_secret,request_login,fill_secret,create_login,save_login" {
		t.Fatal(names)
	}
}

func TestToolsListLeavesOutLoginsWithoutABrowser(t *testing.T) {
	s := start(t)
	os.WriteFile(filepath.Join(s.server.Env.Home, ".claude.json"), []byte(`{"mcpServers":{"bat":{"command":"x"}}}`), 0o600)
	m := s.call(1, "tools/list", map[string]any{})
	secret := false
	for _, tl := range m["result"].(map[string]any)["tools"].([]any) {
		name := tl.(map[string]any)["name"]
		if name == "request_login" || name == "fill_secret" || name == "create_login" || name == "save_login" {
			t.Fatalf("%v listed without browser tools", name)
		}
		secret = secret || name == "request_secret"
	}
	if !secret {
		t.Fatal("request_secret needs no browser and must stay listed")
	}
}

func TestElicitationGoesToTheClientAndBack(t *testing.T) {
	s := start(t)
	s.call(1, "initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{"elicitation": map[string]any{"form": map[string]any{}, "url": map[string]any{}}}})
	asker := &loginAsker{server: s.server}
	if !asker.CanAsk("form") || !asker.CanAsk("url") {
		t.Fatal("elicitation capabilities not recorded")
	}
	type answer struct {
		action string
		err    error
	}
	answers := make(chan answer, 1)
	go func() {
		a, err := asker.Ask(context.Background(), sandboxtools.Elicitation{Mode: "form", Message: "How?", Schema: map[string]any{"type": "object"}})
		answers <- answer{a.Action, err}
	}()
	req := s.next()
	if req["method"] != "elicitation/create" || req["params"].(map[string]any)["message"] != "How?" {
		t.Fatal(req)
	}
	id, _ := json.Marshal(req["id"])
	s.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"action":"accept","content":{"method":"here"}}}`, id))
	got := <-answers
	if got.err != nil || got.action != "accept" {
		t.Fatal(got)
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		_, err := asker.Ask(ctx, sandboxtools.Elicitation{Mode: "url", Message: "Open", URL: "https://example.test/x", ElicitationID: "e1"})
		answers <- answer{"", err}
	}()
	req = s.next()
	if req["params"].(map[string]any)["mode"] != "url" {
		t.Fatal(req)
	}
	cancel()
	if got := <-answers; !errors.Is(got.err, context.Canceled) {
		t.Fatal(got)
	}
	if note := s.next(); note["method"] != "notifications/cancelled" || note["params"].(map[string]any)["requestId"] != req["id"] {
		t.Fatal(note)
	}
}

func TestElicitationNeedsTheClientCapability(t *testing.T) {
	s := start(t)
	s.call(1, "initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}})
	if asker := (&loginAsker{server: s.server}); asker.CanAsk("form") || asker.CanAsk("url") {
		t.Fatal("asks a client that cannot answer")
	}
}

func TestToolCallsCarryTheCaller(t *testing.T) {
	s := start(t)
	meta := map[string]any{"claudecode/toolUseId": "toolu_abc"}
	m := s.call(1, "tools/call", map[string]any{"name": "schedule", "arguments": map[string]any{"prompt": "check CI", "at": "16:00", "consult": true}, "_meta": meta})
	res := m["result"].(map[string]any)
	if res["isError"] == true || res["content"].([]any)[0].(map[string]any)["text"] != "ok: /v1/routines/schedule" {
		t.Fatal(res)
	}
	got := s.cp.calls[0]
	want := api.ScheduleRequest{Caller: api.ToolCaller{ClaudeID: "claude-1", PID: 77, ToolUseID: "toolu_abc"}, Prompt: "check CI", At: "16:00", Consult: true}
	if got.Method != "POST" || got.Path != "/v1/routines/schedule" || got.Body.(api.ScheduleRequest) != want {
		t.Fatalf("%+v", got)
	}

	os.WriteFile(s.server.Env.SessionFile(77), []byte(`{"pid":77,"sessionId":"after-clear"}`), 0o644)
	s.call(2, "tools/call", map[string]any{"name": "create_routine", "arguments": map[string]any{"name": "n", "prompt": "p", "every": "1h", "place": "new_session"}})
	if b := s.cp.calls[1].Body.(api.SuggestRoutineRequest); s.cp.calls[1].Path != "/v1/routines/suggest" || b.Caller.ClaudeID != "after-clear" || b.Place != "new_session" || b.Every != "1h" {
		t.Fatalf("%+v", s.cp.calls[1])
	}
	s.call(3, "tools/call", map[string]any{"name": "list_routines", "arguments": map[string]any{}})
	if c := s.cp.calls[2]; c.Method != "GET" || c.Path != "/v1/routines?claudeId=after-clear&pid=77" {
		t.Fatalf("%+v", c)
	}
	s.call(4, "tools/call", map[string]any{"name": "cancel_routine", "arguments": map[string]any{"id": "rt_1"}})
	if c := s.cp.calls[3]; c.Path != "/v1/routines/rt_1/cancel" {
		t.Fatalf("%+v", c)
	}
	s.call(5, "tools/call", map[string]any{"name": "report_run", "arguments": map[string]any{"outcome": "pass", "summary": "green"}})
	if b := s.cp.calls[4].Body.(api.RunReport); s.cp.calls[4].Path != "/v1/runs/report" || b != (api.RunReport{ClaudeID: "after-clear", PID: 77, Outcome: "pass", Summary: "green"}) {
		t.Fatalf("%+v", s.cp.calls[4])
	}
}

func TestToolErrors(t *testing.T) {
	s := start(t)
	s.cp.fail = "at must be at least a minute away"
	m := s.call(1, "tools/call", map[string]any{"name": "schedule", "arguments": map[string]any{"prompt": "x", "at": "now"}})
	res := m["result"].(map[string]any)
	if res["isError"] != true || res["content"].([]any)[0].(map[string]any)["text"] != "at must be at least a minute away" {
		t.Fatal(res)
	}
	m = s.call(2, "tools/call", map[string]any{"name": "report_run", "arguments": map[string]any{"outcome": "maybe"}})
	if m["result"].(map[string]any)["isError"] != true {
		t.Fatal(m)
	}
	m = s.call(3, "tools/call", map[string]any{"name": "nope"})
	if m["result"].(map[string]any)["isError"] != true {
		t.Fatal(m)
	}
}

func TestSocketPushBecomesAChannelNotification(t *testing.T) {
	s := start(t)
	ln, err := s.server.Listen()
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go s.server.AcceptPushes(ln)
	socket := s.server.Env.ChannelSocket(77)
	if st, err := os.Stat(filepath.Dir(socket)); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("socket dir %v %v", st, err)
	}
	err = claudelive.PushToChannel(socket, claudelive.ChannelPush{Content: "hello", Meta: claudelive.ChannelMeta{MsgID: "m1", Kind: "routine", Routine: "nightly"}})
	if err != nil {
		t.Fatal(err)
	}
	m := s.next()
	if m["method"] != ChannelNotification {
		t.Fatal(m)
	}
	if _, has := m["id"]; has {
		t.Fatal("a notification must not carry an id")
	}
	params := m["params"].(map[string]any)
	meta := params["meta"].(map[string]any)
	if params["content"] != "hello" || meta["msg_id"] != "m1" || meta["routine"] != "nightly" {
		t.Fatal(params)
	}
	if _, has := meta["sender"]; has {
		t.Fatal("empty meta must be left out")
	}
	if err := claudelive.PushToChannel(socket, claudelive.ChannelPush{}); err == nil {
		t.Fatal("accepted an empty push")
	}
}
