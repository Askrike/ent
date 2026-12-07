package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/store"
	"github.com/anforsm/bat.dev/internal/version"
)

const (
	sessionCookie = "bat_session"
	sessionTTL    = 30 * 24 * time.Hour
	deviceTTL     = 10 * time.Minute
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

func (s *Server) setPassword(ctx context.Context, password string) error {
	if len(password) < 8 {
		return errors.New("password must be at least 8 characters")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return s.store.SetSetting(ctx, "password", string(hash))
}

type principal struct {
	sandboxID string
	admin     bool
}

func (p principal) scoped() bool {
	return p.sandboxID != "" && !p.admin
}

type principalKey struct{}

func principalFrom(ctx context.Context) principal {
	p, _ := ctx.Value(principalKey{}).(principal)
	return p
}

func (s *Server) authenticate(r *http.Request) (principal, bool) {
	ctx := r.Context()
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return s.tokenPrincipal(ctx, strings.TrimSpace(strings.TrimPrefix(h, "Bearer ")))
	}
	if token := r.URL.Query().Get("access_token"); token != "" && strings.HasPrefix(token, "bat_") {
		return s.tokenPrincipal(ctx, token)
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return principal{}, false
	}
	ok, _ := s.store.ValidSession(ctx, hashToken(c.Value))
	if !ok {
		return principal{}, false
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || u.Host != s.base.Host {
			return principal{}, false
		}
	}
	return principal{}, true
}

func (s *Server) tokenPrincipal(ctx context.Context, token string) (principal, bool) {
	_, sandboxID, admin, err := s.store.APITokenByHash(ctx, hashToken(token))
	if err != nil {
		return principal{}, false
	}
	return principal{sandboxID: sandboxID, admin: admin}, true
}

func (s *Server) authenticated(r *http.Request) bool {
	_, ok := s.authenticate(r)
	return ok
}

func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := s.authenticate(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if p.scoped() {
			writeError(w, http.StatusForbidden, "sandbox tokens can only manage the sandboxes they created")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, p)))
	}
}

func (s *Server) sandboxAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := s.authenticate(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, p)))
	}
}

func (s *Server) manages(ctx context.Context, p principal, rec store.SandboxRecord) bool {
	if !p.scoped() {
		return true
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

func (s *Server) startSession(w http.ResponseWriter, r *http.Request) error {
	id := randomHex(32)
	if err := s.store.CreateSession(r.Context(), hashToken(id), sessionTTL); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    id,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.base.Scheme == "https",
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(sessionTTL.Seconds()),
	})
	return nil
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	existing, err := s.store.Setting(r.Context(), "password")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if existing != "" {
		writeError(w, http.StatusConflict, "already set up")
		return
	}
	var req api.SetupRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.setPassword(r.Context(), req.Password); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.startSession(w, r); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req api.LoginRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	hash, err := s.store.Setting(r.Context(), "password")
	if err != nil || hash == "" {
		writeError(w, http.StatusConflict, "setup required")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Password)) != nil {
		time.Sleep(500 * time.Millisecond)
		writeError(w, http.StatusUnauthorized, "wrong password")
		return
	}
	if err := s.startSession(w, r); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		s.store.DeleteSession(r.Context(), hashToken(c.Value))
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	var req api.SetupRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.setPassword(r.Context(), req.Password); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) newAPIToken(ctx context.Context, name string) (api.APIToken, error) {
	raw := "bat_" + randomHex(24)
	t := api.APIToken{
		ID:        randomID(10),
		Name:      name,
		Prefix:    raw[:10],
		Token:     raw,
		CreatedAt: time.Now().UTC(),
	}
	if err := s.store.CreateAPIToken(ctx, t, hashToken(raw)); err != nil {
		return t, err
	}
	return t, nil
}

func (s *Server) handleListTokens(w http.ResponseWriter, r *http.Request) {
	tokens, err := s.store.ListAPITokens(r.Context())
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
	if strings.TrimSpace(req.Name) == "" {
		req.Name = "token"
	}
	t, err := s.newAPIToken(r.Context(), req.Name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, t)
}

func (s *Server) handleDeleteToken(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteAPIToken(r.Context(), r.PathValue("id")); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "token not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func userCode() string {
	const alphabet = "BCDFGHJKLMNPQRSTVWXZ"
	b := []byte(randomHex(8))
	out := make([]byte, 0, 9)
	for i := 0; i < 8; i++ {
		if i == 4 {
			out = append(out, '-')
		}
		out = append(out, alphabet[int(b[i]+byte(i*7))%len(alphabet)])
	}
	return string(out)
}

func (s *Server) handleDeviceStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	readJSON(r, &req)
	if req.Name == "" {
		req.Name = "cli"
	}
	code := randomHex(24)
	uc := userCode()
	if err := s.store.CreateDeviceCode(r.Context(), hashToken(code), uc, req.Name, deviceTTL); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, api.DeviceCode{
		Code:       code,
		UserCode:   uc,
		VerifyURL:  s.cfg.BaseURL + "/device?code=" + uc,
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
	status, token, err := s.store.PollDeviceCode(r.Context(), hashToken(req.Code))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, api.DevicePoll{Status: status, Token: token})
}

func (s *Server) handleDeviceApprove(w http.ResponseWriter, r *http.Request) {
	var req api.DeviceApproveRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	uc := strings.ToUpper(strings.TrimSpace(req.UserCode))
	name, err := s.store.DeviceCodeName(r.Context(), uc)
	if err != nil {
		writeError(w, http.StatusNotFound, "code not found or expired")
		return
	}
	t, err := s.newAPIToken(r.Context(), name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.store.ApproveDeviceCode(r.Context(), uc, t.Token); err != nil {
		s.store.DeleteAPIToken(r.Context(), t.ID)
		writeError(w, http.StatusNotFound, "code not found or expired")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"name": name})
}
