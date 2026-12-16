package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/Askrike/ent/internal/api"
)

const (
	signupSettingKey = "signup"
	signupLimitMax   = 1_000_000
)

var errSignupFull = errors.New("This server isn't taking new accounts right now.")

type signupPolicy struct {
	Mode  string `json:"mode"`
	Limit int    `json:"limit"`
}

func (s *Server) signupPolicy(ctx context.Context) (signupPolicy, error) {
	var saved signupPolicy
	found, err := s.store.SettingJSON(ctx, signupSettingKey, &saved)
	if err != nil {
		return signupPolicy{}, err
	}
	if !found {
		return signupPolicy{Mode: s.cfg.Signup}, nil
	}
	if saved.Mode, err = signupMode(saved.Mode); err != nil {
		return signupPolicy{}, err
	}
	return saved, nil
}

func (s *Server) signupSettings(ctx context.Context) (api.Signup, error) {
	policy, err := s.signupPolicy(ctx)
	if err != nil {
		return api.Signup{}, err
	}
	accounts, err := s.store.CountUsers(ctx)
	if err != nil {
		return api.Signup{}, err
	}
	return api.Signup{Mode: policy.Mode, Limit: policy.Limit, Accounts: accounts}, nil
}

func signupHasRoom(limit, accounts int) bool {
	return limit <= 0 || accounts < limit
}

func (s *Server) signupStatus(ctx context.Context) string {
	settings, err := s.signupSettings(ctx)
	if err != nil || settings.Mode != signupOpen || !signupHasRoom(settings.Limit, settings.Accounts) {
		return signupInvite
	}
	return signupOpen
}

func (s *Server) signUp(ctx context.Context, profile githubProfile, limit int) (api.User, error) {
	accounts, err := s.store.CountUsers(ctx)
	if err != nil {
		return api.User{}, err
	}
	if !signupHasRoom(limit, accounts) {
		s.log.Info("open signup: refused a new account because the limit is reached", "login", profile.Login, "limit", limit)
		return api.User{}, errSignupFull
	}
	u := api.User{ID: "u" + randomID(10), GitHubID: profile.ID, Login: profile.Login, Name: profile.Name, AvatarURL: profile.AvatarURL, Quota: s.cfg.DefaultQuota, CreatedAt: time.Now().UTC(), GitHubCreatedAt: profile.CreatedAt}
	if err := s.store.CreateUser(ctx, u); err != nil {
		return api.User{}, err
	}
	s.log.Info("open signup: created an account", "login", profile.Login)
	return u, nil
}

func (s *Server) handleSetSignup(w http.ResponseWriter, r *http.Request) {
	var req signupPolicy
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	mode, err := signupMode(req.Mode)
	if err != nil {
		writeError(w, http.StatusBadRequest, "mode must be invite or open")
		return
	}
	if req.Limit < 0 || req.Limit > signupLimitMax {
		writeError(w, http.StatusBadRequest, "limit must be 0 (no limit) or a positive number of accounts")
		return
	}
	policy := signupPolicy{Mode: mode, Limit: req.Limit}
	if err := s.store.SetSettingJSON(r.Context(), signupSettingKey, policy); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	auditDetail(r, "mode", policy.Mode)
	auditDetail(r, "limit", policy.Limit)
	settings, err := s.signupSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, settings)
}
