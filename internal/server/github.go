package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

type githubApp struct {
	AppID        int64  `json:"appId"`
	Slug         string `json:"slug"`
	HTMLURL      string `json:"htmlUrl"`
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret"`
	PEM          string `json:"pem"`
	Owner        string `json:"owner"`
	OwnerID      int64  `json:"ownerId"`
	OwnerType    string `json:"ownerType"`

	WebhookSecret string `json:"webhookSecret,omitempty"`
	WebhookURL    string `json:"webhookUrl,omitempty"`

	LegacyInstallationID int64   `json:"installationId,omitempty"`
	LegacyTrusted        []int64 `json:"trusted,omitempty"`
}

func (app githubApp) trustedBeforeUsers(inst githubInstallation) bool {
	if inst.ID == app.LegacyInstallationID || app.OwnerID != 0 && inst.Account.ID == app.OwnerID {
		return true
	}
	for _, id := range app.LegacyTrusted {
		if id == inst.ID {
			return true
		}
	}
	return false
}

func unlinkedAdmin(user api.User) bool {
	return user.Admin && user.GitHubID == 0
}

func (s *Server) legacyAdminInstallations(ctx context.Context) ([]githubInstallation, error) {
	app, ok := s.githubAppWithOwner(ctx)
	if !ok {
		return nil, errors.New("no GitHub App configured")
	}
	all, err := githubPages(func(page int) ([]githubInstallation, error) {
		var batch []githubInstallation
		err := s.githubAppRequest(ctx, app, http.MethodGet, fmt.Sprintf("/app/installations?per_page=100&page=%d", page), &batch)
		return batch, err
	})
	if err != nil {
		return nil, err
	}
	var trusted []githubInstallation
	for _, inst := range all {
		if app.trustedBeforeUsers(inst) {
			trusted = append(trusted, inst)
		}
	}
	return trusted, nil
}

func githubPages[T any](fetch func(page int) ([]T, error)) ([]T, error) {
	var all []T
	for page := 1; page <= 10; page++ {
		batch, err := fetch(page)
		if err != nil {
			return nil, err
		}
		all = append(all, batch...)
		if len(batch) < 100 {
			break
		}
	}
	return all, nil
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
	ghTokenCache = map[string]cachedToken{}
	ghHTTP       = &http.Client{Timeout: 30 * time.Second}
)

var githubAPI = "https://api.github.com"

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

const githubPATSetting = "github_pat"

func (s *Server) savedGitHubPAT(ctx context.Context, userID string) (githubPAT, bool) {
	var pat githubPAT
	found, _ := s.store.SettingJSON(ctx, store.UserSettingKey(userID, githubPATSetting), &pat)
	return pat, found && pat.Token != ""
}

func (s *Server) githubIntegration(ctx context.Context, user api.User) api.GitHubIntegration {
	pat, hasPAT := s.savedGitHubPAT(ctx, user.ID)
	app, ok := s.githubAppWithOwner(ctx)
	if !ok {
		if hasPAT {
			return api.GitHubIntegration{Installed: true, Account: pat.Account, Mode: "token"}
		}
		return api.GitHubIntegration{}
	}
	out := api.GitHubIntegration{
		Configured:  true,
		AppID:       app.AppID,
		AppSlug:     app.Slug,
		AppURL:      app.HTMLURL,
		InstallURL:  s.githubInstallURL(app.Slug),
		Owner:       app.Owner,
		Account:     user.Login,
		Mode:        "app",
		CallbackURL: s.githubCallbackURL(),
		SettingsURL: app.settingsURL(),
	}
	if public, known := githubAppIsPublic(ctx, app.Slug); known && !public {
		out.Private = true
		out.VisibilityURL = app.settingsURL() + "/advanced"
	}
	installs, err := s.userInstallations(ctx, user, false)
	if errors.Is(err, errSignInAgain) {
		out.SignInNeeded = true
	}
	appInfo, known := s.currentGitHubAppInfo(ctx, app)
	appPermissions := appInfo.permissions
	if known && user.Admin {
		out.Events = &api.GitHubEvents{Missing: missingGitHubEvents(appInfo.events), Ready: app.WebhookSecret != "", LastEventAt: s.githubLastEvent(ctx), SettingsURL: app.settingsURL(), EventsURL: app.settingsURL() + "/permissions"}
	}
	if known {
		if missing := missingGitHubPermissions(githubAppPermissions, appPermissions); len(missing) > 0 {
			out.AppMissingPermissions = missing
			if user.Admin {
				out.PermissionsURL = app.settingsURL() + "/permissions"
			}
		}
	}
	for _, inst := range installs {
		out.Accounts = append(out.Accounts, inst.Account.Login)
		if !known || inst.Permissions == nil {
			continue
		}
		if missing := missingGitHubPermissions(appPermissions, inst.Permissions); len(missing) > 0 {
			out.PendingPermissions = append(out.PendingPermissions, api.GitHubPendingPermissions{Account: inst.Account.Login, URL: inst.HTMLURL, Permissions: missing})
		}
	}
	out.Installed = len(out.Accounts) > 0
	if !out.Installed && hasPAT {
		out.Installed = true
		out.Account = pat.Account
		out.Mode = "token"
	}
	return out
}

var githubAppPermissions = map[string]string{
	"administration": "write",
	"contents":       "write",
	"pull_requests":  "write",
	"issues":         "write",
	"workflows":      "write",
	"actions":        "read",
	"checks":         "read",
	"statuses":       "write",
	"metadata":       "read",
}

var githubAccessLevels = map[string]int{"read": 1, "write": 2, "admin": 3}

func missingGitHubPermissions(want, have map[string]string) []string {
	var missing []string
	for name, level := range want {
		if githubAccessLevels[have[name]] < githubAccessLevels[level] {
			missing = append(missing, name+" ("+level+")")
		}
	}
	sort.Strings(missing)
	return missing
}

var (
	ghAppPermsMu sync.Mutex
	ghAppPerms   = map[int64]cachedAppPermissions{}
)

type cachedAppPermissions struct {
	permissions map[string]string
	events      []string
	checked     time.Time
}

func (s *Server) currentGitHubAppPermissions(ctx context.Context, app githubApp) (map[string]string, bool) {
	c, ok := s.currentGitHubAppInfo(ctx, app)
	return c.permissions, ok
}

func (s *Server) currentGitHubAppInfo(ctx context.Context, app githubApp) (cachedAppPermissions, bool) {
	ghAppPermsMu.Lock()
	c, ok := ghAppPerms[app.AppID]
	ghAppPermsMu.Unlock()
	if ok && time.Since(c.checked) < 10*time.Minute {
		return c, true
	}
	var info struct {
		Permissions map[string]string `json:"permissions"`
		Events      []string          `json:"events"`
	}
	if err := s.githubAppRequest(ctx, app, http.MethodGet, "/app", &info); err != nil || info.Permissions == nil {
		return cachedAppPermissions{}, false
	}
	c = cachedAppPermissions{permissions: info.Permissions, events: info.Events, checked: time.Now()}
	ghAppPermsMu.Lock()
	ghAppPerms[app.AppID] = c
	ghAppPermsMu.Unlock()
	return c, true
}

func (s *Server) handleGitHubManifest(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Org   string `json:"org"`
		Name  string `json:"name"`
		Token string `json:"token"`
	}
	readJSON(r, &req)
	if s.setupRequired(r.Context()) && !s.validSetupToken(req.Token) {
		writeError(w, http.StatusForbidden, "this setup link is not valid: open the link the ent server printed when it started")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "ent-" + randomID(6)
	}
	state := s.issueManifestState(principalFrom(r.Context()).user.ID, s.setupRequired(r.Context()), time.Now())
	http.SetCookie(w, &http.Cookie{
		Name:     manifestCookie,
		Value:    state,
		Path:     "/api/v1/integrations/github",
		MaxAge:   int(manifestStateTTL.Seconds()),
		HttpOnly: true,
		Secure:   s.secureCookies(),
		SameSite: http.SameSiteLaxMode,
	})
	manifest := map[string]any{
		"name":                     name,
		"url":                      s.cfg.BaseURL,
		"redirect_url":             s.cfg.BaseURL + "/api/v1/integrations/github/callback",
		"setup_url":                s.cfg.BaseURL + "/api/v1/integrations/github/setup",
		"setup_on_update":          true,
		"callback_urls":            []string{s.githubCallbackURL()},
		"request_oauth_on_install": false,
		"public":                   true,
		"hook_attributes":          map[string]any{"url": s.githubEventsURL(), "active": true},
		"default_permissions":      githubAppPermissions,
		"default_events":           githubWantedEvents,
	}
	action := "https://github.com/settings/apps/new?state=" + url.QueryEscape(state)
	if org := strings.TrimSpace(req.Org); org != "" {
		action = "https://github.com/organizations/" + url.PathEscape(org) + "/settings/apps/new?state=" + url.QueryEscape(state)
	}
	b, _ := json.Marshal(manifest)
	writeJSON(w, http.StatusOK, map[string]string{"action": action, "manifest": string(b)})
}

const (
	manifestCookie   = "ent_github_manifest"
	manifestStateTTL = time.Hour
)

type manifestState struct {
	userID  string
	setup   bool
	expires time.Time
}

type manifestStates struct {
	mu   sync.Mutex
	used map[string]time.Time
}

const manifestPurpose = "github-manifest"

func (s *Server) issueManifestState(userID string, setup bool, now time.Time) string {
	payload := base64.RawURLEncoding.EncodeToString([]byte(strings.Join([]string{userID, strconv.FormatBool(setup), strconv.FormatInt(now.Add(manifestStateTTL).Unix(), 10), randomURLSafe(12)}, "\n")))
	return payload + "." + s.sign(manifestPurpose, payload)
}

func (s *Server) takeManifestState(state string, now time.Time) (manifestState, bool) {
	payload, mac, ok := strings.Cut(state, ".")
	if !ok || !hmac.Equal([]byte(mac), []byte(s.sign(manifestPurpose, payload))) {
		return manifestState{}, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return manifestState{}, false
	}
	parts := strings.Split(string(raw), "\n")
	if len(parts) != 4 {
		return manifestState{}, false
	}
	exp, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return manifestState{}, false
	}
	st := manifestState{userID: parts[0], setup: parts[1] == "true", expires: time.Unix(exp, 0)}
	if !now.Before(st.expires) {
		return manifestState{}, false
	}
	if !s.manifestStates.use(state, st.expires, now) {
		return manifestState{}, false
	}
	return st, true
}

func (m *manifestStates) use(state string, expires, now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.used == nil {
		m.used = map[string]time.Time{}
	}
	for key, exp := range m.used {
		if now.After(exp) {
			delete(m.used, key)
		}
	}
	if _, seen := m.used[state]; seen {
		return false
	}
	m.used[state] = expires
	return true
}

func unexpired(exp string) bool {
	n, err := strconv.ParseInt(exp, 10, 64)
	return err == nil && time.Now().Unix() <= n
}

func (s *Server) validState(state, purpose string) bool {
	exp, sig, ok := strings.Cut(state, ".")
	if !ok {
		return false
	}
	return unexpired(exp) && hmac.Equal([]byte(sig), []byte(s.sign(purpose, exp)))
}

func (s *Server) handleGitHubCallback(w http.ResponseWriter, r *http.Request) {
	state := r.URL.Query().Get("state")
	cookie, err := r.Cookie(manifestCookie)
	if err != nil || state == "" || !hmac.Equal([]byte(cookie.Value), []byte(state)) {
		http.Error(w, "this GitHub App was not started from this browser; start again from the dashboard", http.StatusBadRequest)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: manifestCookie, Value: "", Path: "/api/v1/integrations/github", MaxAge: -1, Secure: s.secureCookies()})
	started, ok := s.takeManifestState(state, time.Now())
	if !ok {
		http.Error(w, "invalid or expired state; start again from the dashboard", http.StatusBadRequest)
		return
	}
	duringSetup := started.setup
	if !duringSetup {
		p, signedIn := s.authenticate(r)
		if !signedIn || !p.admin() || p.user.ID != started.userID {
			http.Error(w, "sign in as the admin who started creating the GitHub App, then start again from Settings", http.StatusForbidden)
			return
		}
	}
	if duringSetup && !s.setupRequired(r.Context()) {
		http.Error(w, "this server was already set up; the admin can create a new GitHub App from Settings", http.StatusConflict)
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
		ID            int64         `json:"id"`
		Slug          string        `json:"slug"`
		HTMLURL       string        `json:"html_url"`
		ClientID      string        `json:"client_id"`
		ClientSecret  string        `json:"client_secret"`
		PEM           string        `json:"pem"`
		WebhookSecret string        `json:"webhook_secret"`
		Owner         githubAccount `json:"owner"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&conv); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	app := githubApp{AppID: conv.ID, Slug: conv.Slug, HTMLURL: conv.HTMLURL, ClientID: conv.ClientID, ClientSecret: conv.ClientSecret, PEM: conv.PEM, Owner: conv.Owner.Login, OwnerID: conv.Owner.ID, OwnerType: conv.Owner.Type, WebhookSecret: conv.WebhookSecret}
	if app.WebhookSecret != "" {
		app.WebhookURL = s.githubEventsURL()
	}
	if err := s.store.SetSettingJSON(r.Context(), "github", app); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	resetGitHubToken()
	if duringSetup {
		s.grantSetupClaim(w)
	}
	http.Redirect(w, r, s.githubInstallURL(conv.Slug), http.StatusFound)
}

func (s *Server) githubInstallURL(slug string) string {
	return "https://github.com/apps/" + url.PathEscape(slug) + "/installations/new"
}

func (s *Server) handleGitHubSetup(w http.ResponseWriter, r *http.Request) {
	p, ok := s.authenticate(r)
	if !ok && s.awaitingFirstAdmin(r.Context()) && s.holdsSetupClaim(r) {
		http.Redirect(w, r, s.firstSignInURL(), http.StatusFound)
		return
	}
	if !ok {
		http.Redirect(w, r, s.cfg.BaseURL+"/login?next="+url.QueryEscape("/settings?github=connected"), http.StatusFound)
		return
	}
	s.forgetUserInstallations(p.user.ID)
	go s.reconfigureUser(p.user.ID)
	if r.URL.Query().Get("state") == "connect" {
		http.Redirect(w, r, s.cfg.BaseURL+"/auth/github/connect", http.StatusFound)
		return
	}
	http.Redirect(w, r, s.cfg.BaseURL+"/settings?github=connected", http.StatusFound)
}

func (s *Server) handleGitHubSync(w http.ResponseWriter, r *http.Request) {
	user := principalFrom(r.Context()).user
	app, ok := s.githubAppWithOwner(r.Context())
	if !ok {
		writeError(w, http.StatusConflict, "no GitHub App configured")
		return
	}
	ghVisibilityMu.Lock()
	delete(ghVisibility, app.Slug)
	ghVisibilityMu.Unlock()
	if user.Admin {
		ghAppPermsMu.Lock()
		delete(ghAppPerms, app.AppID)
		ghAppPermsMu.Unlock()
		s.setUpGitHubEvents(r.Context())
	}
	s.forgetUserInstallations(user.ID)
	if _, err := s.userInstallations(r.Context(), user, true); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	go s.reconfigureUser(user.ID)
	writeJSON(w, http.StatusOK, s.githubIntegration(r.Context(), user))
}

func (s *Server) handleDeleteGitHub(w http.ResponseWriter, r *http.Request) {
	s.store.DeleteSetting(r.Context(), "github")
	resetGitHubToken()
	go s.reconfigureAll()
	w.WriteHeader(http.StatusNoContent)
}

func resetGitHubToken() {
	ghTokenMu.Lock()
	ghTokenCache = map[string]cachedToken{}
	ghTokenMu.Unlock()
	ghUserMu.Lock()
	ghUserCache = map[string]userGitHubCache{}
	ghUserMu.Unlock()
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

func (s *Server) githubAppPost(ctx context.Context, app githubApp, path string, body, out any) error {
	token, err := s.appJWT(app)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return githubSend(ctx, http.MethodPost, path, "Bearer "+token, bytes.NewReader(raw), out)
}

func (s *Server) githubAppPatch(ctx context.Context, app githubApp, path string, body any) error {
	token, err := s.appJWT(app)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return githubSend(ctx, http.MethodPatch, path, "Bearer "+token, bytes.NewReader(raw), nil)
}

func githubDo(ctx context.Context, method, path, auth string, out any) error {
	return githubSend(ctx, method, path, auth, nil, out)
}

func githubSend(ctx context.Context, method, path, auth string, body io.Reader, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, githubAPI+path, body)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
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
	ID          int64             `json:"id"`
	Account     githubAccount     `json:"account"`
	HTMLURL     string            `json:"html_url,omitempty"`
	Permissions map[string]string `json:"permissions,omitempty"`
}

type userGitHubCache struct {
	installs []githubInstallation
	repos    map[int64][]githubRepo
	loaded   time.Time
}

var (
	ghUserMu    sync.Mutex
	ghUserCache = map[string]userGitHubCache{}
)

const githubAccessTTL = 5 * time.Minute

func (s *Server) forgetUserInstallations(userID string) {
	ghUserMu.Lock()
	delete(ghUserCache, userID)
	ghUserMu.Unlock()
	ghTokenMu.Lock()
	for k := range ghTokenCache {
		if strings.HasPrefix(k, userID+"/") {
			delete(ghTokenCache, k)
		}
	}
	ghTokenMu.Unlock()
}

func (s *Server) forgetInstallationRepos(userID string, installationID int64) {
	ghUserMu.Lock()
	if c, ok := ghUserCache[userID]; ok {
		delete(c.repos, installationID)
	}
	ghUserMu.Unlock()
	ghTokenMu.Lock()
	delete(ghTokenCache, fmt.Sprintf("%s/%d", userID, installationID))
	ghTokenMu.Unlock()
}

func hasGitHubRepo(repos []githubRepo, fullName string) bool {
	for _, r := range repos {
		if strings.EqualFold(r.FullName, fullName) {
			return true
		}
	}
	return false
}

func (s *Server) userInstallations(ctx context.Context, user api.User, fresh bool) ([]githubInstallation, error) {
	ghUserMu.Lock()
	c, ok := ghUserCache[user.ID]
	ghUserMu.Unlock()
	if ok && !fresh && time.Since(c.loaded) < githubAccessTTL {
		return c.installs, nil
	}
	var all []githubInstallation
	token, err := s.githubUserAccess(ctx, user.ID)
	switch {
	case err != nil && unlinkedAdmin(user):
		all, err = s.legacyAdminInstallations(ctx)
	case err == nil:
		all, err = githubPages(func(page int) ([]githubInstallation, error) {
			var batch struct {
				Installations []githubInstallation `json:"installations"`
			}
			err := githubDo(ctx, http.MethodGet, fmt.Sprintf("/user/installations?per_page=100&page=%d", page), "Bearer "+token, &batch)
			return batch.Installations, err
		})
	}
	if err != nil {
		return nil, err
	}
	ghUserMu.Lock()
	ghUserCache[user.ID] = userGitHubCache{installs: all, repos: map[int64][]githubRepo{}, loaded: time.Now()}
	ghUserMu.Unlock()
	return all, nil
}

func (s *Server) userInstallationRepos(ctx context.Context, user api.User, inst githubInstallation) ([]githubRepo, error) {
	ghUserMu.Lock()
	c, ok := ghUserCache[user.ID]
	repos, cached := c.repos[inst.ID]
	ghUserMu.Unlock()
	if ok && cached && time.Since(c.loaded) < githubAccessTTL {
		return repos, nil
	}
	token, err := s.githubUserAccess(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	all, err := listInstallationRepos(ctx, fmt.Sprintf("/user/installations/%d/repositories", inst.ID), "Bearer "+token)
	if err != nil {
		return nil, err
	}
	ghUserMu.Lock()
	if c, ok := ghUserCache[user.ID]; ok {
		c.repos[inst.ID] = all
	}
	ghUserMu.Unlock()
	return all, nil
}

func pickInstallation(installs []githubInstallation, user api.User, owner string) (githubInstallation, bool) {
	for _, inst := range installs {
		if owner != "" && strings.EqualFold(inst.Account.Login, owner) {
			return inst, true
		}
	}
	if owner != "" {
		return githubInstallation{}, false
	}
	for _, inst := range installs {
		if inst.Account.ID == user.GitHubID {
			return inst, true
		}
	}
	if len(installs) > 0 {
		return installs[0], true
	}
	return githubInstallation{}, false
}

func (s *Server) githubToken(ctx context.Context, user api.User, owner, repo string) (token string, expires time.Time, account string, err error) {
	pat, hasPAT := s.savedGitHubPAT(ctx, user.ID)
	app, ok := s.githubApp(ctx)
	if !ok {
		if hasPAT {
			return pat.Token, time.Now().Add(time.Hour), pat.Account, nil
		}
		return "", time.Time{}, "", errors.New("GitHub is not connected")
	}
	installs, err := s.userInstallations(ctx, user, false)
	if err != nil && !hasPAT {
		return "", time.Time{}, "", err
	}
	inst, found := pickInstallation(installs, user, owner)
	if !found && owner != "" && err == nil {
		installs, _ = s.userInstallations(ctx, user, true)
		inst, found = pickInstallation(installs, user, owner)
	}
	if !found {
		if hasPAT {
			return pat.Token, time.Now().Add(time.Hour), pat.Account, nil
		}
		if owner == "" {
			return "", time.Time{}, "", errors.New("the GitHub App is not installed on any account you can use; install it from Settings in the ent dashboard")
		}
		return "", time.Time{}, "", fmt.Errorf("the GitHub App is not installed on %s, or you have no access to it there; use Add organization under GitHub in the ent dashboard settings", owner)
	}
	body := map[string]any{}
	if inst.Account.ID != user.GitHubID && !unlinkedAdmin(user) {
		repos, err := s.userInstallationRepos(ctx, user, inst)
		if err == nil && repo != "" && !hasGitHubRepo(repos, inst.Account.Login+"/"+repo) {
			s.forgetInstallationRepos(user.ID, inst.ID)
			repos, err = s.userInstallationRepos(ctx, user, inst)
		}
		if err != nil {
			return "", time.Time{}, "", err
		}
		ids := []int64{}
		for _, repo := range repos {
			if repo.Permissions.Push && len(ids) < 500 {
				ids = append(ids, repo.ID)
			}
		}
		if len(ids) == 0 {
			return "", time.Time{}, "", fmt.Errorf("you cannot push to any repository of %s that the GitHub App can reach", inst.Account.Login)
		}
		body["repository_ids"] = ids
	}
	key := fmt.Sprintf("%s/%d", user.ID, inst.ID)
	ghTokenMu.Lock()
	defer ghTokenMu.Unlock()
	if c, ok := ghTokenCache[key]; ok && time.Until(c.expires) > 10*time.Minute {
		return c.token, c.expires, user.Login, nil
	}
	var out struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := s.githubAppPost(ctx, app, fmt.Sprintf("/app/installations/%d/access_tokens", inst.ID), body, &out); err != nil {
		return "", time.Time{}, "", err
	}
	ghTokenCache[key] = cachedToken{token: out.Token, expires: out.ExpiresAt}
	return out.Token, out.ExpiresAt, user.Login, nil
}

type githubRepo struct {
	ID            int64     `json:"id"`
	FullName      string    `json:"full_name"`
	Private       bool      `json:"private"`
	DefaultBranch string    `json:"default_branch"`
	PushedAt      time.Time `json:"pushed_at"`
	Description   string    `json:"description"`
	Permissions   struct {
		Push bool `json:"push"`
	} `json:"permissions"`
}

func (s *Server) reposFor(ctx context.Context, user api.User, inst githubInstallation) ([]githubRepo, error) {
	if !unlinkedAdmin(user) {
		return s.userInstallationRepos(ctx, user, inst)
	}
	token, _, _, err := s.githubToken(ctx, user, inst.Account.Login, "")
	if err != nil {
		return nil, err
	}
	return listInstallationRepos(ctx, "/installation/repositories", "token "+token)
}

func listInstallationRepos(ctx context.Context, path, auth string) ([]githubRepo, error) {
	return githubPages(func(page int) ([]githubRepo, error) {
		var batch struct {
			Repositories []githubRepo `json:"repositories"`
		}
		err := githubDo(ctx, http.MethodGet, fmt.Sprintf("%s?per_page=100&page=%d", path, page), auth, &batch)
		return batch.Repositories, err
	})
}

func listPATRepos(ctx context.Context, token string) ([]githubRepo, error) {
	return githubPages(func(page int) ([]githubRepo, error) {
		var batch []githubRepo
		err := githubDo(ctx, http.MethodGet, fmt.Sprintf("/user/repos?per_page=100&sort=pushed&page=%d", page), "token "+token, &batch)
		return batch, err
	})
}

func (s *Server) handleGitHubRepos(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := principalFrom(ctx).user
	var repos []githubRepo
	installs, err := s.userInstallations(ctx, user, false)
	if _, ok := s.githubApp(ctx); ok && err == nil && len(installs) > 0 {
		for _, inst := range installs {
			batch, err := s.reposFor(ctx, user, inst)
			if err != nil {
				writeError(w, http.StatusBadGateway, err.Error())
				return
			}
			repos = append(repos, batch...)
		}
	} else {
		pat, found := s.savedGitHubPAT(ctx, user.ID)
		if !found {
			msg := "GitHub is not connected"
			if err != nil {
				msg = err.Error()
			}
			writeError(w, http.StatusConflict, msg)
			return
		}
		if repos, err = listPATRepos(ctx, pat.Token); err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
	}
	sort.SliceStable(repos, func(i, j int) bool { return repos[i].PushedAt.After(repos[j].PushedAt) })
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
	me := principalFrom(r.Context()).user
	if err := s.store.SetSettingJSON(r.Context(), store.UserSettingKey(me.ID, githubPATSetting), githubPAT{Token: token, Account: user.Login, ID: user.ID}); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.forgetUserInstallations(me.ID)
	go s.reconfigureUser(me.ID)
	writeJSON(w, http.StatusOK, s.githubIntegration(r.Context(), me))
}

func (s *Server) handleDeleteGitHubToken(w http.ResponseWriter, r *http.Request) {
	me := principalFrom(r.Context()).user
	s.store.DeleteSetting(r.Context(), store.UserSettingKey(me.ID, githubPATSetting))
	s.forgetUserInstallations(me.ID)
	go s.reconfigureUser(me.ID)
	w.WriteHeader(http.StatusNoContent)
}
