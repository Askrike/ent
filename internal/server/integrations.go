package server

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/store"
)

type claudeSecret struct {
	Token     string     `json:"token"`
	Kind      string     `json:"kind"`
	Account   string     `json:"account,omitempty"`
	UpdatedAt time.Time  `json:"updatedAt"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
}

func (c claudeSecret) integration() api.ClaudeIntegration {
	if c.Token == "" {
		return api.ClaudeIntegration{}
	}
	t := c.UpdatedAt
	return api.ClaudeIntegration{Configured: true, Kind: c.Kind, Hint: tokenHint(c.Token), Account: c.Account, UpdatedAt: &t, ExpiresAt: c.ExpiresAt}
}

func (s *Server) userSetting(ctx context.Context, userID, key string, v any) bool {
	found, err := s.store.SettingJSON(ctx, store.UserSettingKey(userID, key), v)
	return found && err == nil
}

func (s *Server) setUserSetting(ctx context.Context, userID, key string, v any) error {
	return s.store.SetSettingJSON(ctx, store.UserSettingKey(userID, key), v)
}

func currentUserID(r *http.Request) string {
	return principalFrom(r.Context()).user.ID
}

func (s *Server) handleIntegrations(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := principalFrom(ctx).user
	out := api.Integrations{GitHub: s.githubIntegration(ctx, user)}
	var c claudeSecret
	if s.userSetting(ctx, user.ID, "claude", &c) {
		out.Claude = c.integration()
	}
	s.userSetting(ctx, user.ID, "git", &out.Git)
	out.Browser = api.BrowserSettings{Enabled: s.browserEnabled(ctx, user.ID)}
	out.Desktop = api.DesktopSettings{Enabled: s.desktopEnabled(ctx, user.ID)}
	out.SandboxAccess = api.SandboxAccessSettings{Enabled: s.sandboxAccessEnabled(ctx, user.ID)}
	out.SessionModel = api.SessionModelSettings{Model: s.defaultSessionModel(ctx, user.ID)}
	writeJSON(w, http.StatusOK, out)
}

func tokenHint(t string) string {
	if len(t) < 12 {
		return "••••"
	}
	return t[:10] + "…" + t[len(t)-4:]
}

func (s *Server) handleSetClaude(w http.ResponseWriter, r *http.Request) {
	var req api.SetClaudeRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	token := strings.TrimSpace(req.Token)
	if !strings.HasPrefix(token, "sk-ant-") {
		writeError(w, http.StatusBadRequest, "that does not look like a Claude token; sign in with 'bat config claude' or paste the sk-ant-oat… value from 'claude setup-token'")
		return
	}
	kind := "oauth"
	if strings.HasPrefix(token, "sk-ant-api") {
		writeError(w, http.StatusBadRequest, "API keys are not supported here; use a subscription token from 'claude setup-token'")
		return
	}
	if err := s.setUserSetting(r.Context(), currentUserID(r), "claude", claudeSecret{Token: token, Kind: kind, UpdatedAt: time.Now().UTC()}); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	go s.reconfigureUser(currentUserID(r))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleDeleteClaude(w http.ResponseWriter, r *http.Request) {
	s.store.DeleteSetting(r.Context(), store.UserSettingKey(currentUserID(r), "claude"))
	go s.reconfigureUser(currentUserID(r))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSetGit(w http.ResponseWriter, r *http.Request) {
	var req api.GitIdentity
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Email = strings.TrimSpace(req.Email)
	if strings.ContainsAny(req.Name+req.Email, "\n\r") {
		writeError(w, http.StatusBadRequest, "invalid characters")
		return
	}
	if err := s.setUserSetting(r.Context(), currentUserID(r), "git", req); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	go s.reconfigureUser(currentUserID(r))
	writeJSON(w, http.StatusOK, req)
}

func (s *Server) handleListEnv(w http.ResponseWriter, r *http.Request) {
	vars, err := s.store.EnvVars(r.Context(), currentUserID(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for i := range vars {
		if vars[i].Secret {
			vars[i].Value = ""
		}
	}
	writeJSON(w, http.StatusOK, vars)
}

func (s *Server) handleSetEnv(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Vars   map[string]string `json:"vars"`
		Secret *bool             `json:"secret"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	secret := true
	if req.Secret != nil {
		secret = *req.Secret
	}
	for k, v := range req.Vars {
		if !envKeyRe.MatchString(k) {
			writeError(w, http.StatusBadRequest, "invalid environment variable name "+k)
			return
		}
		if err := s.store.SetEnvVar(r.Context(), currentUserID(r), k, v, secret); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	go s.reconfigureUser(currentUserID(r))
	s.handleListEnv(w, r)
}

func (s *Server) handleDeleteEnv(w http.ResponseWriter, r *http.Request) {
	s.store.DeleteEnvVar(r.Context(), currentUserID(r), r.PathValue("key"))
	go s.reconfigureUser(currentUserID(r))
	w.WriteHeader(http.StatusNoContent)
}

type browserSetting struct {
	Disabled bool `json:"disabled"`
}

func (s *Server) browserEnabled(ctx context.Context, userID string) bool {
	var b browserSetting
	s.userSetting(ctx, userID, "browser", &b)
	return !b.Disabled
}

func (s *Server) handleSetBrowser(w http.ResponseWriter, r *http.Request) {
	var req api.BrowserSettings
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.setUserSetting(r.Context(), currentUserID(r), "browser", browserSetting{Disabled: !req.Enabled}); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	go s.reconfigureUser(currentUserID(r))
	writeJSON(w, http.StatusOK, req)
}

type desktopSetting struct {
	Disabled bool `json:"disabled"`
}

func (s *Server) desktopEnabled(ctx context.Context, userID string) bool {
	var d desktopSetting
	s.userSetting(ctx, userID, "desktop", &d)
	return !d.Disabled
}

func (s *Server) handleSetDesktop(w http.ResponseWriter, r *http.Request) {
	var req api.DesktopSettings
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.setUserSetting(r.Context(), currentUserID(r), "desktop", desktopSetting{Disabled: !req.Enabled}); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	go s.reconfigureUser(currentUserID(r))
	writeJSON(w, http.StatusOK, req)
}
