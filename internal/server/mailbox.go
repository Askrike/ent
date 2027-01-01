package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/claudelive"
	"github.com/Askrike/ent/internal/store"
)

const (
	jobDeliver          = "message.deliver"
	messageOpenLimit    = 50
	messageTextLimit    = 100 << 10
	personMessageTTL    = 24 * time.Hour
	messageRecentLimit  = 30
	deliverExecTimeout  = 40 * time.Second
	deliverWaitBusy     = 20 * time.Second
	deliverAfterTurnEnd = 500 * time.Millisecond
	turnEndWindow       = 10 * time.Second
	deliverWaitStarting = 4 * time.Second
	deliverWaitSandbox  = 5 * time.Second
	deliverWaitAgent    = 30 * time.Second
	deliverReadyTimeout = 4 * time.Minute
	turnStopGrace       = 60 * time.Second
	turnStartHold       = 5 * time.Second
	deliverTurnEnding   = time.Second
	messageWaitLimit    = 30 * time.Minute
)

var errBeingTyped = failWith(http.StatusConflict, "ent is typing this message into Claude right now")

func newSessionKey() string { return "ses" + randomID(10) }
func newMessageID() string  { return "msg" + randomID(12) }

type outgoing struct {
	text      string
	mode      api.MessageMode
	kind      api.MessageKind
	source    string
	author    string
	idemKey   string
	runID     string
	expiresAt *time.Time
}

func (s *Server) ensureSession(ctx context.Context, rec store.SandboxRecord, claudeID string) (store.SessionRecord, error) {
	return s.store.EnsureSession(ctx, store.SessionRecord{ID: newSessionKey(), ClaudeID: claudeID, UserID: rec.UserID, SandboxID: rec.ID, Origin: "terminal"})
}

func (s *Server) messageView(ctx context.Context, m store.MessageRecord) api.Message {
	view := shownMessage(m)
	view.Reminder = s.fromReminder(ctx, m)
	return view
}

func shownMessage(m store.MessageRecord) api.Message {
	view := m.Message
	view.Text = displayText(view.Text)
	return view
}

func (s *Server) publishMessage(ctx context.Context, id string) {
	m, err := s.store.Message(ctx, id)
	if err != nil {
		return
	}
	view := s.messageView(ctx, m)
	s.events.Publish(api.Event{Type: "message", Message: &view, UserID: m.UserID})
}

func (s *Server) publishMessages(ctx context.Context, batch []store.MessageRecord) {
	events := make([]api.Event, 0, len(batch))
	for _, member := range batch {
		m, err := s.store.Message(ctx, member.ID)
		if err != nil {
			continue
		}
		view := s.messageView(ctx, m)
		events = append(events, api.Event{Type: "message", Message: &view, UserID: m.UserID})
	}
	for _, event := range events {
		s.events.Publish(event)
	}
}

func (s *Server) enqueueMessage(ctx context.Context, sess store.SessionRecord, o outgoing) (store.MessageRecord, error) {
	text := strings.TrimSpace(o.text)
	if text == "" {
		return store.MessageRecord{}, failWith(http.StatusBadRequest, "text is required")
	}
	if len(text) > messageTextLimit {
		return store.MessageRecord{}, failWith(http.StatusBadRequest, "the message is longer than 100 KB")
	}
	open, err := s.store.OpenMessageCount(ctx, sess.ID)
	if err != nil {
		return store.MessageRecord{}, err
	}
	if open >= messageOpenLimit {
		return store.MessageRecord{}, failWith(http.StatusTooManyRequests, "this session already has 50 messages waiting")
	}
	if o.mode == "" {
		o.mode = api.DeliverQueue
	}
	if o.kind == "" {
		o.kind = api.KindPerson
	}
	now := time.Now().UTC()
	m := store.MessageRecord{Message: api.Message{
		ID: newMessageID(), SessionKey: sess.ID, ClaudeID: sess.ClaudeID, Source: o.source, Kind: o.kind, Author: o.author,
		Text: text, Mode: o.mode, RunID: o.runID, ExpiresAt: o.expiresAt, CreatedAt: now, IdemKey: o.idemKey,
	}}
	if o.mode == api.DeliverInterrupt {
		m.Priority = 1
		m.InterruptTurn = turnToInterrupt(sess, now)
	}
	if m.ExpiresAt == nil && o.kind != api.KindRoutine {
		exp := now.Add(personMessageTTL)
		m.ExpiresAt = &exp
	}
	id, created, err := s.store.InsertMessage(ctx, m)
	if err != nil {
		return store.MessageRecord{}, err
	}
	if created && o.kind == api.KindPerson && sess.Paused {
		s.store.SetSessionPaused(ctx, sess.ID, false)
	}
	if created && o.mode == api.DeliverInterrupt && o.kind == api.KindPerson {
		s.store.HurryPersonMessages(ctx, sess.ID, m.InterruptTurn)
	}
	s.kickDelivery(ctx, sess.ID)
	s.publishMessage(ctx, id)
	return s.store.Message(ctx, id)
}

func deliverJobKey(sessionID string) string { return jobDeliver + ":" + sessionID }

func (s *Server) kickDelivery(ctx context.Context, sessionID string) {
	s.kickDeliveryAt(ctx, sessionID, time.Now())
}

func (s *Server) kickDeliveryAt(ctx context.Context, sessionID string, at time.Time) {
	key := deliverJobKey(sessionID)
	s.jobs.enqueue(ctx, jobDeliver, key, map[string]string{"session": sessionID}, at)
	s.store.PokeJob(ctx, key, at)
	s.jobs.wake()
}

func (s *Server) deliverJob(ctx context.Context, payload []byte) (jobOutcome, error) {
	var p struct {
		Session string `json:"session"`
	}
	json.Unmarshal(payload, &p)
	for range 20 {
		out, again, err := s.deliverNext(ctx, p.Session)
		if err != nil || !again {
			return out, err
		}
	}
	return jobWait(time.Now(), "more messages"), nil
}

func (s *Server) waitDelivery(ctx context.Context, batch []store.MessageRecord, detail string, d time.Duration) (jobOutcome, bool, error) {
	for _, m := range batch {
		s.store.NoteMessageDetail(ctx, m.ID, detail)
		s.noteDetail(ctx, m, detail, false)
	}
	return jobWait(time.Now().Add(d), detail), false, nil
}

func (s *Server) holdTypedDelivery(ctx context.Context, batch []store.MessageRecord, detail string, d time.Duration) (jobOutcome, bool, error) {
	for _, m := range batch {
		s.store.MarkMessageDelivering(ctx, m.ID)
		s.store.NoteMessageDetail(ctx, m.ID, detail)
		s.noteDetail(ctx, m, detail, m.Status == api.MessagePending)
	}
	return jobWait(time.Now().Add(d), detail), false, nil
}

type typingClaims struct {
	mu  sync.Mutex
	ids map[string]bool
}

func (c *typingClaims) claim(batch []store.MessageRecord) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ids == nil {
		c.ids = map[string]bool{}
	}
	for _, m := range batch {
		c.ids[m.ID] = true
	}
}

func (c *typingClaims) release(batch []store.MessageRecord) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, m := range batch {
		delete(c.ids, m.ID)
	}
}

func (c *typingClaims) unlessClaimed(id string, act func() (bool, error)) (bool, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ids[id] {
		return false, true, nil
	}
	ok, err := act()
	return ok, false, err
}

func (s *Server) stillOpen(ctx context.Context, batch []store.MessageRecord) (bool, error) {
	for _, member := range batch {
		m, err := s.store.Message(ctx, member.ID)
		if err != nil {
			return false, err
		}
		if m.Status != api.MessagePending && m.Status != api.MessageDelivering {
			return false, nil
		}
	}
	return true, nil
}

func (s *Server) noteDetail(ctx context.Context, m store.MessageRecord, detail string, moved bool) {
	if m.StateDetail == detail && !moved {
		return
	}
	s.publishMessage(ctx, m.ID)
	if m.RunID != "" {
		s.store.SetRunDetail(ctx, m.RunID, detail)
		s.publishRun(ctx, m.RunID)
	}
}

func batchable(m store.MessageRecord) bool {
	return m.Kind == api.KindPerson && !claudelive.IsSlashCommand(m.Text)
}

func goesBefore(a, b store.MessageRecord) bool {
	if a.Priority != b.Priority {
		return a.Priority > b.Priority
	}
	if (a.Kind == api.KindPerson) != (b.Kind == api.KindPerson) {
		return a.Kind == api.KindPerson
	}
	return a.Seq < b.Seq
}

func batchFrom(waiting []store.MessageRecord) []store.MessageRecord {
	if len(waiting) == 0 {
		return nil
	}
	head := waiting[0]
	for _, m := range waiting[1:] {
		if goesBefore(m, head) {
			head = m
		}
	}
	if !batchable(head) {
		return []store.MessageRecord{head}
	}
	var batch []store.MessageRecord
	for _, m := range waiting {
		if m.Kind != api.KindPerson {
			continue
		}
		if !batchable(m) {
			if len(batch) > 0 {
				break
			}
			continue
		}
		batch = append(batch, m)
	}
	return batch
}

func batchText(batch []store.MessageRecord) string {
	texts := make([]string, len(batch))
	for i, m := range batch {
		texts[i] = m.Text
	}
	return strings.Join(texts, "\n\n")
}

func (s *Server) nextBatch(ctx context.Context, sessionID string) ([]store.MessageRecord, error) {
	open, err := s.store.OpenMessages(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	var sending, waiting []store.MessageRecord
	for _, m := range open {
		switch {
		case m.Status == api.MessageDelivering:
			sending = append(sending, m)
		case m.ExpiresAt != nil && now.After(*m.ExpiresAt):
			s.expireMessage(ctx, m)
		default:
			waiting = append(waiting, m)
		}
	}
	if len(sending) > 0 {
		return sending, nil
	}
	return batchFrom(waiting), nil
}

func (s *Server) sendingBatch(ctx context.Context, sessionID string) []store.MessageRecord {
	open, _ := s.store.OpenMessages(ctx, sessionID)
	var sending []store.MessageRecord
	for _, m := range open {
		if m.Status == api.MessageDelivering {
			sending = append(sending, m)
		}
	}
	return sending
}

func (s *Server) batchOf(ctx context.Context, m store.MessageRecord) []store.MessageRecord {
	if m.Status != api.MessageDelivering {
		return []store.MessageRecord{m}
	}
	batch := s.sendingBatch(ctx, m.SessionKey)
	for _, member := range batch {
		if member.ID == m.ID {
			return batch
		}
	}
	return []store.MessageRecord{m}
}

func (s *Server) batchByText(ctx context.Context, sessionID, text string) []store.MessageRecord {
	if sending := s.sendingBatch(ctx, sessionID); len(sending) > 1 && batchText(sending) == text {
		return sending
	}
	m, err := s.store.MessageByText(ctx, sessionID, text)
	if err != nil {
		return nil
	}
	return []store.MessageRecord{m}
}

func (s *Server) failBatch(ctx context.Context, batch []store.MessageRecord, reason string, agent bool) {
	for _, m := range batch {
		s.failMessage(ctx, m, reason, agent)
	}
}

func (s *Server) deliverNext(ctx context.Context, sessionID string) (jobOutcome, bool, error) {
	sess, err := s.store.Session(ctx, sessionID)
	if errors.Is(err, store.ErrNotFound) {
		return jobDone(), false, nil
	}
	if err != nil {
		return jobDone(), false, err
	}
	batch, err := s.nextBatch(ctx, sessionID)
	if err != nil {
		return jobDone(), false, err
	}
	if len(batch) == 0 {
		return jobDone(), false, nil
	}
	if sess.Paused && heldByStop(batch) {
		return s.holdPaused(ctx, batch)
	}
	rec, err := s.store.Sandbox(ctx, sess.SandboxID)
	if errors.Is(err, store.ErrNotFound) {
		s.failBatch(ctx, batch, "the sandbox was deleted", false)
		return jobDone(), true, nil
	}
	if err != nil {
		return jobDone(), false, err
	}
	switch rec.State {
	case api.SandboxRunning:
	case api.SandboxStopped:
		if _, _, err := s.startSandbox(ctx, rec); err != nil {
			return s.waitDelivery(ctx, batch, s.failureFor(ctx, rec.UserID, "could not start "+rec.Name+": ", err), deliverWaitAgent)
		}
		for _, member := range batch {
			if member.RunID != "" {
				s.markRunStartedSandbox(ctx, member.RunID, rec.ID)
			}
		}
		s.waitDelivery(ctx, batch, "starting "+rec.Name, 0)
		rctx, cancel := context.WithTimeout(ctx, deliverReadyTimeout)
		_, err := s.waitSandboxReady(rctx, rec.ID)
		cancel()
		if err != nil {
			return s.waitDelivery(ctx, batch, err.Error(), deliverWaitAgent)
		}
		return jobWait(time.Now(), ""), false, nil
	case api.SandboxCreating, api.SandboxStarting:
		return s.waitDelivery(ctx, batch, "waiting for "+rec.Name+" to start", deliverWaitSandbox)
	case api.SandboxStopping, api.SandboxMoving, api.SandboxPending:
		return s.waitDelivery(ctx, batch, rec.Name+" is "+string(rec.State), deliverWaitSandbox)
	default:
		return s.waitDelivery(ctx, batch, rec.Name+" is "+string(rec.State), deliverWaitAgent)
	}
	if d, held := waitsForTurnStart(sess, batch, time.Now()); held {
		return s.waitDelivery(ctx, batch, claudelive.ReasonWorking, d)
	}
	s.typing.claim(batch)
	defer s.typing.release(batch)
	if ok, err := s.stillOpen(ctx, batch); err != nil || !ok {
		return jobWait(time.Now(), ""), false, err
	}
	res, err := s.runDeliver(ctx, rec.ID, sess, batch)
	if err != nil {
		return s.waitDelivery(ctx, batch, "waiting for the sandbox agent", deliverWaitAgent)
	}
	switch res.Result {
	case api.DeliverDelivered:
		if interruptsTurn(sess, batch) {
			s.closeInterruptedTurn(ctx, sess)
		}
		s.onDelivered(ctx, sess, batch, res.Route, res.PromptID)
		return jobWait(time.Now().Add(deliverWaitBusy), "Claude is working"), false, nil
	case api.DeliverAbsorbed:
		s.failBatch(ctx, batch, "merged into a turn typed in the terminal", false)
		return jobWait(time.Now().Add(deliverWaitBusy), ""), false, nil
	case api.DeliverUnseen:
		s.failBatch(ctx, batch, res.Reason, true)
		return jobWait(time.Now().Add(deliverWaitBusy), ""), false, nil
	case api.DeliverNotRunning:
		code, err := s.runInSandbox(ctx, rec.ID, sessionResumeScript(sess.ClaudeID, "", sess.SubagentModel, s.resumeClaudeToken(ctx, rec.ID, sess.ClaudeID)), io.Discard)
		switch {
		case code == exitSessionMissing:
			s.failBatch(ctx, batch, "the session's transcript is gone", false)
			return jobDone(), true, nil
		case code == exitSessionRunning:
			return s.waitDelivery(ctx, batch, "starting Claude", time.Second)
		case err != nil:
			return s.waitDelivery(ctx, batch, "could not start Claude: "+err.Error(), deliverWaitAgent)
		}
		s.sessionsChanged(rec.ID)
		return s.waitDelivery(ctx, batch, "starting Claude", deliverWaitStarting)
	default:
		reason := res.Reason
		if reason == "" {
			reason = "Claude is working"
		}
		d := deliverWaitBusy
		if strings.Contains(reason, "confirmed") {
			d = 2 * time.Second
		}
		if reason == claudelive.ReasonTurnEnding {
			d = deliverTurnEnding
		}
		if sess.Idle && time.Since(sess.UpdatedAt) < turnEndWindow {
			d = deliverAfterTurnEnd
		}
		if res.Route != "" {
			return s.holdTypedDelivery(ctx, batch, reason, d)
		}
		return s.waitDelivery(ctx, batch, reason, d)
	}
}

const reminderKind = "reminder"

func (s *Server) fromReminder(ctx context.Context, m store.MessageRecord) bool {
	if m.Kind != api.KindRoutine || m.RoutineID == "" {
		return false
	}
	routine, err := s.store.Routine(ctx, m.RoutineID)
	if err != nil {
		return false
	}
	triggers, _ := s.store.RoutineTriggers(ctx, routine.ID)
	return isReminder(routine, triggers)
}

func deliverScript(req api.DeliverRequest) string {
	raw, _ := json.Marshal(req)
	return fmt.Sprintf("printf %%s '%s' | base64 -d | ent-agent session deliver", base64.StdEncoding.EncodeToString(raw))
}

const (
	busyTurn        = "busy"
	freshTurnWindow = 3 * time.Second
)

func runningTurn(sess store.SessionRecord) string {
	if sess.Idle {
		return ""
	}
	return cmpOr(sess.TurnPromptID, busyTurn)
}

func turnToInterrupt(sess store.SessionRecord, now time.Time) string {
	if sess.TurnMessageID != "" && sess.LastTurnAt != nil && now.Sub(*sess.LastTurnAt) < freshTurnWindow {
		return ""
	}
	return runningTurn(sess)
}

func interruptsTurn(sess store.SessionRecord, batch []store.MessageRecord) bool {
	current := runningTurn(sess)
	if current == "" {
		return false
	}
	for _, m := range batch {
		if m.Mode == api.DeliverInterrupt && m.InterruptTurn == current {
			return true
		}
	}
	return false
}

func turnOpen(sess store.SessionRecord, batch []store.MessageRecord, now time.Time) bool {
	if sess.Idle || sess.LastTurnAt == nil || batch[0].Status == api.MessageDelivering || interruptsTurn(sess, batch) {
		return false
	}
	return !claudelive.IsSlashCommand(sess.TurnText) && now.Sub(*sess.LastTurnAt) < turnStopGrace
}

func waitsForTurnStart(sess store.SessionRecord, batch []store.MessageRecord, now time.Time) (time.Duration, bool) {
	if !turnOpen(sess, batch, now) {
		return 0, false
	}
	left := turnStartHold - now.Sub(*sess.LastTurnAt)
	return left, left > 0
}

func (s *Server) deliverRequest(ctx context.Context, sess store.SessionRecord, batch []store.MessageRecord) api.DeliverRequest {
	m := batch[0]
	req := api.DeliverRequest{ClaudeID: sess.ClaudeID, MessageID: m.ID, Text: batchText(batch), Kind: string(m.Kind), Sender: m.Author, Routine: m.RoutineName, Since: m.CreatedAt, Interrupt: interruptsTurn(sess, batch), TurnOpen: turnOpen(sess, batch, time.Now())}
	if s.fromReminder(ctx, m) {
		req.Kind, req.Routine = reminderKind, ""
		req.Text = strings.TrimPrefix(strings.TrimPrefix(req.Text, unattendedPrefix), consultPrefix)
	}
	return req
}

func (s *Server) runDeliver(ctx context.Context, sandboxID string, sess store.SessionRecord, batch []store.MessageRecord) (api.DeliverResult, error) {
	req := s.deliverRequest(ctx, sess, batch)
	if s.deliverHook != nil {
		return s.deliverHook(req)
	}
	ctx, cancel := context.WithTimeout(ctx, deliverExecTimeout)
	defer cancel()
	var out limitedBuffer
	out.limit = 64 << 10
	if _, err := s.runInSandbox(ctx, sandboxID, deliverScript(req), &out); err != nil && out.Len() == 0 {
		return api.DeliverResult{}, err
	}
	var res api.DeliverResult
	line := bytes.TrimSpace(out.Bytes())
	if i := bytes.LastIndexByte(line, '\n'); i >= 0 {
		line = line[i+1:]
	}
	if err := json.Unmarshal(line, &res); err != nil || res.Result == "" {
		return res, fmt.Errorf("unexpected answer from the sandbox agent: %q", clip(string(line), 200))
	}
	return res, nil
}

func (s *Server) onDelivered(ctx context.Context, sess store.SessionRecord, batch []store.MessageRecord, route, promptID string) {
	now := time.Now()
	var marked []store.MessageRecord
	for _, m := range batch {
		if ok, _ := s.store.MarkMessageDelivered(ctx, m.ID, sess.ClaudeID, route, promptID, now); ok {
			marked = append(marked, m)
		}
	}
	if len(marked) == 0 {
		return
	}
	s.publishMessages(ctx, marked)
	for _, m := range marked {
		if m.RunID != "" {
			s.runDelivered(ctx, m.RunID)
		}
	}
	head := batch[0]
	turn := head
	turn.Text = batchText(batch)
	s.store.SetSessionTurn(ctx, sess.ID, promptID, string(head.Kind), head.ID, humanTurnText(turn))
	s.sessionsChanged(sess.SandboxID)
}

const (
	pausedDetail     = "paused after you stopped Claude"
	interruptedReply = "Interrupted before Claude finished answering"
)

func heldByStop(batch []store.MessageRecord) bool {
	for _, m := range batch {
		if m.Kind != api.KindPerson || m.Status == api.MessageDelivering || m.Mode == api.DeliverInterrupt {
			return false
		}
	}
	return true
}

func (s *Server) holdPaused(ctx context.Context, batch []store.MessageRecord) (jobOutcome, bool, error) {
	for _, m := range batch {
		s.store.NoteMessageDetail(ctx, m.ID, pausedDetail)
		s.noteDetail(ctx, m, pausedDetail, false)
	}
	return jobDone(), false, nil
}

func (s *Server) pauseAfterStop(ctx context.Context, sess store.SessionRecord) {
	s.closeInterruptedTurn(ctx, sess)
	s.store.SetSessionIdle(ctx, sess.ID, true)
	s.store.SetSessionPaused(ctx, sess.ID, true)
	open, _ := s.store.OpenMessages(ctx, sess.ID)
	if waiting := waitingPeople(open); len(waiting) > 0 {
		s.holdPaused(ctx, waiting)
	}
	s.sessionsChanged(sess.SandboxID)
	s.publishSessions(sess.SandboxID)
}

func waitingPeople(open []store.MessageRecord) []store.MessageRecord {
	var waiting []store.MessageRecord
	for _, m := range open {
		if m.Status == api.MessagePending && m.Kind == api.KindPerson {
			waiting = append(waiting, m)
		}
	}
	return waiting
}

func (s *Server) closeInterruptedTurn(ctx context.Context, sess store.SessionRecord) {
	if sess.TurnPromptID == "" {
		return
	}
	members, _ := s.store.MessagesByPrompt(ctx, sess.ID, sess.TurnPromptID)
	for _, m := range members {
		if m.Status != api.MessageDelivered || m.Kind != api.KindPerson {
			continue
		}
		if ok, _ := s.store.MarkMessageAnswered(ctx, m.ID, interruptedReply, time.Now()); ok {
			s.publishMessage(ctx, m.ID)
		}
	}
}

func (s *Server) sendWaitingNow(ctx context.Context, sess store.SessionRecord) ([]store.MessageRecord, error) {
	if sess.Paused {
		s.store.SetSessionPaused(ctx, sess.ID, false)
	}
	n, err := s.store.HurryPersonMessages(ctx, sess.ID, turnToInterrupt(sess, time.Now()))
	if err != nil || n == 0 {
		return nil, err
	}
	s.kickDelivery(ctx, sess.ID)
	open, err := s.store.OpenMessages(ctx, sess.ID)
	if err != nil {
		return nil, err
	}
	var hurried []store.MessageRecord
	for _, m := range open {
		if m.Status == api.MessagePending && m.Kind == api.KindPerson {
			hurried = append(hurried, m)
			s.publishMessage(ctx, m.ID)
		}
	}
	return hurried, nil
}

func (s *Server) expireMessage(ctx context.Context, m store.MessageRecord) {
	reason := "not delivered in time"
	if m.StateDetail != "" {
		reason += ": " + m.StateDetail
	}
	if ok, _ := s.store.FinishMessage(ctx, m.ID, api.MessageExpired, reason, api.MessagePending, api.MessageDelivering); !ok {
		return
	}
	s.publishMessage(ctx, m.ID)
	if m.RunID != "" {
		s.finishRun(ctx, m.RunID, store.RunExit{Status: api.RunExpired, Reason: reason})
	}
}

func (s *Server) failMessage(ctx context.Context, m store.MessageRecord, reason string, agent bool) {
	if ok, _ := s.store.FinishMessage(ctx, m.ID, api.MessageFailed, reason, api.MessagePending, api.MessageDelivering); !ok {
		return
	}
	s.publishMessage(ctx, m.ID)
	if m.RunID != "" {
		s.finishRun(ctx, m.RunID, store.RunExit{Status: api.RunFailed, Reason: reason, AgentFailure: agent})
	}
}

func (s *Server) cancelMessage(ctx context.Context, m store.MessageRecord, reason string) (bool, error) {
	ok, typing, err := s.typing.unlessClaimed(m.ID, func() (bool, error) {
		return s.store.FinishMessage(ctx, m.ID, api.MessageCancelled, reason, api.MessagePending)
	})
	if typing {
		return false, errBeingTyped
	}
	if err != nil || !ok {
		return ok, err
	}
	s.publishMessage(ctx, m.ID)
	if m.RunID != "" {
		s.finishRun(ctx, m.RunID, store.RunExit{Status: api.RunCancelled, Reason: reason})
	}
	return true, nil
}

func (s *Server) handleMetaHook(w http.ResponseWriter, r *http.Request) {
	var ev api.HookEvent
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&ev); err != nil || ev.SessionID == "" {
		writeError(w, http.StatusBadRequest, "invalid hook event")
		return
	}
	s.handleHookEvent(r.Context(), metaSandbox(r), ev)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) hookSession(ctx context.Context, rec store.SandboxRecord, ev api.HookEvent) (store.SessionRecord, error) {
	if ev.ClaudePID > 0 {
		if prior, err := s.store.SessionByPID(ctx, rec.ID, ev.ClaudePID); err == nil && prior.ClaudeID != ev.SessionID {
			if _, err := s.store.SessionByClaude(ctx, rec.ID, ev.SessionID); errors.Is(err, store.ErrNotFound) {
				s.store.RekeySession(ctx, prior.ID, ev.SessionID, "clear")
			}
		}
	}
	sess, err := s.ensureSession(ctx, rec, ev.SessionID)
	if err != nil {
		return sess, err
	}
	if ev.ClaudePID > 0 && sess.PID != ev.ClaudePID {
		s.store.SetSessionPID(ctx, sess.ID, ev.ClaudePID)
		sess.PID = ev.ClaudePID
	}
	return sess, nil
}

func (s *Server) handleHookEvent(ctx context.Context, rec store.SandboxRecord, ev api.HookEvent) {
	sess, err := s.hookSession(ctx, rec, ev)
	if err != nil {
		s.log.Warn("hook: session", "sandbox", rec.Name, "err", err)
		return
	}
	switch ev.Event {
	case "UserPromptSubmit":
		s.onPromptSubmitted(ctx, sess, ev)
	case "Stop":
		s.onTurnStopped(ctx, sess, ev)
	case "Notification":
		if strings.Contains(ev.NotificationType, "permission") || strings.Contains(strings.ToLower(ev.Message), "permission") {
			for _, run := range s.openRunsOf(ctx, sess.ID) {
				s.store.SetRunDetail(ctx, run.ID, runWaitingForYou)
				s.publishRun(ctx, run.ID)
			}
		}
	}
	s.sessionsChanged(rec.ID)
}

func (s *Server) openRunsOf(ctx context.Context, sessionID string) []store.RunRecord {
	runs, _ := s.store.SessionOpenRuns(ctx, sessionID)
	return runs
}

const runWaitingForYou = "waiting for you"

func (s *Server) onPromptSubmitted(ctx context.Context, sess store.SessionRecord, ev api.HookEvent) {
	for _, run := range s.openRunsOf(ctx, sess.ID) {
		if run.StateDetail == runWaitingForYou {
			s.store.SetRunDetail(ctx, run.ID, "")
			s.publishRun(ctx, run.ID)
		}
	}
	var batch []store.MessageRecord
	if id := channelMessageID(ev.Prompt); id != "" {
		if m, err := s.store.Message(ctx, id); err == nil && m.SessionKey == sess.ID {
			batch = s.batchOf(ctx, m)
		}
	} else {
		batch = s.batchByText(ctx, sess.ID, strings.TrimSpace(unwrapPastedContent(ev.Prompt)))
	}
	if sess.Paused {
		s.store.SetSessionPaused(ctx, sess.ID, false)
	}
	if len(batch) == 0 {
		s.store.SetSessionTurn(ctx, sess.ID, ev.PromptID, "terminal", "", ev.Prompt)
		return
	}
	for _, m := range batch {
		s.store.SetMessagePrompt(ctx, m.ID, ev.PromptID)
	}
	m := batch[0]
	if m.Status == api.MessageDelivering || m.Status == api.MessagePending {
		route := "paste"
		if channelMessageID(ev.Prompt) != "" {
			route = "channel"
		}
		s.onDelivered(ctx, sess, batch, route, ev.PromptID)
		return
	}
	s.store.SetSessionTurn(ctx, sess.ID, ev.PromptID, string(m.Kind), m.ID, humanTurnText(m))
}

func (s *Server) onTurnStopped(ctx context.Context, sess store.SessionRecord, ev api.HookEvent) {
	s.store.SetSessionIdle(ctx, sess.ID, true)
	m, err := s.store.MessageByPrompt(ctx, sess.ID, ev.PromptID)
	if err != nil && sess.TurnMessageID != "" && (ev.PromptID == "" || sess.TurnPromptID == "" || sess.TurnPromptID == ev.PromptID) {
		m, err = s.store.Message(ctx, sess.TurnMessageID)
	}
	if err == nil {
		s.answerTurn(ctx, sess, m, ev)
	}
	if humanTurn(sess) {
		s.store.CloseAnswerWindows(ctx, sess.ID)
	}
	s.kickDelivery(ctx, sess.ID)
}

func (s *Server) answerTurn(ctx context.Context, sess store.SessionRecord, turn store.MessageRecord, ev api.HookEvent) {
	batch := []store.MessageRecord{turn}
	if turn.PromptID != "" {
		if members, err := s.store.MessagesByPrompt(ctx, sess.ID, turn.PromptID); err == nil && len(members) > 0 {
			batch = members
		}
	}
	for _, m := range batch {
		if m.Status != api.MessageDelivered {
			continue
		}
		if ok, _ := s.store.MarkMessageAnswered(ctx, m.ID, clip(ev.LastAssistantMessage, 20000), time.Now()); ok {
			s.publishMessage(ctx, m.ID)
			if m.Kind == api.KindSlack {
				go s.slackDeliverReply(context.WithoutCancel(ctx), sess, m, ev.LastAssistantMessage)
			}
			if m.RunID != "" {
				s.runAnswered(ctx, m.RunID, ev.LastAssistantMessage)
				s.quietPassedRun(ctx, sess, m.RunID)
			}
		}
	}
}

func (s *Server) quietPassedRun(ctx context.Context, sess store.SessionRecord, runID string) {
	if sess.Origin != "routine" {
		return
	}
	run, err := s.store.Run(ctx, runID)
	if err != nil || run.Status != api.RunSucceeded {
		return
	}
	if rec, err := s.store.Routine(ctx, run.RoutineID); err != nil || rec.Consult {
		return
	}
	if err := s.store.MarkSessionRead(ctx, sess.UserID, store.SessionKey{SandboxID: sess.SandboxID, SessionID: sess.ClaudeID}, time.Now()); err == nil {
		s.sessionsChanged(sess.SandboxID)
	}
}

func (s *Server) mailboxRecovery(ctx context.Context) {
	ids, err := s.store.SessionsWithOpenMessages(ctx)
	if err != nil {
		return
	}
	for _, id := range ids {
		s.jobs.enqueue(ctx, jobDeliver, deliverJobKey(id), map[string]string{"session": id}, time.Now())
	}
}
