package server

import (
	"context"
	"net/http"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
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
	opens, err := s.store.SessionOpens(ctx, userID)
	if err != nil {
		s.log.Warn("session opens", "err", err)
	}
	now := time.Now()
	tracking := trackingSince(reads)
	created := map[string]time.Time{}
	sandboxCreated := func(id string) time.Time {
		at, ok := created[id]
		if !ok {
			if rec, err := s.store.Sandbox(ctx, id); err == nil {
				at = rec.CreatedAt
			}
			created[id] = at
		}
		return at
	}
	for i := range sessions {
		session := &sessions[i]
		key := store.SessionKey{SandboxID: session.SandboxID, SessionID: session.ID}
		readAt, known := reads[key]
		if !known {
			readAt = baselineRead(*session, tracking, now, sandboxCreated(session.SandboxID))
		}
		if session.Attached {
			readAt = latest(now, session.LastReplyAt)
		}
		if !known || session.Attached {
			if err := s.store.MarkSessionRead(ctx, userID, key, readAt); err != nil {
				s.log.Warn("mark session read", "err", err)
			}
		}
		session.Unread = sessionUnread(*session, readAt)
		session.OpenedAt = opens[key]
	}
}

func trackingSince(reads map[store.SessionKey]time.Time) time.Time {
	var first time.Time
	for _, at := range reads {
		if first.IsZero() || at.Before(first) {
			first = at
		}
	}
	return first
}

func baselineRead(session api.ClaudeSession, tracking, now, sandboxCreated time.Time) time.Time {
	copiedFromAnotherSandbox := !sandboxCreated.IsZero() && session.LastReplyAt.Before(sandboxCreated)
	if !tracking.IsZero() && session.StartedAt.After(tracking) && !copiedFromAnotherSandbox {
		return session.StartedAt
	}
	return latest(now, session.LastReplyAt)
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
	key := store.SessionKey{SandboxID: rec.ID, SessionID: sid}
	if in.Opened {
		if err := s.store.MarkSessionOpened(r.Context(), userID, key, time.Now()); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	at := latest(time.Now(), in.Through)
	previous, known, err := s.store.SessionReadAt(r.Context(), userID, key)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.store.MarkSessionRead(r.Context(), userID, key, at); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if in.Opened || !known || s.readCoversNewReply(r.Context(), rec.Sandbox, sid, previous, at) {
		s.publishSessions(rec.ID)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) readCoversNewReply(ctx context.Context, sb api.Sandbox, sid string, previous, at time.Time) bool {
	if sb.State != api.SandboxRunning {
		return false
	}
	sessions, err := s.cachedSandboxSessions(ctx, sb)
	if err != nil {
		return false
	}
	for _, session := range sessions {
		if session.ID == sid {
			return session.LastReplyAt.After(previous) && !session.LastReplyAt.After(at)
		}
	}
	return false
}
