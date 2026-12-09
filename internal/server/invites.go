package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/store"
)

const inviteTTL = 7 * 24 * time.Hour

func (s *Server) issueInvite(ctx context.Context, u api.User) (api.Invite, error) {
	code := randomURLSafe(18)
	expires := time.Now().Add(inviteTTL).UTC()
	if err := s.store.PutInvite(ctx, u.ID, hashToken(code), expires); err != nil {
		return api.Invite{}, err
	}
	link := s.cfg.BaseURL + "/join/" + code
	return api.Invite{Login: u.Login, URL: link, Command: "curl -fsSL " + link + " | sh", ExpiresAt: expires}, nil
}

func (s *Server) handleCreateInvite(w http.ResponseWriter, r *http.Request) {
	u, ok := s.targetUser(w, r)
	if !ok {
		return
	}
	invite, err := s.issueInvite(r.Context(), u)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, invite)
}

func (s *Server) handleJoinScript(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	code := r.PathValue("code")
	if _, err := s.store.InviteUser(r.Context(), hashToken(code)); err != nil {
		w.Write([]byte(expiredInviteScript))
		return
	}
	script := strings.NewReplacer("__BAT_URL__", s.cfg.BaseURL, "__BAT_INVITE__", code).Replace(installCLIScript)
	w.Write([]byte(script))
}

func (s *Server) handleRedeemInvite(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req api.RedeemInviteRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	userID, err := s.store.ConsumeInvite(ctx, hashToken(strings.TrimSpace(req.Code)))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "this invite was already used or has expired; ask the admin for a new one")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	u, err := s.store.User(ctx, userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	t, err := s.newAPIToken(ctx, u.ID, firstNonEmpty(strings.TrimSpace(req.Name), "CLI"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.store.MarkSignedIn(ctx, u.ID)
	s.log.Info("invite redeemed", "login", u.Login)
	writeJSON(w, http.StatusOK, api.RedeemedInvite{Token: t.Token, Login: u.Login})
}

func (s *Server) handleConnectGitHub(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	w.Header().Set("Cache-Control", "no-store")
	p, ok := s.authenticate(r)
	if !ok {
		http.Redirect(w, r, "/auth/github?next=/auth/github/connect", http.StatusFound)
		return
	}
	app, ok := s.githubApp(ctx)
	if !ok {
		previewError(w, http.StatusConflict, "GitHub is not set up", "The admin of this server has not created its GitHub App yet.")
		return
	}
	installs, err := s.userInstallations(ctx, p.user, true)
	if errors.Is(err, errSignInAgain) {
		http.Redirect(w, r, "/auth/github?next=/auth/github/connect", http.StatusFound)
		return
	}
	if err == nil && len(installs) > 0 {
		go s.reconfigureUser(p.user.ID)
		previewError(w, http.StatusOK, "GitHub is connected", "You can close this tab and go back to your terminal.")
		return
	}
	http.Redirect(w, r, s.githubInstallURL(app.Slug)+"?state=connect", http.StatusFound)
}
