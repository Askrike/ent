package claudelive

import (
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
