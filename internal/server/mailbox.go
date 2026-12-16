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
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const (
	jobDeliver            = "message.deliver"
	messageOpenLimit      = 50
	messageTextLimit      = 100 << 10
	personMessageTTL      = 24 * time.Hour
	messageRecentLimit    = 30
	deliverExecTimeout    = 40 * time.Second
	deliverWaitBusy       = 20 * time.Second
	deliverAfterInterrupt = 2 * time.Second
	deliverWaitStarting   = 4 * time.Second
	deliverWaitSandbox    = 5 * time.Second
	deliverWaitAgent      = 30 * time.Second
	deliverReadyTimeout   = 4 * time.Minute
	messageWaitLimit      = 30 * time.Minute
)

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
		Text: text, Mode: o.mode, RunID: o.runID, ExpiresAt: o.expiresAt, CreatedAt: now,
	}, IdemKey: o.idemKey}
	if o.mode == api.DeliverInterrupt {
		m.Priority = 1
	}
	if m.ExpiresAt == nil && o.kind != api.KindRoutine {
		exp := now.Add(personMessageTTL)
		m.ExpiresAt = &exp
	}
	id, _, err := s.store.InsertMessage(ctx, m)
	if err != nil {
		return store.MessageRecord{}, err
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

func (s *Server) waitDelivery(ctx context.Context, m store.MessageRecord, detail string, d time.Duration) (jobOutcome, bool, error) {
	s.store.MarkMessageWaiting(ctx, m.ID, detail)
	if m.StateDetail != detail {
		s.publishMessage(ctx, m.ID)
		if m.RunID != "" {
			s.store.SetRunDetail(ctx, m.RunID, detail)
			s.publishRun(ctx, m.RunID)
		}
	}
	return jobWait(time.Now().Add(d), detail), false, nil
}

func (s *Server) deliverNext(ctx context.Context, sessionID string) (jobOutcome, bool, error) {
	sess, err := s.store.Session(ctx, sessionID)
	if errors.Is(err, store.ErrNotFound) {
		return jobDone(), false, nil
	}
	if err != nil {
		return jobDone(), false, err
	}
	m, err := s.store.NextMessage(ctx, sessionID)
	if errors.Is(err, store.ErrNotFound) {
		return jobDone(), false, nil
	}
	if err != nil {
		return jobDone(), false, err
	}
	now := time.Now().UTC()
	if m.Status == api.MessagePending && m.ExpiresAt != nil && now.After(*m.ExpiresAt) {
		s.expireMessage(ctx, m)
		return jobDone(), true, nil
	}
	rec, err := s.store.Sandbox(ctx, sess.SandboxID)
	if errors.Is(err, store.ErrNotFound) {
		s.failMessage(ctx, m, "the sandbox was deleted", false)
		return jobDone(), true, nil
	}
	if err != nil {
		return jobDone(), false, err
	}
	switch rec.State {
	case api.SandboxRunning:
	case api.SandboxStopped:
		if m.StateDetail == "" {
			s.store.MarkMessageWaiting(ctx, m.ID, "starting "+rec.Name)
			s.publishMessage(ctx, m.ID)
		}
		if _, _, err := s.startSandbox(ctx, rec); err != nil {
			return s.waitDelivery(ctx, m, s.failureFor(ctx, rec.UserID, "could not start "+rec.Name+": ", err), deliverWaitAgent)
		}
		if m.RunID != "" {
			s.markRunStartedSandbox(ctx, m.RunID, rec.ID)
		}
		s.store.MarkMessageWaiting(ctx, m.ID, "starting "+rec.Name)
		s.publishMessage(ctx, m.ID)
		rctx, cancel := context.WithTimeout(ctx, deliverReadyTimeout)
		_, err := s.waitSandboxReady(rctx, rec.ID)
		cancel()
		if err != nil {
			return s.waitDelivery(ctx, m, err.Error(), deliverWaitAgent)
		}
		return jobWait(time.Now(), ""), false, nil
	case api.SandboxCreating, api.SandboxStarting:
		return s.waitDelivery(ctx, m, "waiting for "+rec.Name+" to start", deliverWaitSandbox)
	case api.SandboxStopping, api.SandboxMoving, api.SandboxPending:
		return s.waitDelivery(ctx, m, rec.Name+" is "+string(rec.State), deliverWaitSandbox)
	default:
		return s.waitDelivery(ctx, m, rec.Name+" is "+string(rec.State), deliverWaitAgent)
	}
	if ok, err := s.store.MarkMessageDelivering(ctx, m.ID); err != nil || !ok {
		return jobWait(time.Now(), ""), false, err
	}
	res, err := s.runDeliver(ctx, rec.ID, sess, m)
	if err != nil {
		return s.waitDelivery(ctx, m, "waiting for the sandbox agent", deliverWaitAgent)
	}
	switch res.Result {
	case api.DeliverDelivered:
		s.onDelivered(ctx, sess, m, res.Route, res.PromptID)
		return jobWait(time.Now().Add(deliverWaitBusy), "Claude is working"), false, nil
	case api.DeliverAbsorbed:
		s.failMessage(ctx, m, "merged into a turn typed in the terminal", false)
		return jobWait(time.Now().Add(deliverWaitBusy), ""), false, nil
	case api.DeliverUnseen:
		s.failMessage(ctx, m, res.Reason, true)
		return jobWait(time.Now().Add(deliverWaitBusy), ""), false, nil
	case api.DeliverNotRunning:
		code, err := s.runInSandbox(ctx, rec.ID, sessionResumeScript(sess.ClaudeID, "", sess.SubagentModel), io.Discard)
		switch {
		case code == exitSessionMissing:
			s.failMessage(ctx, m, "the session's transcript is gone", false)
			return jobDone(), true, nil
		case code == exitSessionRunning:
			return s.waitDelivery(ctx, m, "starting Claude", time.Second)
		case err != nil:
			return s.waitDelivery(ctx, m, "could not start Claude: "+err.Error(), deliverWaitAgent)
		}
		s.sessionsChanged(rec.ID)
		return s.waitDelivery(ctx, m, "starting Claude", deliverWaitStarting)
	default:
		reason := res.Reason
		if reason == "" {
			reason = "Claude is working"
		}
		d := deliverWaitBusy
		if strings.Contains(reason, "confirmed") {
			d = 2 * time.Second
		}
		return s.waitDelivery(ctx, m, reason, d)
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

func (s *Server) deliverRequest(ctx context.Context, sess store.SessionRecord, m store.MessageRecord) api.DeliverRequest {
	req := api.DeliverRequest{ClaudeID: sess.ClaudeID, MessageID: m.ID, Text: m.Text, Kind: string(m.Kind), Sender: m.Author, Routine: m.RoutineName, Since: m.CreatedAt, Interrupt: m.Mode == api.DeliverInterrupt}
	if s.fromReminder(ctx, m) {
		req.Kind, req.Routine = reminderKind, ""
		req.Text = strings.TrimPrefix(strings.TrimPrefix(req.Text, unattendedPrefix), consultPrefix)
	}
	return req
}

func (s *Server) runDeliver(ctx context.Context, sandboxID string, sess store.SessionRecord, m store.MessageRecord) (api.DeliverResult, error) {
	req := s.deliverRequest(ctx, sess, m)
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

func (s *Server) onDelivered(ctx context.Context, sess store.SessionRecord, m store.MessageRecord, route, promptID string) {
	if ok, _ := s.store.MarkMessageDelivered(ctx, m.ID, sess.ClaudeID, route, promptID, time.Now()); !ok {
		return
	}
	s.store.SetSessionTurn(ctx, sess.ID, promptID, string(m.Kind), m.ID, humanTurnText(m))
	s.publishMessage(ctx, m.ID)
	s.sessionsChanged(sess.SandboxID)
	if m.RunID != "" {
		s.runDelivered(ctx, m.RunID)
	}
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
	ok, err := s.store.FinishMessage(ctx, m.ID, api.MessageCancelled, reason, api.MessagePending)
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
				s.store.SetRunDetail(ctx, run.ID, "waiting for permission")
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

func (s *Server) onPromptSubmitted(ctx context.Context, sess store.SessionRecord, ev api.HookEvent) {
	var m store.MessageRecord
	var err error
	if id := channelMessageID(ev.Prompt); id != "" {
		m, err = s.store.Message(ctx, id)
		if err == nil && m.SessionKey != sess.ID {
			err = store.ErrNotFound
		}
	} else {
		m, err = s.store.MessageByText(ctx, sess.ID, strings.TrimSpace(ev.Prompt))
	}
	if err != nil {
		s.store.SetSessionTurn(ctx, sess.ID, ev.PromptID, "terminal", "", ev.Prompt)
		return
	}
	s.store.SetMessagePrompt(ctx, m.ID, ev.PromptID)
	if m.Status == api.MessageDelivering || m.Status == api.MessagePending {
		route := "paste"
		if channelMessageID(ev.Prompt) != "" {
			route = "channel"
		}
		s.onDelivered(ctx, sess, m, route, ev.PromptID)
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
	if err == nil && m.Status == api.MessageDelivered {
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
	if humanTurn(sess) {
		s.store.CloseAnswerWindows(ctx, sess.ID)
	}
	s.kickDelivery(ctx, sess.ID)
}

func (s *Server) quietPassedRun(ctx context.Context, sess store.SessionRecord, runID string) {
	if sess.Origin != "routine" {
		return
	}
	run, err := s.store.Run(ctx, runID)
	if err != nil || run.Status != api.RunSucceeded {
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
