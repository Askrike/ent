package server

import (
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Askrike/ent/internal/api"
)

const loginLinkTTL = time.Minute

type loginLink struct {
	userID  string
	next    string
	expires time.Time
}

type loginLinks struct {
	mu    sync.Mutex
	links map[string]loginLink
}

func (l *loginLinks) issue(codeHash, userID, next string, now time.Time) {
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
	l.links[codeHash] = loginLink{userID: userID, next: safeNext(next), expires: now.Add(loginLinkTTL)}
}

func (l *loginLinks) peek(codeHash string, now time.Time) (string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	link, ok := l.links[codeHash]
	return link.userID, ok && now.Before(link.expires)
}

func (l *loginLinks) consume(codeHash string, now time.Time) (loginLink, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	link, ok := l.links[codeHash]
	delete(l.links, codeHash)
	return link, ok && now.Before(link.expires)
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
	var req api.LoginLinkRequest
	if r.ContentLength != 0 {
		if err := readJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	next := safeNext(strings.TrimSpace(req.Next))
	code := randomHex(24)
	s.loginLinks.issue(hashToken(code), p.user.ID, next, time.Now())
	writeJSON(w, http.StatusCreated, api.LoginLink{
		URL:       s.cfg.BaseURL + "/auth/link?code=" + code,
		Next:      next,
		ExpiresAt: time.Now().Add(loginLinkTTL).UTC(),
	})
}

func userInitiatedNavigation(r *http.Request) bool {
	return r.Header.Get("Sec-Fetch-Site") == "none"
}

func (s *Server) sameOriginPost(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin":
		return true
	case "":
		origin, err := url.Parse(r.Header.Get("Origin"))
		return err == nil && origin.Scheme == s.base.Scheme && origin.Host == s.base.Host
	}
	return false
}

func (s *Server) handleLoginLink(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	code := r.URL.Query().Get("code")
	userID, ok := s.loginLinks.peek(hashToken(code), time.Now())
	if !ok {
		s.expiredLoginLink(w, r)
		return
	}
	current, signedIn := s.sessionUserID(r)
	if signedIn && current != userID {
		previewError(w, http.StatusConflict, "Already signed in", "This browser is signed in to ent as someone else. Sign out first, then open a new sign-in link.")
		return
	}
	if signedIn || userInitiatedNavigation(r) {
		s.finishLoginLink(w, r, code)
		return
	}
	user, err := s.store.User(r.Context(), userID)
	if err != nil {
		s.expiredLoginLink(w, r)
		return
	}
	confirmLoginPage(w, user.Login, code)
}

func (s *Server) handleConfirmLoginLink(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.sameOriginPost(r) {
		previewError(w, http.StatusForbidden, "Sign-in refused", "This sign-in did not come from ent's own page. Open the sign-in link again.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	code := r.PostFormValue("code")
	userID, ok := s.loginLinks.peek(hashToken(code), time.Now())
	if !ok {
		s.expiredLoginLink(w, r)
		return
	}
	if current, signedIn := s.sessionUserID(r); signedIn && current != userID {
		previewError(w, http.StatusConflict, "Already signed in", "This browser is signed in to ent as someone else. Sign out first, then open a new sign-in link.")
		return
	}
	s.finishLoginLink(w, r, code)
}

func (s *Server) expiredLoginLink(w http.ResponseWriter, r *http.Request) {
	if _, signedIn := s.sessionUserID(r); signedIn {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/login?error=link_expired", http.StatusSeeOther)
}

func (s *Server) finishLoginLink(w http.ResponseWriter, r *http.Request, code string) {
	link, ok := s.loginLinks.consume(hashToken(code), time.Now())
	if !ok {
		s.expiredLoginLink(w, r)
		return
	}
	if current, signedIn := s.sessionUserID(r); signedIn && current == link.userID {
		http.Redirect(w, r, link.next, http.StatusSeeOther)
		return
	}
	if err := s.startSession(w, r, link.userID, "login link"); err != nil {
		var suspended suspendedError
		if errors.As(err, &suspended) {
			s.suspendedSignIn(w, r, suspended.user)
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	http.Redirect(w, r, link.next, http.StatusSeeOther)
}

var confirmLoginTemplate = template.Must(template.New("confirm").Parse(`<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="referrer" content="no-referrer"><link rel="icon" type="image/svg+xml" href="/favicon.svg"><title>Sign in to ent</title><style>:root{color-scheme:light dark}body{margin:0;min-height:100vh;display:grid;place-items:center;background:#fff;color:#171717;font:14px/1.5 ui-sans-serif,system-ui,-apple-system,'Segoe UI',Roboto,sans-serif;-webkit-font-smoothing:antialiased}main{max-width:440px;padding:32px}h1{font-size:18px;font-weight:600;letter-spacing:-.01em;margin:0 0 6px}p{color:#5f5f5f;margin:0 0 20px}.k{display:inline-block;margin-bottom:20px;font-weight:600;color:#171717}button{font:inherit;font-weight:500;padding:8px 14px;border-radius:8px;border:1px solid #171717;background:#171717;color:#fff;cursor:pointer}a{color:inherit;margin-left:12px}@media (prefers-color-scheme:dark){body{background:#0a0a0a;color:#ededed}p{color:#a1a1a1}.k{color:#ededed}button{background:#ededed;color:#0a0a0a;border-color:#ededed}}</style></head><body><main><div class="k">ent</div><h1>Sign in as @{{.Login}}?</h1><p>This link signs this browser in to ent as <strong>@{{.Login}}</strong>. Continue only if you asked for it yourself, for example with <code>ent dashboard-link</code>.</p><form method="post" action="/auth/link"><input type="hidden" name="code" value="{{.Code}}"><button type="submit">Sign in as @{{.Login}}</button><a href="/login">Cancel</a></form></main></body></html>`))

func confirmLoginPage(w http.ResponseWriter, login, code string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	confirmLoginTemplate.Execute(w, struct{ Login, Code string }{login, code})
}
