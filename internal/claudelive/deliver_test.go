package claudelive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
)

const (
	claudeID   = "11111111-2222-3333-4444-555555555555"
	claudePID  = 4242
	emptyPane  = "──────────────────────────────\n❯ \x1b[2mTry \"fix typecheck errors\"\x1b[0m\n──────────────────────────────\n"
	draftPane  = "──────────────────────────────\n❯ half typed\n──────────────────────────────\n"
	transcript = "-home-user-work/" + claudeID + ".jsonl"
)

type fakeTerminal struct {
	m        *fakeMachine
	screen   string
	attached bool
	pastes   []string
	escapes  int
	onEscape func()
	silent   bool
}

func (f *fakeTerminal) Capture(context.Context, string) (string, error) { return f.screen, nil }
func (f *fakeTerminal) Attached(context.Context, string) (bool, error)  { return f.attached, nil }

func (f *fakeTerminal) Paste(_ context.Context, _ string, text string) error {
	f.pastes = append(f.pastes, text)
	if !f.silent {
		f.m.appendEntry(map[string]any{"type": "user", "promptId": fmt.Sprintf("paste-%d", len(f.pastes)), "timestamp": time.Now().UTC(), "message": map[string]any{"role": "user", "content": text}})
	}
	return nil
}

func (f *fakeTerminal) Escape(context.Context, string) error {
	f.escapes++
	if f.onEscape != nil {
		f.onEscape()
	}
	return nil
}

func (m *fakeMachine) appendEntry(e map[string]any) {
	path := filepath.Join(m.env.Home, ".claude", "projects", transcript)
	os.MkdirAll(filepath.Dir(path), 0o755)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		m.t.Fatal(err)
	}
	defer f.Close()
	b, _ := json.Marshal(e)
	f.Write(append(b, '\n'))
}

func (m *fakeMachine) claudeStatus(status string, since time.Time) {
	m.session(claudePID, fmt.Sprintf(`{"pid":%d,"sessionId":%q,"status":%q,"tmux":"ent-11111111:@0.%%0","statusUpdatedAt":%d}`, claudePID, claudeID, status, since.UnixMilli()))
}

type harness struct {
	m      *fakeMachine
	term   *fakeTerminal
	pushes []ChannelPush
	d      *Deliverer
	pushOK bool
	absorb bool
}

func newHarness(t *testing.T, status string) *harness {
	m := newFakeMachine(t)
	m.process(claudePID, 1, "claude")
	m.claudeStatus(status, time.Now().Add(-time.Minute))
	m.write(m.env.ChannelSocket(claudePID), "")
	h := &harness{m: m, term: &fakeTerminal{m: m, screen: emptyPane}, pushOK: true}
	h.d = &Deliverer{
		Env:  m.env,
		Term: h.term,
		Push: func(socket string, p ChannelPush) error {
			if socket != m.env.ChannelSocket(claudePID) {
				t.Fatalf("pushed to %s", socket)
			}
			if !h.pushOK {
				return errors.New("connection refused")
			}
			h.pushes = append(h.pushes, p)
			tag := fmt.Sprintf("<channel source=\"plugin:ent:ent\" msg_id=%q kind=%q>\n%s\n</channel>", p.Meta.MsgID, p.Meta.Kind, p.Content)
			if h.absorb {
				m.appendEntry(map[string]any{"type": "attachment", "timestamp": time.Now().UTC(), "attachment": map[string]any{"type": "queued_command", "prompt": tag}})
			} else {
				m.appendEntry(map[string]any{"type": "user", "isMeta": true, "promptId": "chan-" + p.Meta.MsgID, "timestamp": time.Now().UTC(), "message": map[string]any{"role": "user", "content": tag}})
			}
			return nil
		},
		Now:           time.Now,
		Poll:          5 * time.Millisecond,
		ConfirmWithin: 100 * time.Millisecond,
		IdleWithin:    500 * time.Millisecond,
		SeenWithin:    time.Minute,
	}
	return h
}

func request(kind, id string) api.DeliverRequest {
	return api.DeliverRequest{ClaudeID: claudeID, MessageID: id, Text: "do the thing", Kind: kind, Sender: "someone", Since: time.Now().Add(-time.Second)}
}

func (h *harness) deliver(req api.DeliverRequest) api.DeliverResult {
	return h.d.Deliver(context.Background(), req)
}

func expect(t *testing.T, got api.DeliverResult, result api.DeliverOutcome, route, prompt string) {
	t.Helper()
	if got.Result != result || got.Route != route || got.PromptID != prompt {
		t.Fatalf("got %+v, want %s route=%q prompt=%q", got, result, route, prompt)
	}
}

func TestRoutineGoesThroughTheChannelBesideADraft(t *testing.T) {
	h := newHarness(t, "idle")
	h.term.screen = draftPane
	req := request("routine", "m1")
	req.Routine = "nightly"
	expect(t, h.deliver(req), api.DeliverDelivered, "channel", "chan-m1")
	if len(h.term.pastes) != 0 || len(h.pushes) != 1 {
		t.Fatalf("pastes %v pushes %v", h.term.pastes, h.pushes)
	}
	want := ChannelMeta{MsgID: "m1", Kind: "routine", Sender: "someone", Routine: "nightly"}
	if h.pushes[0].Meta != want || h.pushes[0].Content != "do the thing" {
		t.Fatalf("pushed %+v", h.pushes[0])
	}
}

func TestBackgroundShellDoesNotHoldBackDelivery(t *testing.T) {
	h := newHarness(t, "shell")
	expect(t, h.deliver(request("routine", "m1")), api.DeliverDelivered, "channel", "chan-m1")
	expect(t, h.deliver(request("person", "p1")), api.DeliverDelivered, "paste", "paste-1")
}

func TestSameMessageIsPushedOnce(t *testing.T) {
	h := newHarness(t, "idle")
	expect(t, h.deliver(request("routine", "m1")), api.DeliverDelivered, "channel", "chan-m1")
	expect(t, h.deliver(request("routine", "m1")), api.DeliverDelivered, "", "chan-m1")
	if len(h.pushes) != 1 {
		t.Fatalf("pushed %d times", len(h.pushes))
	}
}

func TestPersonIntoAnEmptyDetachedBoxIsPasted(t *testing.T) {
	h := newHarness(t, "idle")
	expect(t, h.deliver(request("person", "p1")), api.DeliverDelivered, "paste", "paste-1")
	if len(h.pushes) != 0 || len(h.term.pastes) != 1 {
		t.Fatalf("pastes %v pushes %v", h.term.pastes, h.pushes)
	}
	expect(t, h.deliver(request("person", "p1")), api.DeliverDelivered, "", "paste-1")
	if len(h.term.pastes) != 1 {
		t.Fatal("pasted twice")
	}
}

func TestPersonBesideAnAttachedTerminalGoesThroughTheChannel(t *testing.T) {
	h := newHarness(t, "idle")
	h.term.attached = true
	expect(t, h.deliver(request("person", "p1")), api.DeliverDelivered, "channel", "chan-p1")
}

func TestClaudeStartedWithoutChannelsGetsThePasteEvenWithASocket(t *testing.T) {
	h := newHarness(t, "idle")
	h.term.attached = true
	h.m.write(filepath.Join(h.m.env.Proc, fmt.Sprint(claudePID), "cmdline"), "claude\x00--model\x00opus\x00")
	expect(t, h.deliver(request("person", "p1")), api.DeliverDelivered, "paste", "paste-1")
	if len(h.pushes) != 0 {
		t.Fatal("pushed to a channel Claude does not listen to")
	}
}

func TestBusyWaits(t *testing.T) {
	h := newHarness(t, "busy")
	got := h.deliver(request("person", "p1"))
	if got.Result != api.DeliverWait || got.Reason != ReasonWorking || got.PID != claudePID {
		t.Fatalf("got %+v", got)
	}
	if len(h.pushes)+len(h.term.pastes)+h.term.escapes != 0 {
		t.Fatal("touched a busy session")
	}
}

func TestInterruptEscapesThenDelivers(t *testing.T) {
	h := newHarness(t, "busy")
	h.term.onEscape = func() { h.m.claudeStatus("idle", time.Now().Add(-1500*time.Millisecond)) }
	req := request("person", "p1")
	req.Interrupt = true
	expect(t, h.deliver(req), api.DeliverDelivered, "paste", "paste-1")
	if h.term.escapes != 1 {
		t.Fatalf("escapes %d", h.term.escapes)
	}
}

func TestInterruptSettlesAFreshIdle(t *testing.T) {
	h := newHarness(t, "busy")
	h.term.onEscape = func() { h.m.claudeStatus("idle", time.Now()) }
	req := request("routine", "r1")
	req.Interrupt = true
	expect(t, h.deliver(req), api.DeliverDelivered, "channel", "chan-r1")
}

func TestNotRunning(t *testing.T) {
	h := newHarness(t, "idle")
	req := request("routine", "m1")
	req.ClaudeID = "someone-else"
	if got := h.deliver(req); got.Result != api.DeliverNotRunning {
		t.Fatalf("got %+v", got)
	}
}

func TestAbsorbedIntoARunningTurn(t *testing.T) {
	h := newHarness(t, "idle")
	h.absorb = true
	expect(t, h.deliver(request("routine", "m1")), api.DeliverAbsorbed, "channel", "")
	expect(t, h.deliver(request("routine", "m1")), api.DeliverAbsorbed, "", "")
	if len(h.pushes) != 1 {
		t.Fatalf("pushed %d times", len(h.pushes))
	}
}

func TestDeadChannelFallsBackToPasteOnlyIntoAnEmptyBox(t *testing.T) {
	h := newHarness(t, "idle")
	h.pushOK = false
	expect(t, h.deliver(request("routine", "m1")), api.DeliverDelivered, "paste", "paste-1")

	h = newHarness(t, "idle")
	h.pushOK = false
	h.term.screen = draftPane
	got := h.deliver(request("routine", "m1"))
	if got.Result != api.DeliverWait || got.Reason != ReasonDraft || len(h.term.pastes) != 0 {
		t.Fatalf("got %+v pastes %v", got, h.term.pastes)
	}
}

func TestNoChannelSocketNeverTypesIntoADraft(t *testing.T) {
	h := newHarness(t, "idle")
	os.Remove(h.m.env.ChannelSocket(claudePID))
	h.term.screen = draftPane
	got := h.deliver(request("person", "p1"))
	if got.Result != api.DeliverWait || got.Reason != ReasonDraft || len(h.term.pastes)+len(h.pushes) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestUnconfirmedWaits(t *testing.T) {
	h := newHarness(t, "idle")
	h.term.silent = true
	got := h.deliver(request("person", "p1"))
	if got.Result != api.DeliverWait || got.Reason != ReasonUnconfirmed || got.Route != "paste" {
		t.Fatalf("got %+v", got)
	}
}

func TestUnconfirmedPasteIsNeverTypedTwice(t *testing.T) {
	h := newHarness(t, "idle")
	h.term.silent = true
	req := request("person", "p1")
	req.Interrupt = true
	h.deliver(req)
	h.m.claudeStatus("busy", time.Now())
	got := h.deliver(req)
	if got.Result != api.DeliverWait || got.Reason != ReasonUnconfirmed || len(h.term.pastes) != 1 || h.term.escapes != 0 {
		t.Fatalf("got %+v after %d pastes and %d escapes", got, len(h.term.pastes), h.term.escapes)
	}
	h.d.SeenWithin = 0
	got = h.deliver(req)
	if got.Result != api.DeliverUnseen || got.Reason != ReasonUnseen || len(h.term.pastes) != 1 {
		t.Fatalf("got %+v after %d pastes", got, len(h.term.pastes))
	}
}

func TestLatePasteEntryStillConfirms(t *testing.T) {
	h := newHarness(t, "idle")
	h.term.silent = true
	req := request("person", "p1")
	h.deliver(req)
	h.m.appendEntry(map[string]any{"type": "user", "promptId": "late", "timestamp": time.Now().UTC(), "message": map[string]any{"role": "user", "content": "<pasted_content id=\"x\">\n" + req.Text + "\n</pasted_content id=\"x\">"}})
	h.d.SeenWithin = 0
	expect(t, h.deliver(req), api.DeliverDelivered, "", "late")
}

func TestValidateDeliver(t *testing.T) {
	if ValidateDeliver(api.DeliverRequest{ClaudeID: "a", MessageID: "b", Text: "c"}) != nil {
		t.Fatal("valid request refused")
	}
	for _, r := range []api.DeliverRequest{{MessageID: "b", Text: "c"}, {ClaudeID: "a", Text: "c"}, {ClaudeID: "a", MessageID: "b"}} {
		if ValidateDeliver(r) == nil {
			t.Fatalf("accepted %+v", r)
		}
	}
}

func TestNothingIsTypedWhileClaudeIsStartingTheTurnItWasJustGiven(t *testing.T) {
	h := newHarness(t, "idle")
	expect(t, h.deliver(request("person", "p1")), api.DeliverDelivered, "paste", "paste-1")
	second := request("person", "p2")
	second.Text = "one more thing"
	got := h.deliver(second)
	if got.Result != api.DeliverWait || got.Reason != ReasonWorking || len(h.term.pastes) != 1 {
		t.Fatalf("got %+v after %d pastes", got, len(h.term.pastes))
	}
	h.m.appendEntry(map[string]any{"type": "assistant", "timestamp": time.Now().UTC(), "message": map[string]any{"role": "assistant", "content": "done"}})
	h.m.appendEntry(map[string]any{"type": "system", "subtype": "turn_duration", "timestamp": time.Now().UTC()})
	expect(t, h.deliver(second), api.DeliverDelivered, "paste", "paste-2")
}

func TestAPromptClaudeNeverStartedDoesNotBlockForever(t *testing.T) {
	tail := []byte(`{"type":"user","timestamp":"2026-12-17T03:00:00Z","message":{"role":"user","content":"hello"}}`)
	at := time.Date(2026, 12, 17, 3, 0, 0, 0, time.UTC)
	if !PromptAwaitingTurn(tail, at.Add(5*time.Second)) {
		t.Fatal("a fresh prompt was not seen as a starting turn")
	}
	if PromptAwaitingTurn(tail, at.Add(2*time.Minute)) {
		t.Fatal("an old unanswered prompt still blocks delivery")
	}
	local := []byte(`{"type":"user","timestamp":"2026-12-17T03:00:00Z","message":{"role":"user","content":"<command-name>/context</command-name>"}}
{"type":"user","timestamp":"2026-12-17T03:00:00Z","message":{"role":"user","content":"<local-command-stdout>ctx</local-command-stdout>"}}`)
	if PromptAwaitingTurn(local, at.Add(time.Second)) {
		t.Fatal("a local command that already printed its output looks like a starting turn")
	}
}

func TestAnOpenTurnIsTypedIntoOnlyOnceTheTranscriptShowsItEnded(t *testing.T) {
	h := newHarness(t, "idle")
	h.m.appendEntry(map[string]any{"type": "user", "timestamp": time.Now().Add(-2 * time.Minute).UTC(), "message": map[string]any{"role": "user", "content": "S0"}})
	h.m.appendEntry(map[string]any{"type": "assistant", "timestamp": time.Now().UTC(), "message": map[string]any{"role": "assistant", "content": "working"}})
	req := request("person", "p1")
	req.TurnOpen = true
	got := h.deliver(req)
	if got.Result != api.DeliverWait || got.Reason != ReasonTurnEnding || len(h.term.pastes) != 0 {
		t.Fatalf("got %+v", got)
	}
	h.m.appendEntry(map[string]any{"type": "system", "subtype": "turn_duration", "timestamp": time.Now().UTC()})
	expect(t, h.deliver(req), api.DeliverDelivered, "paste", "paste-1")
}

func TestInterruptAndSendTypesRightAfterClaudeStops(t *testing.T) {
	h := newHarness(t, "busy")
	h.term.onEscape = func() { h.m.claudeStatus("idle", time.Now()) }
	req := request("person", "p1")
	req.Interrupt = true
	began := time.Now()
	expect(t, h.deliver(req), api.DeliverDelivered, "paste", "paste-1")
	if took := time.Since(began); took >= SettleTime {
		t.Fatalf("waited %v after Claude stopped before typing", took)
	}
}
