package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
)

const (
	claudeClientID      = "9d1c250a-e61b-44d9-88ed-5944d1962f5e"
	claudeAuthorizeURL  = "https://claude.com/cai/oauth/authorize"
	claudeTokenURL      = "https://platform.claude.com/v1/oauth/token"
	claudeRedirectURL   = "https://platform.claude.com/oauth/code/callback"
	claudeScope         = "user:inference"
	claudeTokenLifetime = 365 * 24 * time.Hour
	claudeLoginTTL      = 15 * time.Minute
)

type claudeLogin struct {
	verifier string
	userID   string
	created  time.Time
}

type claudeLogins struct {
	mu      sync.Mutex
	pending map[string]claudeLogin
}

func (l *claudeLogins) start(userID string) (state, verifier string) {
	state = randomURLSafe(32)
	verifier = randomURLSafe(32)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.pending == nil {
		l.pending = map[string]claudeLogin{}
	}
	for k, v := range l.pending {
		if time.Since(v.created) > claudeLoginTTL {
			delete(l.pending, k)
		}
	}
	l.pending[state] = claudeLogin{verifier: verifier, userID: userID, created: time.Now()}
	return state, verifier
}

func (l *claudeLogins) verifier(state string) (string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	login, ok := l.pending[state]
	if !ok || time.Since(login.created) > claudeLoginTTL {
		return "", false
	}
	return login.verifier, true
}

func (l *claudeLogins) take(state, userID string) (string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	login, ok := l.pending[state]
	delete(l.pending, state)
	if !ok || login.userID != userID || time.Since(login.created) > claudeLoginTTL {
		return "", false
	}
	return login.verifier, true
}

func randomURLSafe(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func claudeAuthorizeLink(state, verifier string) string {
	q := url.Values{}
	q.Set("code", "true")
	q.Set("client_id", claudeClientID)
	q.Set("response_type", "code")
	q.Set("redirect_uri", claudeRedirectURL)
	q.Set("scope", claudeScope)
	q.Set("code_challenge", pkceChallenge(verifier))
	q.Set("code_challenge_method", "S256")
	q.Set("state", state)
	return claudeAuthorizeURL + "?" + q.Encode()
}

func parseClaudeCode(input, fallbackState string) (code, state string) {
	input = strings.TrimSpace(input)
	if u, err := url.Parse(input); err == nil && u.Scheme != "" && u.Query().Get("code") != "" {
		return u.Query().Get("code"), firstNonEmpty(u.Query().Get("state"), fallbackState)
	}
	code, state, _ = strings.Cut(input, "#")
	return strings.TrimSpace(code), firstNonEmpty(strings.TrimSpace(state), fallbackState)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

type claudeTokenResponse struct {
	AccessToken string `json:"access_token"`
	ExpiresIn   int64  `json:"expires_in"`
	Account     struct {
		Email string `json:"email_address"`
	} `json:"account"`
}

func claudeTokenEndpoint() string {
	if v := os.Getenv("BAT_CLAUDE_TOKEN_URL"); v != "" {
		return v
	}
	return claudeTokenURL
}

func exchangeClaudeCode(ctx context.Context, code, state, verifier string) (claudeTokenResponse, error) {
	var out claudeTokenResponse
	body, _ := json.Marshal(map[string]any{
		"grant_type":    "authorization_code",
		"code":          code,
		"state":         state,
		"client_id":     claudeClientID,
		"redirect_uri":  claudeRedirectURL,
		"code_verifier": verifier,
		"expires_in":    int64(claudeTokenLifetime / time.Second),
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, claudeTokenEndpoint(), bytes.NewReader(body))
	if err != nil {
		return out, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return out, fmt.Errorf("could not reach Claude: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized {
			return out, errors.New("Claude rejected the code; it may have expired or been used already, so start the sign-in again")
		}
		if resp.StatusCode == http.StatusTooManyRequests {
			return out, errors.New("Claude is rate limiting sign-ins right now; wait a minute and start the sign-in again")
		}
		return out, fmt.Errorf("Claude token exchange failed: %s", resp.Status)
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.AccessToken == "" {
		return out, errors.New("Claude returned an unexpected response")
	}
	return out, nil
}

func (s *Server) handleClaudeLoginStart(w http.ResponseWriter, r *http.Request) {
	state, verifier := s.claudeLogins.start(currentUserID(r))
	writeJSON(w, http.StatusOK, api.ClaudeLoginStart{URL: claudeAuthorizeLink(state, verifier), ShortURL: s.cfg.BaseURL + "/auth/claude/" + state, State: state})
}

func (s *Server) handleClaudeLoginRedirect(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	state := r.PathValue("state")
	verifier, ok := s.claudeLogins.verifier(state)
	if !ok {
		previewError(w, http.StatusNotFound, "Sign-in link expired", "Start the Claude sign-in again from your terminal or the båt dashboard.")
		return
	}
	http.Redirect(w, r, claudeAuthorizeLink(state, verifier), http.StatusFound)
}

func (s *Server) handleClaudeLoginComplete(w http.ResponseWriter, r *http.Request) {
	var req api.ClaudeLoginComplete
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	code, state := parseClaudeCode(req.Code, req.State)
	if code == "" || state == "" {
		writeError(w, http.StatusBadRequest, "paste the whole code Claude showed you")
		return
	}
	verifier, ok := s.claudeLogins.take(state, currentUserID(r))
	if !ok {
		writeError(w, http.StatusBadRequest, "this sign-in expired or was already used; start again")
		return
	}
	tok, err := exchangeClaudeCode(r.Context(), code, state, verifier)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	now := time.Now().UTC()
	secret := claudeSecret{Token: tok.AccessToken, Kind: "oauth", Account: tok.Account.Email, UpdatedAt: now}
	if tok.ExpiresIn > 0 {
		exp := now.Add(time.Duration(tok.ExpiresIn) * time.Second)
		secret.ExpiresAt = &exp
	}
	saved, err := s.addClaudeAccount(r.Context(), currentUserID(r), secret, req.Activate)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, saved.integration())
}
