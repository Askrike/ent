package server

import (
	"context"
	"errors"
	"net/http"
	"regexp"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/store"
)

var scratchpadOwnerPattern = regexp.MustCompile(`^/tmp/claude-[0-9]+/[^/]+/([0-9a-fA-F-]{36})(?:/|$)`)

func scratchpadOwner(cwd, own string) string {
	m := scratchpadOwnerPattern.FindStringSubmatch(cwd)
	if m == nil || m[1] == own {
		return ""
	}
	return m[1]
}

func (s *Server) rememberInferredParents(ctx context.Context, sessions []api.ClaudeSession) {
	for _, session := range sessions {
		if session.ParentID == "" {
			continue
		}
		child := store.SessionKey{SandboxID: session.SandboxID, SessionID: session.ID}
		parent := store.SessionKey{SandboxID: session.ParentSandboxID, SessionID: session.ParentID}
		if err := s.store.SetSessionParent(ctx, child, parent); err != nil {
			s.log.Warn("remember session parent", "err", err)
		}
	}
}

func (s *Server) applyParents(ctx context.Context, sessions []api.ClaudeSession) {
	seen := map[string]bool{}
	var sandboxIDs []string
	for _, session := range sessions {
		if !seen[session.SandboxID] {
			seen[session.SandboxID] = true
			sandboxIDs = append(sandboxIDs, session.SandboxID)
		}
	}
	parents, err := s.store.SessionParents(ctx, sandboxIDs)
	if err != nil {
		s.log.Warn("session parents", "err", err)
		return
	}
	for i := range sessions {
		parent, ok := parents[store.SessionKey{SandboxID: sessions[i].SandboxID, SessionID: sessions[i].ID}]
		if ok {
			sessions[i].ParentSandboxID, sessions[i].ParentID = parent.SandboxID, parent.SessionID
		}
	}
}

func (s *Server) recordSessionParent(ctx context.Context, child store.SandboxRecord, sid string, ref api.SessionRef) (api.SessionRef, error) {
	if !sessionIDPattern.MatchString(sid) || !sessionIDPattern.MatchString(ref.SessionID) || ref.SandboxID == "" {
		return ref, failWith(http.StatusBadRequest, "give the parent's sandboxId and sessionId")
	}
	if ref.SandboxID == child.ID && ref.SessionID == sid {
		return ref, failWith(http.StatusBadRequest, "a session can't be its own parent")
	}
	parent, err := s.store.Sandbox(ctx, ref.SandboxID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && parent.UserID != child.UserID) {
		return ref, failWith(http.StatusNotFound, "parent sandbox not found")
	}
	if err != nil {
		return ref, err
	}
	ref.SandboxID = parent.ID
	key := store.SessionKey{SandboxID: child.ID, SessionID: sid}
	if err := s.store.SetSessionParent(ctx, key, store.SessionKey{SandboxID: ref.SandboxID, SessionID: ref.SessionID}); err != nil {
		return ref, err
	}
	s.sessionsChanged(child.ID)
	return ref, nil
}

func (s *Server) handleSetSessionParent(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	var ref api.SessionRef
	if err := readJSON(r, &ref); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := s.recordSessionParent(r.Context(), rec, r.PathValue("sid"), ref); err != nil {
		writeFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
