package server

import (
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
)

const loginLinkTTL = time.Minute

type loginLink struct {
	userID  string
	expires time.Time
}

type loginLinks struct {
	mu    sync.Mutex
	links map[string]loginLink
}

func (l *loginLinks) issue(codeHash, userID string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.links == nil {
		l.links = map[string]loginLink{}
	}
	for h, link := range l.links {
		if now.After(link.expires) {
			delete(l.links, h)
		}
	}
	l.links[codeHash] = loginLink{userID: userID, expires: now.Add(loginLinkTTL)}
}

func (l *loginLinks) consume(codeHash string, now time.Time) (string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	link, ok := l.links[codeHash]
	delete(l.links, codeHash)
	return link.userID, ok && now.Before(link.expires)
}

func (s *Server) bearerPrincipal(r *http.Request) (principal, bool) {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		return principal{}, false
	}
	return s.tokenPrincipal(r.Context(), strings.TrimSpace(strings.TrimPrefix(h, "Bearer ")))
}

func (s *Server) handleCreateLoginLink(w http.ResponseWriter, r *http.Request) {
	p, ok := s.bearerPrincipal(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "an API token is required")
		return
	}
	if p.scoped() {
		writeError(w, http.StatusForbidden, "only an admin sandbox can sign in to the dashboard")
		return
	}
	code := randomHex(24)
	s.loginLinks.issue(hashToken(code), p.user.ID, time.Now())
	writeJSON(w, http.StatusCreated, api.LoginLink{
		URL:       s.cfg.BaseURL + "/auth/link?code=" + code,
		ExpiresAt: time.Now().Add(loginLinkTTL).UTC(),
	})
}

func (s *Server) handleLoginLink(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	userID, ok := s.loginLinks.consume(hashToken(r.URL.Query().Get("code")), time.Now())
	if !ok {
		if _, signedIn := s.sessionUserID(r); signedIn {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, "/login?error=link_expired", http.StatusSeeOther)
		return
	}
	if current, signedIn := s.sessionUserID(r); signedIn && current != userID {
		previewError(w, http.StatusConflict, "Already signed in", "This browser is signed in to båt as someone else. Sign out first, then open a new sign-in link.")
		return
	}
	if err := s.startSession(w, r, userID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
