package server

import (
	"net/http"

	"github.com/Askrike/ent/internal/api"
)

func (s *Server) handleSetUserAdmin(w http.ResponseWriter, r *http.Request) {
	u, ok := s.targetUser(w, r)
	if !ok {
		return
	}
	auditTarget(r, "user", u.ID, u.Login)
	var req api.SetAdminRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	if req.Admin == u.Admin {
		auditSkip(r)
		s.writeAdminUser(w, r, u.ID)
		return
	}
	if req.Admin {
		if u.Suspended() {
			writeError(w, http.StatusBadRequest, "unsuspend "+u.Login+" before making them an admin")
			return
		}
		if u.GitHubID == 0 {
			writeError(w, http.StatusBadRequest, u.Login+" has not signed in yet; they can become an admin after their first sign-in")
			return
		}
	} else {
		if u.ID == principalFrom(ctx).user.ID {
			writeError(w, http.StatusBadRequest, "you cannot remove your own admin role; ask another admin")
			return
		}
		if owner, err := s.store.AdminUser(ctx); err == nil && owner.ID == u.ID {
			writeError(w, http.StatusBadRequest, u.Login+" owns this server and stays an admin; set ENT_ADMIN_GITHUB to move ownership")
			return
		}
	}
	if err := s.store.SetUserAdmin(ctx, u.ID, req.Admin); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	auditDetail(r, "admin", req.Admin)
	s.log.Info("changed a user's admin role", "login", u.Login, "admin", req.Admin, "by", principalFrom(ctx).user.Login)
	s.seen.Delete(u.ID)
	go s.reconfigureUser(u.ID)
	s.writeAdminUser(w, r, u.ID)
}
