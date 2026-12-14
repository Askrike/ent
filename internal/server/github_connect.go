package server

import (
	"errors"
	"net/http"
)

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
