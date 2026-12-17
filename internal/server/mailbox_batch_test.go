package server

import (
	"errors"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/claudelive"
	"github.com/Askrike/ent/internal/store"
)

type fakeDeliverer struct {
	requests []api.DeliverRequest
	answer   api.DeliverResult
}

func (f *fakeDeliverer) deliver(req api.DeliverRequest) (api.DeliverResult, error) {
	f.requests = append(f.requests, req)
	return f.answer, nil
}

func (f *fakeDeliverer) last(t *testing.T) api.DeliverRequest {
	t.Helper()
	if len(f.requests) == 0 {
		t.Fatal("nothing was delivered")
	}
	return f.requests[len(f.requests)-1]
}

func mailboxFixture(t *testing.T) (*Server, store.SessionRecord, *fakeDeliverer) {
	t.Helper()
	s := newTestServer(t)
	addMetaNode(t, s)
	alice := addUser(t, s, "alice", false)
	rec := addSizedSandbox(t, s, alice.ID, "sbmail", "node", api.SandboxRunning)
	sess, err := s.ensureSession(t.Context(), rec, confirmClaudeID)
	if err != nil {
		t.Fatal(err)
	}
	agent := &fakeDeliverer{answer: api.DeliverResult{Result: api.DeliverDelivered, Route: "paste", PromptID: "p-batch"}}
	s.deliverHook = agent.deliver
	return s, sess, agent
}

func queueMessage(t *testing.T, s *Server, sess store.SessionRecord, text string, kind api.MessageKind, source string) store.MessageRecord {
	t.Helper()
	m, err := s.enqueueMessage(t.Context(), sess, outgoing{text: text, kind: kind, source: source, author: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func busyOn(t *testing.T, s *Server, sess store.SessionRecord, promptID string) store.SessionRecord {
	t.Helper()
	if err := s.store.SetSessionTurn(t.Context(), sess.ID, promptID, "terminal", "", "work"); err != nil {
		t.Fatal(err)
	}
	return reload(t, s, sess)
}

func reload(t *testing.T, s *Server, sess store.SessionRecord) store.SessionRecord {
	t.Helper()
	fresh, err := s.store.Session(t.Context(), sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	return fresh
}

func statusOf(t *testing.T, s *Server, id string) store.MessageRecord {
	t.Helper()
	m, err := s.store.Message(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func deliverOnce(t *testing.T, s *Server, sess store.SessionRecord) {
	t.Helper()
	if _, _, err := s.deliverNext(t.Context(), sess.ID); err != nil {
		t.Fatal(err)
	}
}

func TestEverythingPeopleQueuedGoesAsOneTurnAndRoutinesKeepTheirOwn(t *testing.T) {
	s, sess, agent := mailboxFixture(t)
	busyOn(t, s, sess, "p-work")
	first := queueMessage(t, s, sess, "fix the header", api.KindPerson, "dashboard")
	routine := queueMessage(t, s, sess, "nightly check", api.KindRoutine, "routine")
	second := queueMessage(t, s, sess, "and the footer", api.KindPerson, "api")
	third := queueMessage(t, s, sess, "then run tests", api.KindPerson, "dashboard")
	s.store.SetSessionIdle(t.Context(), sess.ID, true)

	deliverOnce(t, s, sess)
	req := agent.last(t)
	if req.Text != "fix the header\n\nand the footer\n\nthen run tests" || req.MessageID != first.ID || req.Kind != string(api.KindPerson) || req.Interrupt {
		t.Fatalf("batch delivered as %+v", req)
	}
	for _, id := range []string{first.ID, second.ID, third.ID} {
		if m := statusOf(t, s, id); m.Status != api.MessageDelivered || m.PromptID != "p-batch" {
			t.Fatalf("%s is %s with prompt %q", m.Text, m.Status, m.PromptID)
		}
	}
	if m := statusOf(t, s, routine.ID); m.Status != api.MessagePending {
		t.Fatalf("routine message is %s", m.Status)
	}
	if fresh := reload(t, s, sess); fresh.TurnMessageID != first.ID || fresh.TurnPromptID != "p-batch" {
		t.Fatalf("turn %+v", fresh)
	}

	s.onTurnStopped(t.Context(), reload(t, s, sess), api.HookEvent{PromptID: "p-batch", LastAssistantMessage: "done"})
	for _, id := range []string{first.ID, second.ID, third.ID} {
		if m := statusOf(t, s, id); m.Status != api.MessageAnswered {
			t.Fatalf("%s is %s after the turn ended", m.Text, m.Status)
		}
	}

	agent.answer.PromptID = "p-routine"
	deliverOnce(t, s, sess)
	if req := agent.last(t); req.Text != "nightly check" || req.MessageID != routine.ID {
		t.Fatalf("routine delivered as %+v", req)
	}
}

func TestASlashCommandIsNeverMergedIntoOtherText(t *testing.T) {
	s, sess, agent := mailboxFixture(t)
	queueMessage(t, s, sess, "/compact", api.KindPerson, "dashboard")
	queueMessage(t, s, sess, "then continue", api.KindPerson, "dashboard")
	deliverOnce(t, s, sess)
	if req := agent.last(t); req.Text != "/compact" {
		t.Fatalf("delivered %q", req.Text)
	}
	agent.answer.PromptID = "p2"
	deliverOnce(t, s, sess)
	if req := agent.last(t); req.Text != "then continue" {
		t.Fatalf("delivered %q", req.Text)
	}
}

func TestInterruptAndSendStopsTheTurnRunningWhenPressed(t *testing.T) {
	s, sess, agent := mailboxFixture(t)
	sess = busyOn(t, s, sess, "p-long")
	queueMessage(t, s, sess, "stop, do this instead", api.KindPerson, "dashboard")
	queueMessage(t, s, sess, "and this", api.KindPerson, "dashboard")
	hurried, err := s.sendWaitingNow(t.Context(), sess)
	if err != nil || len(hurried) != 2 {
		t.Fatalf("hurried %d: %v", len(hurried), err)
	}
	deliverOnce(t, s, sess)
	req := agent.last(t)
	if !req.Interrupt || req.Text != "stop, do this instead\n\nand this" {
		t.Fatalf("delivered %+v", req)
	}
}

func TestInterruptAndSendNeverStopsATurnThatStartedAfterThePress(t *testing.T) {
	s, sess, agent := mailboxFixture(t)
	sess = busyOn(t, s, sess, "p-long")
	queueMessage(t, s, sess, "do this next", api.KindPerson, "dashboard")
	if _, err := s.sendWaitingNow(t.Context(), sess); err != nil {
		t.Fatal(err)
	}
	busyOn(t, s, sess, "p-routine-turn")
	agent.answer = api.DeliverResult{Result: api.DeliverWait, Reason: "Claude is working"}
	deliverOnce(t, s, sess)
	for _, req := range agent.requests {
		if req.Interrupt {
			t.Fatal("pressed Escape on a turn that began after Interrupt and send")
		}
	}
}

func TestSendNowAfterEntDeliveredTheQueuedBatchDoesNotEscape(t *testing.T) {
	s, sess, agent := mailboxFixture(t)
	busyOn(t, s, sess, "p-work")
	first := queueMessage(t, s, sess, "AAA", api.KindPerson, "dashboard")
	queueMessage(t, s, sess, "BBB", api.KindPerson, "dashboard")
	last := queueMessage(t, s, sess, "CCC", api.KindPerson, "dashboard")
	s.store.SetSessionIdle(t.Context(), sess.ID, true)
	deliverOnce(t, s, sess)
	if req := agent.last(t); req.MessageID != first.ID || req.Interrupt {
		t.Fatalf("batch %+v", req)
	}

	sess = reload(t, s, sess)
	if m := statusOf(t, s, last.ID); m.Status != api.MessageDelivered {
		t.Fatalf("CCC is %s", m.Status)
	}
	if hurried, _ := s.sendWaitingNow(t.Context(), sess); len(hurried) != 0 {
		t.Fatalf("hurried %d already delivered messages", len(hurried))
	}

	late := queueMessage(t, s, sess, "DDD", api.KindPerson, "dashboard")
	if _, err := s.sendWaitingNow(t.Context(), reload(t, s, sess)); err != nil {
		t.Fatal(err)
	}
	if m := statusOf(t, s, late.ID); m.Mode != api.DeliverInterrupt || m.InterruptTurn != "" {
		t.Fatalf("DDD recorded turn %q", m.InterruptTurn)
	}
	agent.answer = api.DeliverResult{Result: api.DeliverWait, Reason: "Claude is working"}
	asked := len(agent.requests)
	deliverOnce(t, s, sess)
	if len(agent.requests) != asked {
		t.Fatalf("asked Claude during the turn ent had just started from the queue: %+v", agent.last(t))
	}
	if m := statusOf(t, s, late.ID); m.Status != api.MessagePending {
		t.Fatalf("DDD is %s", m.Status)
	}
}

func TestSendingWithInterruptHurriesEverythingQueuedBeforeIt(t *testing.T) {
	s, sess, agent := mailboxFixture(t)
	sess = busyOn(t, s, sess, "p-long")
	queueMessage(t, s, sess, "queued earlier", api.KindPerson, "dashboard")
	if _, err := s.enqueueMessage(t.Context(), sess, outgoing{text: "now please", mode: api.DeliverInterrupt, kind: api.KindPerson, source: "api", author: "alice"}); err != nil {
		t.Fatal(err)
	}
	deliverOnce(t, s, sess)
	if req := agent.last(t); !req.Interrupt || req.Text != "queued earlier\n\nnow please" {
		t.Fatalf("delivered %+v", req)
	}
}

func TestABatchClaudeMayHaveSeenIsFrozenAndCannotBeCancelled(t *testing.T) {
	s, sess, agent := mailboxFixture(t)
	first := queueMessage(t, s, sess, "first", api.KindPerson, "dashboard")
	agent.answer = api.DeliverResult{Result: api.DeliverWait, Route: "paste", Reason: "not confirmed yet"}
	deliverOnce(t, s, sess)
	held := statusOf(t, s, first.ID)
	if held.Status != api.MessageDelivering {
		t.Fatalf("pasted message is %s", held.Status)
	}
	if ok, err := s.cancelMessage(t.Context(), held, "cancelled by you"); err != nil || ok {
		t.Fatalf("cancelled a message Claude may have: %v %v", ok, err)
	}
	if got := tooLateToCancel(held.Status); got != "Claude already has this message" {
		t.Fatalf("too late says %q", got)
	}
	queueMessage(t, s, sess, "second", api.KindPerson, "dashboard")
	deliverOnce(t, s, sess)
	if req := agent.last(t); req.Text != "first" || req.MessageID != first.ID {
		t.Fatalf("frozen batch changed: %+v", req)
	}
}

func TestABatchNothingWasTypedForStaysOpenForNewMessages(t *testing.T) {
	s, sess, agent := mailboxFixture(t)
	first := queueMessage(t, s, sess, "first", api.KindPerson, "dashboard")
	agent.answer = api.DeliverResult{Result: api.DeliverWait, Reason: "Claude is working"}
	deliverOnce(t, s, sess)
	if m := statusOf(t, s, first.ID); m.Status != api.MessagePending || m.StateDetail != "Claude is working" {
		t.Fatalf("waiting message is %s (%q)", m.Status, m.StateDetail)
	}
	second := queueMessage(t, s, sess, "second", api.KindPerson, "dashboard")
	if ok, err := s.cancelMessage(t.Context(), statusOf(t, s, second.ID), "cancelled by you"); err != nil || !ok {
		t.Fatalf("could not cancel a waiting message: %v %v", ok, err)
	}
	queueMessage(t, s, sess, "third", api.KindPerson, "dashboard")
	deliverOnce(t, s, sess)
	if req := agent.last(t); req.Text != "first\n\nthird" {
		t.Fatalf("delivered %q", req.Text)
	}
}

func TestTheSubmitHookConfirmsAWholeBatch(t *testing.T) {
	s, sess, agent := mailboxFixture(t)
	first := queueMessage(t, s, sess, "one", api.KindPerson, "dashboard")
	second := queueMessage(t, s, sess, "two", api.KindPerson, "dashboard")
	agent.answer = api.DeliverResult{Result: api.DeliverWait, Route: "paste", Reason: "not confirmed yet"}
	deliverOnce(t, s, sess)
	s.onPromptSubmitted(t.Context(), reload(t, s, sess), api.HookEvent{Prompt: "one\n\ntwo", PromptID: "p-hook"})
	for _, id := range []string{first.ID, second.ID} {
		if m := statusOf(t, s, id); m.Status != api.MessageDelivered || m.PromptID != "p-hook" {
			t.Fatalf("%s is %s (%q)", m.Text, m.Status, m.PromptID)
		}
	}
}

func TestExpiredMessagesAreLeftOutOfTheBatch(t *testing.T) {
	s, sess, agent := mailboxFixture(t)
	old := queueMessage(t, s, sess, "stale", api.KindPerson, "dashboard")
	queueMessage(t, s, sess, "fresh", api.KindPerson, "dashboard")
	if ok, err := s.store.FinishMessage(t.Context(), old.ID, api.MessageExpired, "test"); err != nil || !ok {
		t.Fatal(err)
	}
	deliverOnce(t, s, sess)
	if req := agent.last(t); req.Text != "fresh" {
		t.Fatalf("delivered %q", req.Text)
	}
}

func TestStoppingClaudePausesTheQueueUntilYouSendAgain(t *testing.T) {
	s, sess, agent := mailboxFixture(t)
	running := queueMessage(t, s, sess, "long job", api.KindPerson, "dashboard")
	deliverOnce(t, s, sess)
	waiting := queueMessage(t, s, sess, "after that", api.KindPerson, "dashboard")
	s.pauseAfterStop(t.Context(), reload(t, s, sess))
	if m := statusOf(t, s, running.ID); m.Status != api.MessageAnswered || m.Reply != interruptedReply {
		t.Fatalf("interrupted message is %s (%q)", m.Status, m.Reply)
	}
	before := len(agent.requests)
	deliverOnce(t, s, sess)
	if len(agent.requests) != before {
		t.Fatal("the queue started by itself after Stop")
	}
	if m := statusOf(t, s, waiting.ID); m.Status != api.MessagePending || m.StateDetail != pausedDetail {
		t.Fatalf("waiting message is %s (%q)", m.Status, m.StateDetail)
	}
	if _, err := s.sendWaitingNow(t.Context(), reload(t, s, sess)); err != nil {
		t.Fatal(err)
	}
	agent.answer.PromptID = "p-next"
	deliverOnce(t, s, sess)
	if req := agent.last(t); req.Text != "after that" || req.Interrupt {
		t.Fatalf("after Send now delivered %+v", req)
	}
}

func TestANewMessageAfterStopSendsTheWholeTray(t *testing.T) {
	s, sess, agent := mailboxFixture(t)
	queueMessage(t, s, sess, "held", api.KindPerson, "dashboard")
	s.pauseAfterStop(t.Context(), reload(t, s, sess))
	queueMessage(t, s, reload(t, s, sess), "new one", api.KindPerson, "dashboard")
	deliverOnce(t, s, sess)
	if req := agent.last(t); req.Text != "held\n\nnew one" {
		t.Fatalf("delivered %q", req.Text)
	}
}

func TestInterruptAndSendClosesTheInterruptedTurn(t *testing.T) {
	s, sess, agent := mailboxFixture(t)
	first := queueMessage(t, s, sess, "first", api.KindPerson, "dashboard")
	deliverOnce(t, s, sess)
	sess = reload(t, s, sess)
	s.store.SetSessionTurn(t.Context(), sess.ID, "p-batch", "person", first.ID, "first")
	queueMessage(t, s, sess, "change of plan", api.KindPerson, "dashboard")
	fresh := reload(t, s, sess)
	fresh.LastTurnAt = nil
	if _, err := s.sendWaitingNow(t.Context(), fresh); err != nil {
		t.Fatal(err)
	}
	agent.answer.PromptID = "p-new"
	deliverOnce(t, s, sess)
	if !agent.last(t).Interrupt {
		t.Fatal("did not interrupt")
	}
	if m := statusOf(t, s, first.ID); m.Status != api.MessageAnswered || m.Reply != interruptedReply {
		t.Fatalf("interrupted message is %s", m.Status)
	}
}

func TestTheNextBatchIsRetriedFastRightAfterATurnEnds(t *testing.T) {
	s, sess, agent := mailboxFixture(t)
	queueMessage(t, s, sess, "next", api.KindPerson, "dashboard")
	s.store.SetSessionIdle(t.Context(), sess.ID, true)
	agent.answer = api.DeliverResult{Result: api.DeliverWait, Reason: "Claude is working"}
	out, _, err := s.deliverNext(t.Context(), sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if wait := time.Until(out.waitUntil); wait > time.Second {
		t.Fatalf("retried in %v", wait)
	}
}

func TestAskingABusyClaudeNeverShowsTheBatchAsSending(t *testing.T) {
	s, sess, agent := mailboxFixture(t)
	queueMessage(t, s, sess, "first", api.KindPerson, "dashboard")
	agent.answer = api.DeliverResult{Result: api.DeliverWait, Reason: "Claude is working"}
	events := s.events.Subscribe()
	defer s.events.Unsubscribe(events)
	deliverOnce(t, s, sess)
	deliverOnce(t, s, sess)
	for {
		select {
		case ev := <-events:
			if ev.Message != nil && ev.Message.Status != api.MessagePending {
				t.Fatalf("a busy Claude made the message look %s", ev.Message.Status)
			}
		default:
			return
		}
	}
}

func TestATypedButUnconfirmedBatchShowsAsSending(t *testing.T) {
	s, sess, agent := mailboxFixture(t)
	first := queueMessage(t, s, sess, "first", api.KindPerson, "dashboard")
	agent.answer = api.DeliverResult{Result: api.DeliverWait, Route: "paste", Reason: "not confirmed yet"}
	events := s.events.Subscribe()
	defer s.events.Unsubscribe(events)
	deliverOnce(t, s, sess)
	for {
		select {
		case ev := <-events:
			if ev.Message != nil && ev.Message.ID == first.ID && ev.Message.Status == api.MessageDelivering {
				return
			}
		default:
			t.Fatal("the typed batch was never published as sending")
		}
	}
}

func TestAMessageFromAnotherSessionIsSignedWithThatSessionsTitle(t *testing.T) {
	s, sess, _ := mailboxFixture(t)
	if err := s.store.SetSessionPID(t.Context(), sess.ID, 15916); err != nil {
		t.Fatal(err)
	}
	if err := s.store.SetSessionTitles(t.Context(), sess.SandboxID, map[string]string{sess.ClaudeID: "Fix the login page"}); err != nil {
		t.Fatal(err)
	}
	event, ok := peerMessageEvent("<cross-session-message from=\"uds:/run/user/1001/cc-socks/15916.sock\" from-name=\"A1\">\nhi\n</cross-session-message>")
	if !ok || event.From.PeerPID != 15916 {
		t.Fatalf("event %+v", event)
	}
	peers := &peerNames{store: s.store, sandboxID: sess.SandboxID}
	peers.name(t.Context(), event.From)
	if event.From.Sender != "Fix the login page" {
		t.Fatalf("sender %q", event.From.Sender)
	}
	other, _ := peerMessageEvent("<cross-session-message from=\"uds:/run/user/1001/cc-socks/999.sock\" from-name=\"A1\">\nhi\n</cross-session-message>")
	peers.name(t.Context(), other.From)
	if other.From.Sender != "A1" {
		t.Fatalf("unknown pid must keep the name Claude gave, got %q", other.From.Sender)
	}
}

func TestNothingIsTypedUntilTheTurnEntStartedEnds(t *testing.T) {
	s, sess, agent := mailboxFixture(t)
	first := queueMessage(t, s, sess, "S0", api.KindPerson, "dashboard")
	deliverOnce(t, s, sess)
	if m := statusOf(t, s, first.ID); m.Status != api.MessageDelivered {
		t.Fatalf("S0 is %s", m.Status)
	}
	second := queueMessage(t, s, sess, "S1", api.KindPerson, "dashboard")
	third := queueMessage(t, s, sess, "S2", api.KindPerson, "dashboard")
	command := queueMessage(t, s, sess, "/context", api.KindPerson, "dashboard")
	deliverOnce(t, s, sess)
	deliverOnce(t, s, sess)
	if len(agent.requests) != 1 {
		t.Fatalf("typed into Claude while the turn ent started was open: %+v", agent.last(t))
	}
	for _, id := range []string{second.ID, command.ID, third.ID} {
		if m := statusOf(t, s, id); m.Status != api.MessagePending {
			t.Fatalf("%s is %s", m.Text, m.Status)
		}
	}

	s.onTurnStopped(t.Context(), reload(t, s, sess), api.HookEvent{PromptID: "p-batch", LastAssistantMessage: "done"})
	agent.answer.PromptID = "p-next"
	deliverOnce(t, s, sess)
	if req := agent.last(t); req.Text != "S1\n\nS2" || req.MessageID != second.ID {
		t.Fatalf("after the turn ended delivered %+v", req)
	}
}

func TestInterruptAndSendStillReachesTheTurnItWasPressedFor(t *testing.T) {
	s, sess, agent := mailboxFixture(t)
	queueMessage(t, s, sess, "long job", api.KindPerson, "dashboard")
	deliverOnce(t, s, sess)
	queueMessage(t, s, sess, "stop, do this", api.KindPerson, "dashboard")
	fresh := reload(t, s, sess)
	fresh.LastTurnAt = nil
	if _, err := s.sendWaitingNow(t.Context(), fresh); err != nil {
		t.Fatal(err)
	}
	agent.answer.PromptID = "p-new"
	deliverOnce(t, s, sess)
	if req := agent.last(t); !req.Interrupt || req.Text != "stop, do this" {
		t.Fatalf("delivered %+v", req)
	}
}

func TestAfterTheTurnStartedTheAgentIsAskedToWaitForTheTurnEnd(t *testing.T) {
	s, sess, _ := mailboxFixture(t)
	started := time.Now().Add(-turnStartHold - time.Second)
	sess.TurnPromptID, sess.TurnText, sess.LastTurnAt = "p", "S0", &started
	batch := []store.MessageRecord{queueMessage(t, s, sess, "S1", api.KindPerson, "dashboard")}
	if _, held := waitsForTurnStart(sess, batch, time.Now()); held {
		t.Fatal("still holding without asking the agent after the turn started")
	}
	if req := s.deliverRequest(t.Context(), sess, batch); !req.TurnOpen {
		t.Fatal("the agent was not told a turn is open")
	}
	recent := time.Now()
	sess.LastTurnAt = &recent
	if d, held := waitsForTurnStart(sess, batch, time.Now()); !held || d <= 0 || d > turnStartHold {
		t.Fatalf("held %v for %v", held, d)
	}
	lost := time.Now().Add(-turnStopGrace - time.Second)
	sess.LastTurnAt = &lost
	if req := s.deliverRequest(t.Context(), sess, batch); req.TurnOpen {
		t.Fatal("a turn whose Stop hook never came still holds the queue")
	}
	sess.LastTurnAt, sess.TurnText = &recent, "/context"
	if _, held := waitsForTurnStart(sess, batch, time.Now()); held {
		t.Fatal("a slash command, which never fires Stop, holds the queue")
	}
	sess.TurnText, sess.Idle = "S0", true
	if req := s.deliverRequest(t.Context(), sess, batch); req.TurnOpen {
		t.Fatal("an idle Claude holds the queue")
	}
}

func TestATurnTheTranscriptShowsEndingIsRetriedWithinASecond(t *testing.T) {
	s, sess, agent := mailboxFixture(t)
	waiting := queueMessage(t, s, sess, "next", api.KindPerson, "dashboard")
	agent.answer = api.DeliverResult{Result: api.DeliverWait, Reason: claudelive.ReasonTurnEnding}
	out, _, err := s.deliverNext(t.Context(), sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if wait := time.Until(out.waitUntil); wait > deliverTurnEnding {
		t.Fatalf("retried in %v", wait)
	}
	if m := statusOf(t, s, waiting.ID); m.Status != api.MessagePending {
		t.Fatalf("waiting for the hook made the message %s", m.Status)
	}
}

func TestATypedBatchNeverGoesBackToUpNext(t *testing.T) {
	s, sess, agent := mailboxFixture(t)
	first := queueMessage(t, s, sess, "first", api.KindPerson, "dashboard")
	agent.answer = api.DeliverResult{Result: api.DeliverWait, Route: "paste", Reason: "not confirmed yet"}
	deliverOnce(t, s, sess)
	answers := []func() (api.DeliverResult, error){
		func() (api.DeliverResult, error) { return api.DeliverResult{}, errors.New("exec timed out") },
		func() (api.DeliverResult, error) {
			return api.DeliverResult{Result: api.DeliverWait, Reason: "Claude is working"}, nil
		},
		func() (api.DeliverResult, error) {
			return api.DeliverResult{Result: api.DeliverWait, Reason: claudelive.ReasonDraft}, nil
		},
	}
	for i, answer := range answers {
		s.deliverHook = func(api.DeliverRequest) (api.DeliverResult, error) { return answer() }
		deliverOnce(t, s, sess)
		if m := statusOf(t, s, first.ID); m.Status != api.MessageDelivering {
			t.Fatalf("answer %d moved the typed message to %s", i, m.Status)
		}
	}
	s.deliverHook = func(api.DeliverRequest) (api.DeliverResult, error) {
		return api.DeliverResult{Result: api.DeliverUnseen, Route: "paste", Reason: claudelive.ReasonUnseen}, nil
	}
	deliverOnce(t, s, sess)
	if m := statusOf(t, s, first.ID); m.Status != api.MessageFailed || m.Error != claudelive.ReasonUnseen {
		t.Fatalf("an unseen paste is %s (%q)", m.Status, m.Error)
	}
}

func TestAMessageIsSendingOnlyOnceSomethingWasTyped(t *testing.T) {
	s, sess, _ := mailboxFixture(t)
	command := queueMessage(t, s, sess, "/context", api.KindPerson, "dashboard")
	var during api.MessageStatus
	var cancelErr error
	s.deliverHook = func(api.DeliverRequest) (api.DeliverResult, error) {
		during = statusOf(t, s, command.ID).Status
		_, cancelErr = s.cancelMessage(t.Context(), statusOf(t, s, command.ID), "cancelled by you")
		return api.DeliverResult{Result: api.DeliverWait, Reason: claudelive.ReasonDraft}, nil
	}
	deliverOnce(t, s, sess)
	if during != api.MessagePending {
		t.Fatalf("while ent asked the agent the command was %s", during)
	}
	if !errors.Is(cancelErr, errBeingTyped) {
		t.Fatalf("cancelled while ent may be typing it: %v", cancelErr)
	}
	if m := statusOf(t, s, command.ID); m.Status != api.MessagePending || m.StateDetail != claudelive.ReasonDraft {
		t.Fatalf("a command waiting for the box is %s (%q)", m.Status, m.StateDetail)
	}
	if ok, err := s.cancelMessage(t.Context(), statusOf(t, s, command.ID), "cancelled by you"); err != nil || !ok {
		t.Fatalf("could not cancel after the agent answered: %v %v", ok, err)
	}
}

func TestStoppingClaudeShowsTheSessionNotWorkingAtOnce(t *testing.T) {
	s, sess, _ := mailboxFixture(t)
	queueMessage(t, s, sess, "long job", api.KindPerson, "dashboard")
	deliverOnce(t, s, sess)
	live := func() api.ClaudeSession {
		sessions := []api.ClaudeSession{{ID: sess.ClaudeID, SandboxID: sess.SandboxID, Running: true, Working: true}}
		s.annotateSessions(t.Context(), sessions)
		return sessions[0]
	}
	if !live().Working {
		t.Fatal("a running turn is not shown as working")
	}
	s.pauseAfterStop(t.Context(), reload(t, s, sess))
	if live().Working {
		t.Fatal("still shown as working after Stop")
	}
}
