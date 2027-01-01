package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

func (s *Server) messageTarget(w http.ResponseWriter, r *http.Request) (store.SandboxRecord, store.SessionRecord, bool) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return rec, store.SessionRecord{}, false
	}
	sid := r.PathValue("sid")
	if !sessionIDPattern.MatchString(sid) {
		writeError(w, http.StatusBadRequest, "invalid session id")
		return rec, store.SessionRecord{}, false
	}
	sess, err := s.ensureSession(r.Context(), rec, sid)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return rec, sess, false
	}
	return rec, sess, true
}

func (s *Server) messageViews(ctx context.Context, ms []store.MessageRecord) []api.Message {
	reminders := map[string]bool{}
	out := make([]api.Message, 0, len(ms))
	for _, m := range ms {
		view := shownMessage(m)
		if m.RoutineID != "" {
			reminder, known := reminders[m.RoutineID]
			if !known {
				reminder = s.fromReminder(ctx, m)
				reminders[m.RoutineID] = reminder
			}
			view.Reminder = reminder
		}
		out = append(out, view)
	}
	return out
}

func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	_, sess, ok := s.messageTarget(w, r)
	if !ok {
		return
	}
	ms, err := s.store.SessionMessages(r.Context(), sess.ID, messageRecentLimit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.messageViews(r.Context(), ms))
}

func requestSource(r *http.Request) string {
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		return "dashboard"
	}
	if r.Header.Get(api.SourceHeader) == "cli" {
		return "cli"
	}
	return "api"
}

func (s *Server) handleSendMessage(w http.ResponseWriter, r *http.Request) {
	rec, sess, ok := s.messageTarget(w, r)
	if !ok {
		return
	}
	var in api.SendMessage
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	user := principalFrom(ctx).user
	if strings.TrimSpace(in.At) != "" {
		if memberRight(ctx) != rightNone {
			writeError(w, http.StatusForbidden, "only the owner of this sandbox can schedule messages")
			return
		}
		routine, err := s.scheduleMessage(ctx, scheduleSpec{sandbox: rec, session: sess, user: user, text: in.Text, at: in.At, tz: in.Timezone, createdBy: "user"})
		if err != nil {
			writeFailure(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, api.SendResult{Routine: &routine})
		return
	}
	if in.Mode != "" && in.Mode != api.DeliverQueue && in.Mode != api.DeliverInterrupt {
		writeError(w, http.StatusBadRequest, "mode must be queue or interrupt")
		return
	}
	source := requestSource(r)
	kind := api.KindPerson
	m, err := s.enqueueMessage(ctx, sess, outgoing{text: in.Text, mode: in.Mode, kind: kind, source: source, author: cmpOr(user.Login, user.Name, "you"), idemKey: in.IdempotencyKey})
	if err != nil {
		writeFailure(w, err)
		return
	}
	if in.Wait {
		m = s.awaitMessage(ctx, m.ID, time.Duration(in.TimeoutSeconds)*time.Second)
	}
	view := shownMessage(m)
	writeJSON(w, http.StatusCreated, api.SendResult{Message: &view})
}

func cmpOr(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func messageSettled(st api.MessageStatus) bool {
	switch st {
	case api.MessageAnswered, api.MessageCancelled, api.MessageExpired, api.MessageFailed:
		return true
	}
	return false
}

func (s *Server) awaitMessage(ctx context.Context, id string, timeout time.Duration) store.MessageRecord {
	if timeout <= 0 || timeout > messageWaitLimit {
		timeout = messageWaitLimit
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		m, err := s.store.Message(context.WithoutCancel(ctx), id)
		if err != nil || messageSettled(m.Status) {
			return m
		}
		select {
		case <-ctx.Done():
			return m
		case <-t.C:
		}
	}
}

func (s *Server) messageOf(w http.ResponseWriter, r *http.Request, sess store.SessionRecord) (store.MessageRecord, bool) {
	m, err := s.store.Message(r.Context(), r.PathValue("mid"))
	if errors.Is(err, store.ErrNotFound) || err == nil && m.SessionKey != sess.ID {
		writeError(w, http.StatusNotFound, "no such message")
		return m, false
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return m, false
	}
	return m, true
}

func (s *Server) handleCancelMessage(w http.ResponseWriter, r *http.Request) {
	_, sess, ok := s.messageTarget(w, r)
	if !ok {
		return
	}
	m, ok := s.messageOf(w, r, sess)
	if !ok {
		return
	}
	cancelled, err := s.cancelMessage(r.Context(), m, "cancelled by you")
	if err != nil {
		writeFailure(w, err)
		return
	}
	if !cancelled {
		writeError(w, cancelRefusal(s.currentStatus(r.Context(), m)), tooLateToCancel(s.currentStatus(r.Context(), m)))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSendMessageNow(w http.ResponseWriter, r *http.Request) {
	_, sess, ok := s.messageTarget(w, r)
	if !ok {
		return
	}
	m, ok := s.messageOf(w, r, sess)
	if !ok {
		return
	}
	if m.Status != api.MessagePending {
		writeError(w, http.StatusConflict, tooLateToCancel(m.Status))
		return
	}
	if _, err := s.sendWaitingNow(r.Context(), sess); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	now, err := s.store.Message(r.Context(), m.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	view := shownMessage(now)
	writeJSON(w, http.StatusOK, api.SendResult{Message: &view})
}

func (s *Server) handleSendWaitingNow(w http.ResponseWriter, r *http.Request) {
	_, sess, ok := s.messageTarget(w, r)
	if !ok {
		return
	}
	hurried, err := s.sendWaitingNow(r.Context(), sess)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.messageViews(r.Context(), hurried))
}

func (s *Server) handleResendMessage(w http.ResponseWriter, r *http.Request) {
	_, sess, ok := s.messageTarget(w, r)
	if !ok {
		return
	}
	m, ok := s.messageOf(w, r, sess)
	if !ok {
		return
	}
	var in api.SendMessage
	readJSON(r, &in)
	mode := in.Mode
	if mode == "" {
		mode = api.DeliverQueue
	}
	user := principalFrom(r.Context()).user
	text := m.Text
	kind := m.Kind
	if kind == api.KindRoutine {
		kind = api.KindPerson
		text = displayText(text)
	}
	if m.Status == api.MessagePending {
		s.cancelMessage(r.Context(), m, "sent again")
	}
	sent, err := s.enqueueMessage(r.Context(), sess, outgoing{text: text, mode: mode, kind: kind, source: requestSource(r), author: cmpOr(user.Login, user.Name, "you"), idemKey: in.IdempotencyKey})
	if err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, api.SendResult{Message: &sent.Message})
}

const askingBeforeStartNoInterrupt = "Claude is asking a question before it starts, so there is nothing to interrupt yet. Answer it in the session, or archive the session to end it"

func (s *Server) handleInterruptSession(w http.ResponseWriter, r *http.Request) {
	rec, sid, ok := s.sessionTarget(w, r)
	if !ok || s.interruptACP(w, r, rec, sid) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), sessionInputTimeout)
	defer cancel()
	ls, running, err := s.findLiveSession(ctx, rec.ID, sid)
	if err == nil && !running {
		if _, asking := s.startupQuestionPane(ctx, rec.ID, sid); asking {
			writeError(w, http.StatusConflict, askingBeforeStartNoInterrupt)
			return
		}
	}
	pane, ok := writePaneOf(w, ls, running, err)
	if !ok {
		return
	}
	s.sendToPane(ctx, w, rec.ID, tmuxKeysScript(pane, []string{"Escape"}))
	if sess, err := s.store.SessionByClaude(context.WithoutCancel(r.Context()), rec.ID, sid); err == nil {
		s.pauseAfterStop(context.WithoutCancel(r.Context()), sess)
	}
}

func (s *Server) handleStopSession(w http.ResponseWriter, r *http.Request) {
	rec, sid, ok := s.sessionTarget(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), sessionInputTimeout)
	defer cancel()
	if _, err := s.runInSandbox(ctx, rec.ID, stopSessionScript(sid), nil); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.sessionsChanged(rec.ID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) annotateSessions(ctx context.Context, sessions []api.ClaudeSession) {
	bySandbox := map[string]map[string]store.SessionRecord{}
	signIns := s.askingSignIns()
	secrets := s.askingSecrets()
	connecting := s.askingApps()
	for i := range sessions {
		if app, ok := connecting[sessions[i].ID]; ok && sessions[i].Running {
			sessions[i].SignIn = app
		}
		if site, ok := signIns[sessions[i].ID]; ok && sessions[i].Running {
			sessions[i].SignIn = site
		}
		if name, ok := secrets[sessions[i].ID]; ok && sessions[i].Running {
			sessions[i].Secret = name
		}
		sb := sessions[i].SandboxID
		known, ok := bySandbox[sb]
		if !ok {
			known = map[string]store.SessionRecord{}
			recs, _ := s.store.SandboxSessions(ctx, sb)
			for _, rec := range recs {
				known[rec.ClaudeID] = rec
			}
			bySandbox[sb] = known
		}
		rec, ok := known[sessions[i].ID]
		if !ok {
			continue
		}
		sessions[i].Key = rec.ID
		sessions[i].SubagentModel = rec.SubagentModel
		if rec.Origin != "" && rec.Origin != "terminal" {
			sessions[i].Origin = &api.Origin{Kind: rec.Origin, ID: rec.OriginID, Name: rec.OriginName}
		}
		sessions[i].Pending, _ = s.store.OpenMessageCount(ctx, rec.ID)
		sessions[i].Paused = rec.Paused && sessions[i].Pending > 0
		if rec.Paused && rec.Idle {
			sessions[i].Working = false
		}
	}
	records := map[string]store.SessionRecord{}
	for sandboxID, known := range bySandbox {
		for claudeID, rec := range known {
			records[sandboxID+"/"+claudeID] = rec
		}
	}
	s.annotateGuestRuns(ctx, sessions, records)
}

func (s *Server) currentStatus(ctx context.Context, m store.MessageRecord) api.MessageStatus {
	if now, err := s.store.Message(ctx, m.ID); err == nil {
		return now.Status
	}
	return m.Status
}

func cancelRefusal(status api.MessageStatus) int {
	if status == api.MessageCancelled {
		return http.StatusGone
	}
	return http.StatusConflict
}

func tooLateToCancel(status api.MessageStatus) string {
	switch status {
	case api.MessageDelivering, api.MessageDelivered, api.MessageAnswered:
		return "Claude already has this message"
	case api.MessageCancelled:
		return "this message was already cancelled"
	case api.MessageExpired:
		return "this message already expired"
	default:
		return "this message could not be delivered"
	}
}
