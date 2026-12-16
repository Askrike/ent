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

const (
	suspendReasonLimit = 200
	seenEvery          = 5 * time.Minute
	suspendStopReason  = "the account was suspended"
)

type suspendedError struct{ user api.User }

func (e suspendedError) Error() string { return suspendedMessage(e.user) }

func suspendedMessage(u api.User) string {
	msg := "This ent account is suspended."
	if reason := strings.TrimSpace(u.SuspendReason); reason != "" {
		msg += " Reason: " + reason
	}
	return msg + " Contact the admin of this server."
}

func (s *Server) suspendedSignIn(w http.ResponseWriter, r *http.Request, u api.User) {
	s.setLoginErrorCookie(w, suspendedMessage(u))
	http.Redirect(w, r, "/login?error=suspended", http.StatusFound)
}

func (s *Server) ownerSuspended(ctx context.Context, userID string) (api.User, bool) {
	u, err := s.store.User(ctx, userID)
	return u, err == nil && u.Suspended()
}

func (s *Server) refuseSuspended(ctx context.Context, userID string) error {
	if u, suspended := s.ownerSuspended(ctx, userID); suspended {
		return failWith(http.StatusForbidden, suspendedMessage(u))
	}
	return nil
}

func (s *Server) noteSeen(userID string) {
	now := time.Now()
	if last, ok := s.seen.Load(userID); ok && now.Sub(last.(time.Time)) < seenEvery {
		return
	}
	s.seen.Store(userID, now)
	if err := s.store.TouchSeen(context.Background(), userID, now); err != nil {
		s.log.Warn("recording when a user was last seen failed", "user", userID, "err", err)
	}
}

func (s *Server) recordSignIn(r *http.Request, userID, method string) {
	in := api.SignIn{At: time.Now().UTC(), IP: s.clientIP(r), UserAgent: r.UserAgent(), Method: method}
	if err := s.store.RecordSignIn(context.WithoutCancel(r.Context()), userID, in); err != nil {
		s.log.Warn("recording a sign-in failed", "user", userID, "err", err)
	}
}

func (s *Server) handleSuspendUser(w http.ResponseWriter, r *http.Request) {
	u, ok := s.targetUser(w, r)
	if !ok {
		return
	}
	auditTarget(r, "user", u.ID, u.Login)
	var req api.SuspendRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	req.Reason = strings.TrimSpace(req.Reason)
	if req.Reason == "" {
		writeError(w, http.StatusBadRequest, "give a reason; the user sees it when they try to sign in")
		return
	}
	if len([]rune(req.Reason)) > suspendReasonLimit {
		writeError(w, http.StatusBadRequest, "keep the reason under 200 characters")
		return
	}
	if u.Admin {
		writeError(w, http.StatusBadRequest, "admins cannot be suspended; remove their admin role first")
		return
	}
	ctx := r.Context()
	if err := s.store.SuspendUser(ctx, u.ID, req.Reason, time.Now()); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	stopped := s.stopUserSandboxes(context.WithoutCancel(ctx), u.ID, suspendStopReason)
	s.seen.Delete(u.ID)
	auditDetail(r, "reason", req.Reason)
	auditDetail(r, "stopped", len(stopped))
	s.log.Info("suspended a user", "login", u.Login, "by", principalFrom(ctx).user.Login, "stopped", len(stopped))
	s.writeAdminUser(w, r, u.ID)
}

func (s *Server) handleUnsuspendUser(w http.ResponseWriter, r *http.Request) {
	u, ok := s.targetUser(w, r)
	if !ok {
		return
	}
	auditTarget(r, "user", u.ID, u.Login)
	if !u.Suspended() {
		auditSkip(r)
		s.writeAdminUser(w, r, u.ID)
		return
	}
	if err := s.store.UnsuspendUser(r.Context(), u.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	auditDetail(r, "reason", u.SuspendReason)
	s.writeAdminUser(w, r, u.ID)
}

func (s *Server) stopUserSandboxes(ctx context.Context, userID, reason string) []string {
	recs, err := s.store.ListUserSandboxes(ctx, userID)
	if err != nil {
		s.log.Warn("listing sandboxes to stop failed", "user", userID, "err", err)
		return nil
	}
	stopped := []string{}
	for _, rec := range recs {
		if !allocates(rec.State) || rec.State == api.SandboxStopping {
			continue
		}
		if _, _, err := s.stopSandboxBecause(ctx, rec, false, reason); err != nil {
			s.log.Warn("stopping a sandbox failed", "sandbox", rec.Name, "err", err)
			continue
		}
		stopped = append(stopped, rec.ID)
	}
	return stopped
}

func (s *Server) writeAdminUser(w http.ResponseWriter, r *http.Request, id string) {
	row, err := s.store.AdminUserRow(r.Context(), id, time.Now())
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, row)
}
