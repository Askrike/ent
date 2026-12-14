package server

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

var shareTokenPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

func validShareAccess(access api.SessionShareAccess) bool {
	return access == api.ShareMembers || access == api.SharePublic
}

func (s *Server) shareView(share store.SessionShare) api.SessionShare {
	return api.SessionShare{
		ID:        share.ID,
		URL:       s.cfg.BaseURL + "/share/" + share.ID,
		Access:    api.SessionShareAccess(share.Access),
		CreatedAt: share.CreatedAt,
	}
}

func (s *Server) sharedSessionKey(w http.ResponseWriter, r *http.Request) (store.SessionKey, bool) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return store.SessionKey{}, false
	}
	sid := r.PathValue("sid")
	if !sessionIDPattern.MatchString(sid) {
		writeError(w, http.StatusBadRequest, "invalid session id")
		return store.SessionKey{}, false
	}
	return store.SessionKey{SandboxID: rec.ID, SessionID: sid}, true
}

func (s *Server) handleGetSessionShare(w http.ResponseWriter, r *http.Request) {
	key, ok := s.sharedSessionKey(w, r)
	if !ok {
		return
	}
	share, err := s.store.SessionShare(r.Context(), key)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusOK, nil)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.shareView(share))
}

func (s *Server) handlePutSessionShare(w http.ResponseWriter, r *http.Request) {
	key, ok := s.sharedSessionKey(w, r)
	if !ok {
		return
	}
	var in api.ShareSessionRequest
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if in.Access == "" {
		in.Access = api.ShareMembers
	}
	if !validShareAccess(in.Access) {
		writeError(w, http.StatusBadRequest, "access must be members or public")
		return
	}
	share, err := s.store.PutSessionShare(r.Context(), store.SessionShare{
		ID:        randomHex(16),
		SandboxID: key.SandboxID,
		SessionID: key.SessionID,
		UserID:    principalFrom(r.Context()).user.ID,
		Access:    string(in.Access),
		CreatedAt: time.Now().UTC(),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.shareView(share))
}

func (s *Server) handleDeleteSessionShare(w http.ResponseWriter, r *http.Request) {
	key, ok := s.sharedSessionKey(w, r)
	if !ok {
		return
	}
	if err := s.store.DeleteSessionShare(r.Context(), key); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) openShare(w http.ResponseWriter, r *http.Request) (store.SessionShare, store.SandboxRecord, bool) {
	token := r.PathValue("token")
	notFound := func() (store.SessionShare, store.SandboxRecord, bool) {
		writeError(w, http.StatusNotFound, "this link doesn't exist or is no longer shared")
		return store.SessionShare{}, store.SandboxRecord{}, false
	}
	if !shareTokenPattern.MatchString(token) {
		return notFound()
	}
	share, err := s.store.SessionShareByID(r.Context(), token)
	if errors.Is(err, store.ErrNotFound) {
		return notFound()
	}
	if _, suspended := s.ownerSuspended(r.Context(), share.UserID); err == nil && suspended {
		return notFound()
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return share, store.SandboxRecord{}, false
	}
	if api.SessionShareAccess(share.Access) != api.SharePublic && !s.authenticated(r) {
		writeError(w, http.StatusUnauthorized, "sign in to view this session")
		return share, store.SandboxRecord{}, false
	}
	rec, err := s.store.Sandbox(r.Context(), share.SandboxID)
	if errors.Is(err, store.ErrNotFound) {
		return notFound()
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return share, rec, false
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	return share, rec, true
}

func publicSession(session api.ClaudeSession) *api.ClaudeSession {
	session.SandboxID = ""
	session.Tmux = ""
	session.Unread = false
	session.Attached = false
	return &session
}

func (s *Server) handleSharedSession(w http.ResponseWriter, r *http.Request) {
	share, rec, ok := s.openShare(w, r)
	if !ok {
		return
	}
	out := api.SharedSession{
		Access:      api.SessionShareAccess(share.Access),
		SandboxName: rec.Name,
		Available:   rec.State == api.SandboxRunning,
	}
	if owner, err := s.store.User(r.Context(), share.UserID); err == nil {
		out.SharedBy = owner.Login
	}
	if out.Available {
		sessions, err := s.sandboxSessions(r.Context(), rec.Sandbox)
		if err != nil {
			s.log.Debug("shared session listing", "sandbox", rec.Name, "err", err)
		}
		for _, session := range sessions {
			if session.ID == share.SessionID {
				out.Session = publicSession(session)
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleSharedSessionEvents(w http.ResponseWriter, r *http.Request) {
	share, rec, ok := s.openShare(w, r)
	if !ok {
		return
	}
	if rec.State != api.SandboxRunning {
		writeError(w, http.StatusConflict, "the sandbox this session lives in is stopped")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go s.endWhenUnshared(ctx, cancel, share.ID, s.authenticated(r))
	s.streamSessionEvents(w, r.WithContext(ctx), rec.ID, share.SessionID)
}

const shareRecheckInterval = 15 * time.Second

func (s *Server) endWhenUnshared(ctx context.Context, cancel context.CancelFunc, token string, signedIn bool) {
	ticker := time.NewTicker(shareRecheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			share, err := s.store.SessionShareByID(ctx, token)
			if errors.Is(err, store.ErrNotFound) || err == nil && api.SessionShareAccess(share.Access) != api.SharePublic && !signedIn {
				cancel()
				return
			}
		}
	}
}

func (s *Server) handleSharedSessionImage(w http.ResponseWriter, r *http.Request) {
	share, rec, ok := s.openShare(w, r)
	if !ok {
		return
	}
	if rec.State != api.SandboxRunning {
		writeError(w, http.StatusConflict, "the sandbox this session lives in is stopped")
		return
	}
	s.serveSessionImage(w, r, rec.ID, share.SessionID)
}
