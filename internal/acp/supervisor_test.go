package acp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
)

const fakeSessionID = "11111111-2222-4333-8444-555555555555"

func TestMain(m *testing.M) {
	if os.Getenv("ENT_ACP_FAKE_AGENT") == "1" {
		runFakeAgent()
		return
	}
	os.Exit(m.Run())
}

func runFakeAgent() {
	out := json.NewEncoder(os.Stdout)
	var mu sync.Mutex
	write := func(v any) {
		mu.Lock()
		defer mu.Unlock()
		out.Encode(v)
	}
	cancelled := make(chan struct{}, 1)
	permissionAnswers := map[float64]chan json.RawMessage{}
	var pmu sync.Mutex
	nextID := 1000.0
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 1<<20), 16<<20)
	for sc.Scan() {
		var m map[string]json.RawMessage
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		var method string
		json.Unmarshal(m["method"], &method)
		var id any
		json.Unmarshal(m["id"], &id)
		if method == "" {
			idNum, _ := id.(float64)
			pmu.Lock()
			ch := permissionAnswers[idNum]
			pmu.Unlock()
			if ch != nil {
				ch <- m["result"]
			}
			continue
		}
		switch method {
		case "initialize":
			write(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"protocolVersion": 1}})
		case "session/new":
			fmt.Fprintf(os.Stderr, "[session/create] sessionId=%s phase=validate-cwd\n", fakeSessionID)
			write(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"sessionId": fakeSessionID}})
		case "session/resume", "session/set_mode":
			write(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
		case "session/cancel":
			select {
			case cancelled <- struct{}{}:
			default:
			}
		case "session/prompt":
			var params struct {
				Prompt []struct {
					Text string `json:"text"`
				} `json:"prompt"`
			}
			json.Unmarshal(m["params"], &params)
			text := params.Prompt[0].Text
			go func(id any, text string) {
				write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": fakeSessionID, "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": "ok"}}}})
				stop := "end_turn"
				switch {
				case strings.Contains(text, "slow"):
					<-cancelled
					stop = "cancelled"
				case strings.Contains(text, "permission"):
					pmu.Lock()
					nextID++
					pid := nextID
					ch := make(chan json.RawMessage, 1)
					permissionAnswers[pid] = ch
					pmu.Unlock()
					write(map[string]any{"jsonrpc": "2.0", "id": pid, "method": "session/request_permission", "params": map[string]any{
						"sessionId": fakeSessionID,
						"toolCall":  map[string]any{"toolCallId": "t1", "title": "Write a.txt", "rawInput": map[string]string{"file_path": "/tmp/a.txt"}},
						"options":   []map[string]string{{"optionId": "allow", "name": "Yes", "kind": "allow_once"}, {"optionId": "reject", "name": "No", "kind": "reject_once"}},
					}})
					answer := <-ch
					fmt.Fprintf(os.Stderr, "permission answer %s\n", answer)
					if strings.Contains(string(answer), "reject") || strings.Contains(string(answer), "cancelled") {
						stop = "cancelled"
					}
				}
				write(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"stopReason": stop}})
			}(id, text)
		default:
			write(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32601, "message": "no"}})
		}
	}
}

func startFake(t *testing.T, req StartRequest) (*Supervisor, Paths, chan error) {
	t.Helper()
	home, err := os.MkdirTemp("", "acp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	paths := Paths{Home: home}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	sup := &Supervisor{Paths: paths, Command: []string{exe}, Env: append(os.Environ(), "ENT_ACP_FAKE_AGENT=1"), Confirm: 50 * time.Millisecond}
	if req.Cwd == "" {
		req.Cwd = home
	}
	announced := make(chan string, 1)
	done := make(chan error, 1)
	go func() { done <- sup.Run(req, func(sid string) { announced <- sid }) }()
	select {
	case sid := <-announced:
		want := fakeSessionID
		if req.Resume != "" {
			want = req.Resume
		}
		if sid != want {
			t.Fatalf("announced %q, want %q", sid, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no session id announced")
	}
	waitFor(t, func() bool {
		st, live := paths.Live(fakeSessionID)
		return live && st.Status != StatusStarting
	})
	t.Cleanup(func() {
		sup.Stop()
		<-done
	})
	return sup, paths, done
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("condition not reached")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func status(paths Paths) string {
	st, _ := paths.ReadState(fakeSessionID)
	return st.Status
}

func TestPromptRunsOneTurnAndReturnsToIdle(t *testing.T) {
	_, paths, _ := startFake(t, StartRequest{})
	if !paths.UsesACP(fakeSessionID) {
		t.Fatal("engine marker missing")
	}
	res, handled := paths.Deliver(api.DeliverRequest{ClaudeID: fakeSessionID, MessageID: "m1", Text: "hello"})
	if !handled || res.Result != api.DeliverDelivered || res.Route != "acp" {
		t.Fatalf("deliver = %+v handled=%v", res, handled)
	}
	waitFor(t, func() bool { return status(paths) == StatusIdle })
	st, _ := paths.ReadState(fakeSessionID)
	if st.StopReason != "end_turn" || st.TurnFirstAt == nil || st.TurnEndedAt == nil {
		t.Fatalf("state after turn = %+v", st)
	}
	again, _ := paths.Deliver(api.DeliverRequest{ClaudeID: fakeSessionID, MessageID: "m1", Text: "hello"})
	if again.Result != api.DeliverDelivered {
		t.Fatalf("repeated delivery = %+v", again)
	}
}

func TestBusyTurnMakesDeliveryWaitAndInterruptCancelsIt(t *testing.T) {
	_, paths, _ := startFake(t, StartRequest{Prompt: "slow work", MessageID: "first"})
	waitFor(t, func() bool { return status(paths) == StatusBusy })
	res, _ := paths.Deliver(api.DeliverRequest{ClaudeID: fakeSessionID, MessageID: "second", Text: "next"})
	if res.Result != api.DeliverWait || res.Reason != "Claude is working" {
		t.Fatalf("delivery while busy = %+v", res)
	}
	res, _ = paths.Deliver(api.DeliverRequest{ClaudeID: fakeSessionID, MessageID: "second", Text: "next", Interrupt: true})
	if res.Result != api.DeliverDelivered {
		t.Fatalf("interrupt and send = %+v", res)
	}
	waitFor(t, func() bool { return status(paths) == StatusIdle })
	st, _ := paths.ReadState(fakeSessionID)
	if st.TurnMessageID != "second" || st.StopReason != "end_turn" {
		t.Fatalf("state after interrupt = %+v", st)
	}
}

func TestPermissionRequestWaitsForAnAnswer(t *testing.T) {
	_, paths, _ := startFake(t, StartRequest{Prompt: "needs permission", MessageID: "p"})
	waitFor(t, func() bool { return status(paths) == StatusWaiting })
	st, _ := paths.ReadState(fakeSessionID)
	prompt := SessionPromptFor(st)
	if prompt.Question != "Allow Write a.txt?" || len(prompt.Options) != 2 || prompt.Options[0].Keys[0] != "1" || prompt.Body[0] != "/tmp/a.txt" {
		t.Fatalf("prompt = %+v", prompt)
	}
	line := []byte(`{"pid":1,"sessionId":"` + fakeSessionID + `","status":"busy"}`)
	var overlaid map[string]string
	json.Unmarshal(paths.Overlay(line), &overlaid)
	if overlaid["status"] != "waiting" || overlaid["engine"] != "acp" || overlaid["waitingFor"] != "permission: Write a.txt" {
		t.Fatalf("overlay = %v", overlaid)
	}
	if res, _ := paths.Deliver(api.DeliverRequest{ClaudeID: fakeSessionID, MessageID: "q", Text: "x"}); res.Reason != "Claude is waiting for permission" {
		t.Fatalf("delivery while asking = %+v", res)
	}
	if err := paths.PressKeys(fakeSessionID, []string{"1"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return status(paths) == StatusIdle })
	if st, _ := paths.ReadState(fakeSessionID); st.StopReason != "end_turn" {
		t.Fatalf("allowed turn ended with %q", st.StopReason)
	}
	if err := paths.PressKeys(fakeSessionID, []string{"1"}); err == nil {
		t.Fatal("answering with no open question should fail")
	}
}

func TestEscapeRejectsAPermission(t *testing.T) {
	_, paths, _ := startFake(t, StartRequest{Prompt: "needs permission", MessageID: "p"})
	waitFor(t, func() bool { return status(paths) == StatusWaiting })
	if err := paths.PressKeys(fakeSessionID, []string{"Escape"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return status(paths) == StatusIdle })
	if st, _ := paths.ReadState(fakeSessionID); st.StopReason != "cancelled" {
		t.Fatalf("rejected turn ended with %q", st.StopReason)
	}
}

func TestStopKeepsEngineAndForgetDropsIt(t *testing.T) {
	sup, paths, done := startFake(t, StartRequest{})
	st, _ := paths.ReadState(fakeSessionID)
	st.PID = os.Getpid()
	if _, err := paths.Send(fakeSessionID, Command{Op: "stop"}, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
		done <- nil
	case <-time.After(10 * time.Second):
		t.Fatal("supervisor did not stop")
	}
	_ = sup
	if status(paths) != StatusStopped {
		t.Fatalf("status after stop = %q", status(paths))
	}
	if !paths.UsesACP(fakeSessionID) {
		t.Fatal("stop should keep the engine")
	}
	if _, err := paths.Send(fakeSessionID, Command{Op: "status"}, time.Second); err != ErrNotRunning {
		t.Fatalf("send after stop = %v", err)
	}
	paths.Stop(fakeSessionID, true)
	if paths.UsesACP(fakeSessionID) {
		t.Fatal("forget should drop the engine")
	}
}

func TestResumeKeepsTheSessionID(t *testing.T) {
	_, paths, _ := startFake(t, StartRequest{Resume: fakeSessionID})
	if st, live := paths.Live(fakeSessionID); !live || st.Status != StatusIdle {
		t.Fatalf("resumed state = %+v live=%v", st, live)
	}
}

func TestOverlayLeavesTerminalSessionsAlone(t *testing.T) {
	paths := Paths{Home: t.TempDir()}
	line := []byte(`{"pid":1,"sessionId":"` + fakeSessionID + `","status":"busy"}`)
	if got := paths.Overlay(line); string(got) != string(line) {
		t.Fatalf("overlay changed a terminal session: %s", got)
	}
	if _, handled := paths.Deliver(api.DeliverRequest{ClaudeID: fakeSessionID, MessageID: "m", Text: "x"}); handled {
		t.Fatal("deliver should leave terminal sessions to claudelive")
	}
}

func TestASecondSupervisorForTheSameSessionRefusesToRun(t *testing.T) {
	_, paths, _ := startFake(t, StartRequest{Resume: fakeSessionID})
	exe, _ := os.Executable()
	second := &Supervisor{Paths: paths, Command: []string{exe}, Env: append(os.Environ(), "ENT_ACP_FAKE_AGENT=1")}
	done := make(chan error, 1)
	go func() { done <- second.Run(StartRequest{Cwd: paths.Home, Resume: fakeSessionID}, nil) }()
	select {
	case err := <-done:
		if err != ErrRunning {
			t.Fatalf("second supervisor = %v, want ErrRunning", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("second supervisor kept running")
	}
	if st, live := paths.Live(fakeSessionID); !live || st.Status != StatusIdle {
		t.Fatalf("first supervisor's state was disturbed: %+v live=%v", st, live)
	}
}
