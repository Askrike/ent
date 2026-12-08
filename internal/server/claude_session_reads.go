package server

import (
	"context"
	"net/http"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/store"
)

func sessionUnread(s api.ClaudeSession, readAt time.Time) bool {
	return !s.Archived && !s.Working && !s.Starting && s.LastReplyAt.After(readAt)
}

func latest(times ...time.Time) time.Time {
	var out time.Time
	for _, t := range times {
		if t.After(out) {
			out = t
		}
	}
	return out
}

func (s *Server) applyReads(ctx context.Context, sessions []api.ClaudeSession) {
	userID := principalFrom(ctx).user.ID
	if userID == "" {
		return
	}
	reads, err := s.store.SessionReads(ctx, userID)
	if err != nil {
		s.log.Warn("session reads", "err", err)
		return
	}
	now := time.Now()
	for i := range sessions {
		session := &sessions[i]
		key := store.SessionKey{SandboxID: session.SandboxID, SessionID: session.ID}
		readAt, known := reads[key]
		if !known || session.Attached {
			if err := s.store.MarkSessionRead(ctx, userID, key, latest(now, session.LastReplyAt)); err != nil {
				s.log.Warn("mark session read", "err", err)
			}
			continue
		}
		session.Unread = sessionUnread(*session, readAt)
	}
}

func (s *Server) handleMarkSessionRead(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	sid := r.PathValue("sid")
	if !sessionIDPattern.MatchString(sid) {
		writeError(w, http.StatusBadRequest, "invalid session id")
		return
	}
	userID := principalFrom(r.Context()).user.ID
	if userID == "" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var in api.SessionRead
	if r.ContentLength != 0 {
		if err := readJSON(r, &in); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	at := latest(time.Now(), in.Through)
	if err := s.store.MarkSessionRead(r.Context(), userID, store.SessionKey{SandboxID: rec.ID, SessionID: sid}, at); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
