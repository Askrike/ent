package server

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/schedule"
	"github.com/Askrike/ent/internal/store"
	"github.com/Askrike/ent/internal/version"
)

const (
	sessionCookie       = "ent_session"
	secureSessionCookie = "__Host-ent_session"
	sessionTTL          = 30 * 24 * time.Hour
	deviceTTL           = 10 * time.Minute
)

func versionString() string {
	return version.Version
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (s *Server) sign(parts ...string) string {
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(mac.Sum(nil))[:40]
}

func (s *Server) passwordSet(ctx context.Context) bool {
	hash, _ := s.store.Setting(ctx, "password")
	return hash != ""
}

type principal struct {
	user        api.User
	sandboxID   string
	fullAccess  bool
	tokenID     string
	grantID     string
	sessionHash string
	limited     bool
	permissions map[string]bool
}

func (p principal) scoped() bool {
	return p.limited || p.sandboxID != "" && !p.fullAccess
}

func (p principal) admin() bool {
	return p.user.Admin && !p.restricted()
}

type principalKey struct{}

func principalFrom(ctx context.Context) principal {
	p, _ := ctx.Value(principalKey{}).(principal)
	return p
}

func (s *Server) authenticate(r *http.Request) (principal, bool) {
	ctx := r.Context()
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return s.requestTokenPrincipal(r, strings.TrimSpace(strings.TrimPrefix(h, "Bearer ")))
	}
	if !cookieRequestAllowed(r) {
		return principal{}, false
	}
	sessionHash, userID, ok := s.cookieSession(r)
	if !ok {
		return principal{}, false
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || u.Host != s.base.Host {
			return principal{}, false
		}
	}
	user, err := s.store.User(ctx, userID)
	if err != nil || user.Suspended() {
		return principal{}, false
	}
	s.noteSeen(user.ID)
	return principal{user: user, sessionHash: sessionHash}, true
}

func cookieRequestAllowed(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-site", "cross-site":
		return r.Method == http.MethodGet && r.Header.Get("Sec-Fetch-Mode") == "navigate" && r.Header.Get("Sec-Fetch-Dest") != "iframe" && r.Header.Get("Sec-Fetch-Dest") != "frame"
	}
	return true
}

func (s *Server) secureCookies() bool {
	return s.base.Scheme == "https"
}

func (s *Server) sessionCookieName() string {
	if s.secureCookies() {
		return secureSessionCookie
	}
	return sessionCookie
}

func (s *Server) sessionUserID(r *http.Request) (string, bool) {
	_, userID, ok := s.cookieSession(r)
	return userID, ok
}

func (s *Server) cookieSession(r *http.Request) (string, string, bool) {
	c, err := r.Cookie(s.sessionCookieName())
	if err != nil || c.Value == "" {
		return "", "", false
	}
	hash := hashToken(c.Value)
	userID, err := s.store.SessionUser(r.Context(), hash)
	return hash, userID, err == nil
}

func (s *Server) requestTokenPrincipal(r *http.Request, token string) (principal, bool) {
	p, ok := s.tokenPrincipal(r.Context(), token)
	if !ok || !p.reaches(r.Pattern) {
		return principal{}, false
	}
	return p, true
}

func (s *Server) tokenPrincipal(ctx context.Context, token string) (principal, bool) {
	owner, err := s.store.APITokenByHash(ctx, hashToken(token))
	if err != nil {
		return principal{}, false
	}
	user, err := s.store.User(ctx, owner.UserID)
	if err != nil || user.Suspended() {
		return principal{}, false
	}
	s.noteSeen(user.ID)
	if owner.GrantID != "" {
		user.Admin = false
	}
	return principal{user: user, sandboxID: owner.SandboxID, fullAccess: owner.SandboxAdmin, tokenID: owner.TokenID, grantID: owner.GrantID, limited: owner.Limited, permissions: grantedPermissions(owner.Permissions)}, true
}

func (s *Server) authenticated(r *http.Request) bool {
	_, ok := s.authenticate(r)
	return ok
}

func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return s.sandboxAuth(func(w http.ResponseWriter, r *http.Request) {
		if p := principalFrom(r.Context()); p.scoped() {
			writeError(w, http.StatusForbidden, scopedRefusal(p))
			return
		}
		next(w, r)
	})
}

func (s *Server) adminAuth(next http.HandlerFunc) http.HandlerFunc {
	audited := s.audited(next)
	return s.auth(func(w http.ResponseWriter, r *http.Request) {
		if !principalFrom(r.Context()).admin() {
			writeError(w, http.StatusForbidden, "only the admin can do this")
			return
		}
		audited(w, r)
	})
}

func (s *Server) sandboxAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := s.authenticate(r)
		if !ok {
			if s.granularTokenRefused(r) {
				writeError(w, http.StatusForbidden, tokenPermissionRefusal(r.Pattern))
				return
			}
			s.challengeMCPClient(w, r)
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		ctx, cancel := context.WithCancel(context.WithValue(r.Context(), principalKey{}, p))
		defer cancel()
		stop := s.endWhenSignedOut(r, p, cancel)
		defer stop()
		next(w, r.WithContext(ctx))
	}
}

var credentialRecheck = 15 * time.Second

func (s *Server) endWhenSignedOut(r *http.Request, p principal, end context.CancelFunc) func() {
	var mu sync.Mutex
	finished := false
	var timer *time.Timer
	mu.Lock()
	defer mu.Unlock()
	timer = time.AfterFunc(credentialRecheck, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		now, ok := s.authenticate(r.Clone(ctx))
		if !ok || now.user.ID != p.user.ID || now.admin() != p.admin() {
			end()
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if !finished {
			timer.Reset(credentialRecheck)
		}
	})
	return func() {
		mu.Lock()
		finished = true
		mu.Unlock()
		timer.Stop()
	}
}

func (s *Server) manages(ctx context.Context, p principal, rec store.SandboxRecord) bool {
	if p.admin() {
		return true
	}
	if rec.UserID != p.user.ID {
		return false
	}
	if p.restricted() && rec.Admin {
		return false
	}
	if !p.scoped() {
		return true
	}
	if p.limited {
		return !rec.Admin && s.tokenReachesLineage(ctx, p.tokenID, rec)
	}
	parent := rec.ParentID
	for depth := 0; parent != "" && depth < 32; depth++ {
		if parent == p.sandboxID {
			return true
		}
		ancestor, err := s.store.Sandbox(ctx, parent)
		if err != nil {
			return false
		}
		parent = ancestor.ParentID
	}
	return false
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, userID, method string) error {
	user, err := s.store.User(r.Context(), userID)
	if err != nil {
		return err
	}
	if user.Suspended() {
		return suspendedError{user}
	}
	id := randomHex(32)
	if err := s.store.CreateSession(r.Context(), hashToken(id), userID, sessionTTL); err != nil {
		return err
	}
	if err := s.store.TouchLogin(r.Context(), userID); err != nil {
		s.log.Warn("record sign-in", "user", userID, "err", err)
	}
	s.recordSignIn(r, userID, method)
	http.SetCookie(w, &http.Cookie{
		Name:     s.sessionCookieName(),
		Value:    id,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.secureCookies(),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(sessionTTL.Seconds()),
	})
	if s.secureCookies() {
		http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1})
	}
	return nil
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req api.LoginRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	hash, err := s.store.Setting(r.Context(), "password")
	if err != nil || hash == "" {
		writeError(w, http.StatusConflict, "password sign-in is turned off; sign in with GitHub")
		return
	}
	admin, err := s.store.AdminUser(r.Context())
	if err != nil {
		writeError(w, http.StatusConflict, "password sign-in is turned off; sign in with GitHub")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Password)) != nil {
		time.Sleep(500 * time.Millisecond)
		writeError(w, http.StatusUnauthorized, "wrong password")
		return
	}
	if err := s.startSession(w, r, admin.ID, "password"); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(s.sessionCookieName()); err == nil {
		s.store.DeleteSession(r.Context(), hashToken(c.Value))
	}
	http.SetCookie(w, &http.Cookie{Name: s.sessionCookieName(), Value: "", Path: "/", MaxAge: -1, Secure: s.secureCookies()})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

const maxTokenLifetime = 5 * 365 * 24 * time.Hour

func (s *Server) newAPIToken(ctx context.Context, userID, name string, expiresAt *time.Time) (api.APIToken, error) {
	return s.newScopedAPIToken(ctx, userID, name, expiresAt, api.APIToken{})
}

func (s *Server) newScopedAPIToken(ctx context.Context, userID, name string, expiresAt *time.Time, scope api.APIToken) (api.APIToken, error) {
	raw := "ent_" + randomHex(24)
	t := api.APIToken{
		ID:          randomID(10),
		Name:        name,
		Prefix:      raw[:10],
		Token:       raw,
		CreatedAt:   time.Now().UTC(),
		ExpiresAt:   expiresAt,
		Permissions: scope.Permissions,
		Limited:     scope.Limited,
		Sandboxes:   scope.Sandboxes,
	}
	if err := s.store.CreateAPIToken(ctx, t, hashToken(raw), userID); err != nil {
		return t, err
	}
	s.settingsChanged(userID)
	return t, nil
}

func tokenExpiry(expiresIn string, now time.Time) (*time.Time, error) {
	expiresIn = strings.TrimSpace(expiresIn)
	if expiresIn == "" || expiresIn == "never" {
		return nil, nil
	}
	d, err := schedule.ParseEvery(expiresIn)
	if err != nil {
		return nil, fmt.Errorf("a token expiry looks like 12h, 30d or 365d, not %q", expiresIn)
	}
	if d < time.Hour || d > maxTokenLifetime {
		return nil, errors.New("tokens can expire after at least 1 hour and at most 5 years")
	}
	at := now.Add(d).UTC().Truncate(time.Second)
	return &at, nil
}

func (s *Server) handleSignOutEverywhere(w http.ResponseWriter, r *http.Request) {
	var req api.SignOutEverywhereRequest
	if r.ContentLength != 0 {
		if err := readJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	p := principalFrom(r.Context())
	keepSession, keepToken := "", ""
	if req.KeepCurrent {
		keepSession, keepToken = p.sessionHash, p.tokenID
	}
	sessions, tokens, err := s.store.SignOutEverywhere(r.Context(), p.user.ID, keepSession, keepToken)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !req.KeepCurrent && p.sessionHash != "" {
		http.SetCookie(w, &http.Cookie{Name: s.sessionCookieName(), Value: "", Path: "/", MaxAge: -1, Secure: s.secureCookies()})
	}
	writeJSON(w, http.StatusOK, api.SignOutEverywhereResult{EndedSessions: sessions, RevokedTokens: tokens})
}

func (s *Server) tokenReachesLineage(ctx context.Context, tokenID string, rec store.SandboxRecord) bool {
	current := rec
	for range 32 {
		reached, err := s.store.TokenReaches(ctx, tokenID, current.ID)
		if err != nil {
			return false
		}
		if reached {
			return true
		}
		if current.ParentID == "" {
			return false
		}
		if current, err = s.store.Sandbox(ctx, current.ParentID); err != nil {
			return false
		}
	}
	return false
}

func scopedRefusal(p principal) string {
	if p.limited {
		return "this API token is limited to certain sandboxes: it can't reach account settings, tokens, routines or other sandboxes"
	}
	return "sandbox tokens can only manage the sandboxes they created"
}

func grantedPermissions(names []string) map[string]bool {
	if len(names) == 0 {
		return nil
	}
	return api.ImpliedPermissions(names)
}

func (s *Server) granularTokenRefused(r *http.Request) bool {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		return false
	}
	owner, err := s.store.APITokenByHash(r.Context(), hashToken(strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))))
	return err == nil && len(owner.Permissions) > 0
}

func (s *Server) handleListTokens(w http.ResponseWriter, r *http.Request) {
	tokens, err := s.store.ListAPITokens(r.Context(), principalFrom(r.Context()).user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, tokens)
}

func (s *Server) handleCreateToken(w http.ResponseWriter, r *http.Request) {
	var req api.CreateAPITokenRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		req.Name = "token"
	}
	if len([]rune(req.Name)) > 100 {
		writeError(w, http.StatusBadRequest, "token names are at most 100 characters")
		return
	}
	expiresAt, err := tokenExpiry(req.ExpiresIn, time.Now())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	p := principalFrom(r.Context())
	scope, err := s.tokenScope(r.Context(), p, req)
	if err != nil {
		writeFailure(w, err)
		return
	}
	t, err := s.newScopedAPIToken(r.Context(), p.user.ID, req.Name, expiresAt, scope)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, t)
}

func (s *Server) handleDeleteToken(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteAPIToken(r.Context(), r.PathValue("id"), principalFrom(r.Context()).user.ID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "token not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.settingsChanged(principalFrom(r.Context()).user.ID)
	w.WriteHeader(http.StatusNoContent)
}

const (
	userCodeAlphabet = "BCDFGHJKLMNPQRSTVWXZ"
	userCodeGroups   = 3
	userCodeGroupLen = 4
	deviceNameLimit  = 100
)

func userCode() string {
	out := make([]byte, 0, userCodeGroups*(userCodeGroupLen+1))
	for len(out) < cap(out)-1 {
		if len(out)%(userCodeGroupLen+1) == userCodeGroupLen {
			out = append(out, '-')
			continue
		}
		var b [1]byte
		rand.Read(b[:])
		if int(b[0]) >= 256-256%len(userCodeAlphabet) {
			continue
		}
		out = append(out, userCodeAlphabet[int(b[0])%len(userCodeAlphabet)])
	}
	return string(out)
}

func normalizeUserCode(raw string) string {
	var compact []byte
	for _, c := range strings.ToUpper(raw) {
		if c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
			compact = append(compact, byte(c))
		}
	}
	var out []byte
	for i, c := range compact {
		if i > 0 && i%userCodeGroupLen == 0 {
			out = append(out, '-')
		}
		out = append(out, c)
	}
	return string(out)
}

func (s *Server) handleDeviceStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	readJSON(r, &req)
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		req.Name = "cli"
	}
	if len([]rune(req.Name)) > deviceNameLimit {
		req.Name = string([]rune(req.Name)[:deviceNameLimit])
	}
	code := randomHex(24)
	uc := userCode()
	if err := s.store.CreateDeviceCode(r.Context(), hashToken(code), uc, req.Name, deviceTTL); err != nil {
		if errors.Is(err, store.ErrTooManyDeviceCodes) {
			tooManyRequests(w, time.Minute)
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, api.DeviceCode{
		Code:       code,
		UserCode:   uc,
		VerifyURL:  s.cfg.BaseURL + "/device",
		ExpiresAt:  time.Now().Add(deviceTTL).UTC(),
		IntervalMS: 1500,
	})
}

func (s *Server) handleDevicePoll(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code string `json:"code"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	approval, err := s.store.PollDeviceCode(r.Context(), hashToken(req.Code))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if approval.Status != "approved" {
		writeJSON(w, http.StatusOK, api.DevicePoll{Status: approval.Status})
		return
	}
	if u, err := s.store.User(r.Context(), approval.UserID); err != nil || u.Suspended() {
		writeError(w, http.StatusForbidden, suspendedMessage(u))
		return
	}
	t, err := s.newAPIToken(r.Context(), approval.UserID, approval.Name, nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordSignIn(r, approval.UserID, "cli")
	writeJSON(w, http.StatusOK, api.DevicePoll{Status: approval.Status, Token: t.Token})
}

func (s *Server) handleDeviceInfo(w http.ResponseWriter, r *http.Request) {
	uc := normalizeUserCode(r.URL.Query().Get("code"))
	name, err := s.store.DeviceCodeName(r.Context(), uc)
	if err != nil {
		writeError(w, http.StatusNotFound, "code not found or expired")
		return
	}
	writeJSON(w, http.StatusOK, api.DeviceInfo{UserCode: uc, Name: name})
}

func (s *Server) handleDeviceApprove(w http.ResponseWriter, r *http.Request) {
	var req api.DeviceApproveRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	uc := normalizeUserCode(req.UserCode)
	name, err := s.store.DeviceCodeName(r.Context(), uc)
	if err != nil {
		writeError(w, http.StatusNotFound, "code not found or expired")
		return
	}
	if err := s.store.ApproveDeviceCode(r.Context(), uc, principalFrom(r.Context()).user.ID); err != nil {
		writeError(w, http.StatusNotFound, "code not found or expired")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"name": name})
}
