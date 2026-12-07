package server

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/anforsm/bat.dev/internal/api"
)

type githubApp struct {
	AppID          int64   `json:"appId"`
	Slug           string  `json:"slug"`
	HTMLURL        string  `json:"htmlUrl"`
	ClientID       string  `json:"clientId"`
	ClientSecret   string  `json:"clientSecret"`
	PEM            string  `json:"pem"`
	InstallationID int64   `json:"installationId"`
	Account        string  `json:"account"`
	AccountID      int64   `json:"accountId"`
	Owner          string  `json:"owner"`
	OwnerID        int64   `json:"ownerId"`
	OwnerType      string  `json:"ownerType"`
	Trusted        []int64 `json:"trusted"`
}

func (app githubApp) trusts(inst githubInstallation) bool {
	if inst.ID == app.InstallationID || app.OwnerID != 0 && inst.Account.ID == app.OwnerID {
		return true
	}
	for _, id := range app.Trusted {
		if id == inst.ID {
			return true
		}
	}
	return false
}

func (app githubApp) settingsURL() string {
	if app.OwnerType == "Organization" {
		return "https://github.com/organizations/" + url.PathEscape(app.Owner) + "/settings/apps/" + url.PathEscape(app.Slug)
	}
	return "https://github.com/settings/apps/" + url.PathEscape(app.Slug)
}

type cachedToken struct {
	token   string
	expires time.Time
}

var (
	ghTokenMu    sync.Mutex
	ghTokenCache = map[int64]cachedToken{}
	ghHTTP       = &http.Client{Timeout: 30 * time.Second}
)

const githubAPI = "https://api.github.com"

func (s *Server) githubApp(ctx context.Context) (githubApp, bool) {
	var app githubApp
	found, err := s.store.SettingJSON(ctx, "github", &app)
	return app, found && err == nil && app.AppID != 0
}

func (s *Server) githubAppWithOwner(ctx context.Context) (githubApp, bool) {
	app, ok := s.githubApp(ctx)
	if !ok || app.OwnerID != 0 {
		return app, ok
	}
	var info struct {
		Owner githubAccount `json:"owner"`
	}
	if err := s.githubAppRequest(ctx, app, http.MethodGet, "/app", &info); err != nil || info.Owner.ID == 0 {
		return app, true
	}
	app.Owner, app.OwnerID, app.OwnerType = info.Owner.Login, info.Owner.ID, info.Owner.Type
	s.store.SetSettingJSON(ctx, "github", app)
	return app, true
}

var (
	ghVisibilityMu sync.Mutex
	ghVisibility   = map[string]cachedVisibility{}
)

type cachedVisibility struct {
	public  bool
	checked time.Time
}

func githubAppIsPublic(ctx context.Context, slug string) (bool, bool) {
	ghVisibilityMu.Lock()
	defer ghVisibilityMu.Unlock()
	if c, ok := ghVisibility[slug]; ok && time.Since(c.checked) < 10*time.Minute {
		return c.public, true
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, "https://github.com/apps/"+url.PathEscape(slug), nil)
	if err != nil {
		return false, false
	}
	resp, err := ghHTTP.Do(req)
	if err != nil {
		return false, false
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotFound {
		return false, false
	}
	public := resp.StatusCode == http.StatusOK
	ghVisibility[slug] = cachedVisibility{public: public, checked: time.Now()}
	return public, true
}

func (s *Server) githubIntegration(ctx context.Context) api.GitHubIntegration {
	app, ok := s.githubAppWithOwner(ctx)
	if !ok {
		var pat githubPAT
		if found, _ := s.store.SettingJSON(ctx, "github_pat", &pat); found && pat.Token != "" {
			return api.GitHubIntegration{Installed: true, Account: pat.Account, Mode: "token"}
		}
		return api.GitHubIntegration{}
	}
	out := api.GitHubIntegration{
		Configured:     true,
		Installed:      app.InstallationID != 0,
		AppID:          app.AppID,
		AppSlug:        app.Slug,
		AppURL:         app.HTMLURL,
		InstallURL:     s.githubInstallURL(app.Slug),
		InstallationID: app.InstallationID,
		Account:        app.Account,
		Owner:          app.Owner,
		Mode:           "app",
	}
	if public, known := githubAppIsPublic(ctx, app.Slug); known && !public {
		out.Private = true
		out.VisibilityURL = app.settingsURL() + "/advanced"
	}
	if out.Installed {
		if installs, err := s.githubInstallations(ctx, app, false); err == nil {
			for _, inst := range installs {
				out.Accounts = append(out.Accounts, inst.Account.Login)
			}
		}
	}
	return out
}

func (s *Server) handleGitHubManifest(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Org  string `json:"org"`
		Name string `json:"name"`
	}
	readJSON(r, &req)
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "bat-" + randomID(6)
	}
	exp := strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)
	state := exp + "." + s.sign("github-manifest", exp)
	manifest := map[string]any{
		"name":            name,
		"url":             s.cfg.BaseURL,
		"redirect_url":    s.cfg.BaseURL + "/api/v1/integrations/github/callback",
		"setup_url":       s.cfg.BaseURL + "/api/v1/integrations/github/setup",
		"setup_on_update": true,
		"public":          true,
		"hook_attributes": map[string]any{"url": s.cfg.BaseURL + "/api/v1/integrations/github/webhook", "active": false},
		"default_permissions": map[string]string{
			"contents":      "write",
			"pull_requests": "write",
			"issues":        "write",
			"workflows":     "write",
			"actions":       "read",
			"checks":        "read",
			"metadata":      "read",
		},
		"default_events": []string{},
	}
	action := "https://github.com/settings/apps/new?state=" + url.QueryEscape(state)
	if org := strings.TrimSpace(req.Org); org != "" {
		action = "https://github.com/organizations/" + url.PathEscape(org) + "/settings/apps/new?state=" + url.QueryEscape(state)
	}
	b, _ := json.Marshal(manifest)
	writeJSON(w, http.StatusOK, map[string]string{"action": action, "manifest": string(b)})
}

func (s *Server) validState(state, purpose string) bool {
	exp, sig, ok := strings.Cut(state, ".")
	if !ok {
		return false
	}
	n, err := strconv.ParseInt(exp, 10, 64)
	if err != nil || time.Now().Unix() > n {
		return false
	}
	return sig == s.sign(purpose, exp)
}

func (s *Server) handleGitHubCallback(w http.ResponseWriter, r *http.Request) {
	if !s.validState(r.URL.Query().Get("state"), "github-manifest") {
		http.Error(w, "invalid or expired state; start again from the dashboard", http.StatusBadRequest)
		return
	}
	code := r.URL.Query().Get("code")
	if code == "" {
		http.Error(w, "missing code", http.StatusBadRequest)
		return
	}
	req, _ := http.NewRequestWithContext(r.Context(), http.MethodPost, githubAPI+"/app-manifests/"+url.PathEscape(code)+"/conversions", nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := ghHTTP.Do(req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		http.Error(w, "GitHub rejected the manifest conversion: "+string(body), http.StatusBadGateway)
		return
	}
	var conv struct {
		ID           int64         `json:"id"`
		Slug         string        `json:"slug"`
		HTMLURL      string        `json:"html_url"`
		ClientID     string        `json:"client_id"`
		ClientSecret string        `json:"client_secret"`
		PEM          string        `json:"pem"`
		Owner        githubAccount `json:"owner"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&conv); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	app := githubApp{AppID: conv.ID, Slug: conv.Slug, HTMLURL: conv.HTMLURL, ClientID: conv.ClientID, ClientSecret: conv.ClientSecret, PEM: conv.PEM, Owner: conv.Owner.Login, OwnerID: conv.Owner.ID, OwnerType: conv.Owner.Type}
	if err := s.store.SetSettingJSON(r.Context(), "github", app); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	resetGitHubToken()
	http.Redirect(w, r, s.githubInstallURL(conv.Slug), http.StatusFound)
}

func (s *Server) githubInstallURL(slug string) string {
	exp := strconv.FormatInt(time.Now().Add(24*time.Hour).Unix(), 10)
	state := exp + "." + s.sign("github-install", exp)
	return "https://github.com/apps/" + url.PathEscape(slug) + "/installations/new?state=" + url.QueryEscape(state)
}

func (s *Server) handleGitHubSetup(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.URL.Query().Get("installation_id"), 10, 64)
	if id != 0 && !s.authenticated(r) {
		http.Redirect(w, r, s.cfg.BaseURL+"/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusFound)
		return
	}
	if id != 0 {
		if err := s.adoptInstallation(r.Context(), id, s.validState(r.URL.Query().Get("state"), "github-install")); err != nil {
			http.Redirect(w, r, s.cfg.BaseURL+"/settings?github=error&message="+url.QueryEscape(err.Error()), http.StatusFound)
			return
		}
	}
	http.Redirect(w, r, s.cfg.BaseURL+"/settings?github=connected", http.StatusFound)
}

func (s *Server) adoptInstallation(ctx context.Context, id int64, approved bool) error {
	app, ok := s.githubApp(ctx)
	if !ok {
		return errors.New("no GitHub App configured")
	}
	var inst githubInstallation
	if err := s.githubAppRequest(ctx, app, http.MethodGet, fmt.Sprintf("/app/installations/%d", id), &inst); err != nil {
		return err
	}
	if !app.trusts(inst) {
		if !approved {
			return fmt.Errorf("båt did not start this installation on %s, so it was not connected; use Add organization in the båt dashboard to install the app there", inst.Account.Login)
		}
		app.Trusted = append(app.Trusted, inst.ID)
	}
	if app.InstallationID == 0 || inst.Account.Type == "User" || !s.installationExists(ctx, app, app.InstallationID) {
		app.InstallationID = inst.ID
		app.Account = inst.Account.Login
		app.AccountID = inst.Account.ID
	}
	if err := s.store.SetSettingJSON(ctx, "github", app); err != nil {
		return err
	}
	resetGitHubToken()
	go s.reconfigureAll()
	return nil
}

func (s *Server) handleGitHubSync(w http.ResponseWriter, r *http.Request) {
	app, ok := s.githubAppWithOwner(r.Context())
	if !ok {
		writeError(w, http.StatusConflict, "no GitHub App configured")
		return
	}
	resetGitHubToken()
	ghVisibilityMu.Lock()
	delete(ghVisibility, app.Slug)
	ghVisibilityMu.Unlock()
	installs, err := s.githubInstallations(r.Context(), app, true)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if len(installs) == 0 {
		writeError(w, http.StatusConflict, "the GitHub App is not installed on any account you approved yet; install it from the båt dashboard while signed in")
		return
	}
	pick := installs[0]
	for _, inst := range installs {
		if inst.ID == app.InstallationID || inst.Account.Type == "User" && pick.ID != app.InstallationID {
			pick = inst
		}
	}
	if err := s.adoptInstallation(r.Context(), pick.ID, false); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	go s.reconfigureAll()
	writeJSON(w, http.StatusOK, s.githubIntegration(r.Context()))
}

func (s *Server) handleDeleteGitHub(w http.ResponseWriter, r *http.Request) {
	s.store.DeleteSetting(r.Context(), "github")
	resetGitHubToken()
	go s.reconfigureAll()
	w.WriteHeader(http.StatusNoContent)
}

func resetGitHubToken() {
	ghTokenMu.Lock()
	ghTokenCache = map[int64]cachedToken{}
	ghTokenMu.Unlock()
	ghInstallMu.Lock()
	ghInstalls = nil
	ghInstallMu.Unlock()
}

func (s *Server) appJWT(app githubApp) (string, error) {
	block, _ := pem.Decode([]byte(app.PEM))
	if block == nil {
		return "", errors.New("invalid GitHub App private key")
	}
	var key any
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		if key, err = x509.ParsePKCS8PrivateKey(block.Bytes); err != nil {
			return "", err
		}
	}
	return jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iat": time.Now().Add(-time.Minute).Unix(),
		"exp": time.Now().Add(9 * time.Minute).Unix(),
		"iss": strconv.FormatInt(app.AppID, 10),
	}).SignedString(key)
}

func (s *Server) githubAppRequest(ctx context.Context, app githubApp, method, path string, out any) error {
	token, err := s.appJWT(app)
	if err != nil {
		return err
	}
	return githubDo(ctx, method, path, "Bearer "+token, out)
}

func githubDo(ctx context.Context, method, path, auth string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, githubAPI+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", auth)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := ghHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("GitHub API %s %s: %s: %s", method, path, resp.Status, strings.TrimSpace(string(body)))
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

type githubAccount struct {
	Login string `json:"login"`
	ID    int64  `json:"id"`
	Type  string `json:"type"`
}

type githubInstallation struct {
	ID      int64         `json:"id"`
	Account githubAccount `json:"account"`
}

var (
	ghInstallMu      sync.Mutex
	ghInstalls       []githubInstallation
	ghInstallsLoaded time.Time
)

func (s *Server) githubInstallations(ctx context.Context, app githubApp, fresh bool) ([]githubInstallation, error) {
	ghInstallMu.Lock()
	defer ghInstallMu.Unlock()
	if !fresh && ghInstalls != nil && time.Since(ghInstallsLoaded) < 5*time.Minute {
		return ghInstalls, nil
	}
	var all []githubInstallation
	for page := 1; page <= 10; page++ {
		var batch []githubInstallation
		if err := s.githubAppRequest(ctx, app, http.MethodGet, fmt.Sprintf("/app/installations?per_page=100&page=%d", page), &batch); err != nil {
			return nil, err
		}
		for _, inst := range batch {
			if app.trusts(inst) {
				all = append(all, inst)
			}
		}
		if len(batch) < 100 {
			break
		}
	}
	ghInstalls = all
	ghInstallsLoaded = time.Now()
	return all, nil
}

func (s *Server) installationFor(ctx context.Context, app githubApp, owner string) (githubInstallation, error) {
	var fallback githubInstallation
	fallback.ID = app.InstallationID
	fallback.Account.Login = app.Account
	if owner == "" {
		return fallback, nil
	}
	for _, fresh := range []bool{false, true} {
		installs, err := s.githubInstallations(ctx, app, fresh)
		if err != nil {
			return fallback, nil
		}
		for _, inst := range installs {
			if strings.EqualFold(inst.Account.Login, owner) {
				return inst, nil
			}
		}
	}
	return githubInstallation{}, fmt.Errorf("the GitHub App is not installed on %s; use Add organization under GitHub in the båt dashboard settings to install it", owner)
}

func (s *Server) githubToken(ctx context.Context, owner string) (token string, expires time.Time, account string, err error) {
	app, ok := s.githubApp(ctx)
	if !ok || app.InstallationID == 0 {
		var pat githubPAT
		if found, _ := s.store.SettingJSON(ctx, "github_pat", &pat); found && pat.Token != "" {
			return pat.Token, time.Now().Add(time.Hour), pat.Account, nil
		}
		return "", time.Time{}, "", errors.New("GitHub is not connected")
	}
	inst, err := s.installationFor(ctx, app, owner)
	if err != nil {
		return "", time.Time{}, "", err
	}
	ghTokenMu.Lock()
	defer ghTokenMu.Unlock()
	if c, ok := ghTokenCache[inst.ID]; ok && time.Until(c.expires) > 10*time.Minute {
		return c.token, c.expires, app.Account, nil
	}
	var out struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := s.githubAppRequest(ctx, app, http.MethodPost, fmt.Sprintf("/app/installations/%d/access_tokens", inst.ID), &out); err != nil {
		return "", time.Time{}, "", err
	}
	ghTokenCache[inst.ID] = cachedToken{token: out.Token, expires: out.ExpiresAt}
	return out.Token, out.ExpiresAt, app.Account, nil
}

type githubRepo struct {
	FullName      string    `json:"full_name"`
	Private       bool      `json:"private"`
	DefaultBranch string    `json:"default_branch"`
	PushedAt      time.Time `json:"pushed_at"`
	Description   string    `json:"description"`
}

func listGitHubRepos(ctx context.Context, token string, installation bool) ([]githubRepo, error) {
	var all []githubRepo
	for page := 1; page <= 10; page++ {
		var batch []githubRepo
		if installation {
			var out struct {
				Repositories []githubRepo `json:"repositories"`
			}
			if err := githubDo(ctx, http.MethodGet, fmt.Sprintf("/installation/repositories?per_page=100&page=%d", page), "token "+token, &out); err != nil {
				return nil, err
			}
			batch = out.Repositories
		} else if err := githubDo(ctx, http.MethodGet, fmt.Sprintf("/user/repos?per_page=100&sort=pushed&page=%d", page), "token "+token, &batch); err != nil {
			return nil, err
		}
		all = append(all, batch...)
		if len(batch) < 100 {
			break
		}
	}
	return all, nil
}

func (s *Server) handleGitHubRepos(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var repos []githubRepo
	app, ok := s.githubApp(ctx)
	if ok && app.InstallationID != 0 {
		installs, err := s.githubInstallations(ctx, app, false)
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		for _, inst := range installs {
			token, _, _, err := s.githubToken(ctx, inst.Account.Login)
			if err != nil {
				writeError(w, http.StatusBadGateway, err.Error())
				return
			}
			batch, err := listGitHubRepos(ctx, token, true)
			if err != nil {
				writeError(w, http.StatusBadGateway, err.Error())
				return
			}
			repos = append(repos, batch...)
		}
	} else {
		token, _, _, err := s.githubToken(ctx, "")
		if err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		if repos, err = listGitHubRepos(ctx, token, false); err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
	}
	out := make([]map[string]any, 0, len(repos))
	for _, repo := range repos {
		out = append(out, map[string]any{
			"fullName":      repo.FullName,
			"private":       repo.Private,
			"defaultBranch": repo.DefaultBranch,
			"pushedAt":      repo.PushedAt,
			"description":   repo.Description,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

type githubPAT struct {
	Token   string `json:"token"`
	Account string `json:"account"`
	ID      int64  `json:"id"`
}

func (s *Server) handleSetGitHubToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	token := strings.TrimSpace(req.Token)
	var user struct {
		Login string `json:"login"`
		ID    int64  `json:"id"`
	}
	if err := githubDo(r.Context(), http.MethodGet, "/user", "token "+token, &user); err != nil {
		writeError(w, http.StatusBadRequest, "GitHub rejected the token: "+err.Error())
		return
	}
	if err := s.store.SetSettingJSON(r.Context(), "github_pat", githubPAT{Token: token, Account: user.Login, ID: user.ID}); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	resetGitHubToken()
	go s.reconfigureAll()
	writeJSON(w, http.StatusOK, s.githubIntegration(r.Context()))
}

func (s *Server) handleDeleteGitHubToken(w http.ResponseWriter, r *http.Request) {
	s.store.DeleteSetting(r.Context(), "github_pat")
	resetGitHubToken()
	go s.reconfigureAll()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) installationExists(ctx context.Context, app githubApp, id int64) bool {
	installs, err := s.githubInstallations(ctx, app, true)
	if err != nil {
		return true
	}
	for _, inst := range installs {
		if inst.ID == id {
			return true
		}
	}
	return false
}
