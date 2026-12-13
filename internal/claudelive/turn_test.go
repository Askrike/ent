package claudelive

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
)

func turnEnded(h *harness, at time.Time) {
	h.m.appendEntry(map[string]any{"type": "assistant", "timestamp": at.Add(-time.Second).UTC(), "message": map[string]any{"role": "assistant", "content": "done"}})
	h.m.appendEntry(map[string]any{"type": "system", "subtype": "turn_duration", "pendingBackgroundAgentCount": 1, "timestamp": at.UTC()})
	h.m.appendEntry(map[string]any{"type": "last-prompt", "timestamp": at.UTC()})
}

func TestBusyWithOnlyABackgroundAgentLeftTakesTheMessage(t *testing.T) {
	h := newHarness(t, "busy")
	turnEnded(h, time.Now().Add(-30*time.Second))
	expect(t, h.deliver(request("person", "p1")), api.DeliverDelivered, "paste", "paste-1")
}

func TestInterruptDoesNotEscapeAFinishedTurn(t *testing.T) {
	h := newHarness(t, "busy")
	turnEnded(h, time.Now().Add(-30*time.Second))
	req := request("person", "p1")
	req.Interrupt = true
	expect(t, h.deliver(req), api.DeliverDelivered, "paste", "paste-1")
	if h.term.escapes != 0 {
		t.Fatalf("escapes %d", h.term.escapes)
	}
}

func TestBusyAfterANewPromptStillWaits(t *testing.T) {
	h := newHarness(t, "busy")
	turnEnded(h, time.Now().Add(-30*time.Second))
	h.m.appendEntry(map[string]any{"type": "user", "timestamp": time.Now().UTC(), "message": map[string]any{"role": "user", "content": "next"}})
	got := h.deliver(request("person", "p1"))
	if got.Result != api.DeliverWait || got.Reason != ReasonWorking {
		t.Fatalf("got %+v", got)
	}
}

func TestTurnEndOlderThanTheBusyStatusStillWaits(t *testing.T) {
	h := newHarness(t, "busy")
	turnEnded(h, time.Now().Add(-2*time.Minute))
	got := h.deliver(request("person", "p1"))
	if got.Result != api.DeliverWait {
		t.Fatalf("got %+v", got)
	}
}

func TestLastTurnEndIgnoresSidechainAndBookkeeping(t *testing.T) {
	at := time.Date(2026, 12, 11, 23, 35, 1, 0, time.UTC)
	tail := strings.Join([]string{
		`{"type":"system","subtype":"turn_duration","timestamp":"2026-12-11T23:35:01Z"}`,
		`{"type":"assistant","isSidechain":true,"timestamp":"2026-12-11T23:36:00Z"}`,
		`{"type":"file-history-snapshot"}`,
		`{"type":"queue-operation","operation":"dequeue"}`,
		`not json`,
	}, "\n")
	got, ok := LastTurnEnd([]byte(tail))
	if !ok || !got.Equal(at) {
		t.Fatalf("got %v %v", got, ok)
	}
	if _, ok := LastTurnEnd([]byte(tail + "\n" + `{"type":"queue-operation","operation":"enqueue"}`)); ok {
		t.Fatal("an enqueued prompt counts as a turn in progress")
	}
}

func TestSessionLineReportsAFinishedTurnAsIdleAndKeepsOtherFields(t *testing.T) {
	h := newHarness(t, "busy")
	ended := time.Now().Add(-30 * time.Second).Truncate(time.Millisecond)
	turnEnded(h, ended)
	line, err := h.m.env.SessionLine(h.m.env.SessionFile(claudePID))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(line, &got); err != nil {
		t.Fatal(err)
	}
	if got["status"] != "idle" || int64(got["statusUpdatedAt"].(float64)) != ended.UnixMilli() || got["tmux"] != "bat-11111111:@0.%0" {
		t.Fatalf("got %s", line)
	}
}

func TestSessionLineLeavesARealTurnBusy(t *testing.T) {
	h := newHarness(t, "busy")
	line, err := h.m.env.SessionLine(h.m.env.SessionFile(claudePID))
	if err != nil || !strings.Contains(string(line), `"status":"busy"`) {
		t.Fatalf("got %s %v", line, err)
	}
}

func TestLastTurnEndAfterAnInterrupt(t *testing.T) {
	tail := strings.Join([]string{
		`{"type":"assistant","timestamp":"2026-12-11T23:44:49Z","message":{"role":"assistant","content":[{"type":"tool_use"}]}}`,
		`{"type":"user","timestamp":"2026-12-11T23:45:03Z","message":{"role":"user","content":[{"type":"tool_result","content":"The user doesn't want to proceed"}]}}`,
		`{"type":"user","timestamp":"2026-12-11T23:45:03.15Z","message":{"role":"user","content":[{"type":"text","text":"[Request interrupted by user for tool use]"}]}}`,
		`{"type":"tools-used"}`,
		`{"type":"queue-operation","operation":"enqueue","timestamp":"2026-12-11T23:49:19Z"}`,
		`{"type":"queue-operation","operation":"remove","timestamp":"2026-12-11T23:49:24Z"}`,
	}, "\n")
	got, ok := LastTurnEnd([]byte(tail))
	if !ok || !got.Equal(time.Date(2026, 12, 11, 23, 45, 3, 150e6, time.UTC)) {
		t.Fatalf("got %v %v", got, ok)
	}
}

func TestAnsweredQuestionReadsAsWorkingBeforeClaudeUpdatesItsStatus(t *testing.T) {
	h := newHarness(t, "waiting")
	h.m.appendEntry(map[string]any{"type": "assistant", "timestamp": time.Now().Add(-2 * time.Minute).UTC(), "message": map[string]any{"role": "assistant", "content": "asking"}})
	answeredAt := time.Now().Add(-time.Second).UTC().Truncate(time.Millisecond)
	h.m.appendEntry(map[string]any{"type": "user", "timestamp": answeredAt, "message": map[string]any{"role": "user", "content": "Blue"}})
	s, err := h.m.env.Session(claudePID)
	if err != nil {
		t.Fatal(err)
	}
	got := h.m.env.AtPrompt(s)
	if got.Status != "busy" || !got.StatusSince().Equal(answeredAt) {
		t.Fatalf("got %+v", got)
	}
	if r := h.deliver(request("person", "p1")); r.Result != api.DeliverWait || r.Reason != ReasonWorking {
		t.Fatalf("deliver %+v", r)
	}
}

func TestStillWaitingWhenNothingFollowsTheQuestion(t *testing.T) {
	h := newHarness(t, "waiting")
	h.m.appendEntry(map[string]any{"type": "user", "timestamp": time.Now().Add(-2 * time.Minute).UTC(), "message": map[string]any{"role": "user", "content": "ask me"}})
	h.m.appendEntry(map[string]any{"type": "assistant", "timestamp": time.Now().Add(-90 * time.Second).UTC(), "message": map[string]any{"role": "assistant", "content": "asking"}})
	s, _ := h.m.env.Session(claudePID)
	if got := h.m.env.AtPrompt(s); got.Status != "waiting" {
		t.Fatalf("got %+v", got)
	}
}

func TestMetaRecordsDoNotAnswerAQuestion(t *testing.T) {
	since := time.Date(2026, 12, 12, 4, 0, 0, 0, time.UTC)
	tail := []byte(`{"type":"assistant","timestamp":"2026-12-12T03:59:59Z"}` + "\n" + `{"type":"user","isMeta":true,"timestamp":"2026-12-12T04:00:02Z"}` + "\n")
	if _, ok := AnsweredAfter(tail, since); ok {
		t.Fatal("a meta record counted as the answer")
	}
	tail = append(tail, []byte(`{"type":"user","timestamp":"2026-12-12T04:00:03Z","message":{"content":[{"type":"tool_result"}]}}`+"\n")...)
	if at, ok := AnsweredAfter(tail, since); !ok || !at.Equal(since.Add(3*time.Second)) {
		t.Fatalf("answer not seen: %v %v", at, ok)
	}
}

func TestWaitingReadsAsIdleOnceTheDialogClosedByItself(t *testing.T) {
	h := newHarness(t, "waiting")
	env := h.m.env
	env.Screen = func(pane string) (string, error) {
		if pane != "%0" {
			t.Fatalf("captured %q", pane)
		}
		return emptyPane, nil
	}
	s, _ := env.Session(claudePID)
	if got := env.AtPrompt(s); got.Status != "idle" || got.WaitingFor != "" || !got.StatusSince().Equal(s.StatusSince()) {
		t.Fatalf("got %+v", got)
	}
	env.Screen = func(string) (string, error) {
		return "Select model\n❯ 1. Default\n  2. Opus\nEnter to confirm · Esc to cancel\n", nil
	}
	if got := env.AtPrompt(s); got.Status != "waiting" {
		t.Fatalf("an open dialog read as idle: %+v", got)
	}
}
