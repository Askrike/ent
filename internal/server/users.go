package server

import (
	"context"
	"crypto/hmac"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const (
	adminPinSetting = "admin_pin_applied"
	oauthCookie     = "ent_oauth"
	oauthTTL        = 10 * time.Minute
)

var githubLoginURL = "https://github.com"

func (s *Server) githubCallbackURL() string {
	return s.cfg.BaseURL + "/auth/github/callback"
}

func (s *Server) ensureAdmin(ctx context.Context) error {
	admin, err := s.store.AdminUser(ctx)
	if errors.Is(err, store.ErrNotFound) {
		if !s.passwordSet(ctx) {
			return nil
		}
		admin = api.User{ID: "u" + randomID(10), Login: s.cfg.AdminGitHub, Admin: true, CreatedAt: time.Now().UTC()}
		if err := s.store.CreateUser(ctx, admin); err != nil {
			return err
		}
		return s.store.AdoptUnownedData(ctx, admin.ID)
	}
	if err != nil {
		return err
	}
	if err := s.store.AdoptUnownedData(ctx, admin.ID); err != nil {
		return err
	}
	pin := s.cfg.AdminGitHub
	if pin == "" {
		return nil
	}
	if strings.EqualFold(pin, admin.Login) {
		return s.store.SetSetting(ctx, adminPinSetting, pin)
	}
	applied, _ := s.store.Setting(ctx, adminPinSetting)
	if admin.GitHubID != 0 && strings.EqualFold(applied, pin) {
		s.log.Warn("the admin signs in to GitHub as a different login than ENT_ADMIN_GITHUB, probably after a rename; the admin role stays with that GitHub account. Set ENT_ADMIN_GITHUB to its new login, or to another account to move the role", "pinned", pin, "login", admin.Login)
		return nil
	}
	if other, err := s.store.UserByLogin(ctx, pin); err == nil {
		if err := s.store.SetUserAdmin(ctx, other.ID, true); err != nil {
			return err
		}
		s.log.Info("moved the admin role", "from", admin.Login, "to", other.Login)
		if err := s.store.SetUserAdmin(ctx, admin.ID, false); err != nil {
			return err
		}
		return s.store.SetSetting(ctx, adminPinSetting, pin)
	}
	s.log.Info("the admin role will go to the next GitHub sign-in as the pinned account", "login", pin)
	if err := s.store.RebindUser(ctx, admin.ID, pin); err != nil {
		return err
	}
	return s.store.SetSetting(ctx, adminPinSetting, pin)
}

func safeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.ContainsFunc(next, unsafeInRedirect) {
		return "/"
	}
	return next
}

func unsafeInRedirect(r rune) bool {
	return r == '\\' || r < 0x20 || r == 0x7f
}

const loginErrorCookie = "ent_login_error"

func (s *Server) loginError(w http.ResponseWriter, r *http.Request, msg string) {
	s.setLoginErrorCookie(w, msg)
	http.Redirect(w, r, "/login?error=failed", http.StatusFound)
}

func (s *Server) setLoginErrorCookie(w http.ResponseWriter, msg string) {
	if runes := []rune(msg); len(runes) > 300 {
		msg = string(runes[:300])
	}
	http.SetCookie(w, &http.Cookie{
		Name:     loginErrorCookie,
		Value:    base64.RawURLEncoding.EncodeToString([]byte(msg)),
		Path:     "/login",
		MaxAge:   120,
		HttpOnly: true,
		Secure:   s.secureCookies(),
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) oauthCookieValue(nonce, next string, exp int64) string {
	encoded := base64.RawURLEncoding.EncodeToString([]byte(next))
	expStr := strconv.FormatInt(exp, 10)
	return nonce + "." + encoded + "." + expStr + "." + s.sign("github-signin", nonce, encoded, expStr)
}

func (s *Server) parseOAuthCookie(value string) (nonce, next string, ok bool) {
	parts := strings.Split(value, ".")
	if len(parts) != 4 || !hmac.Equal([]byte(parts[3]), []byte(s.sign("github-signin", parts[0], parts[1], parts[2]))) {
		return "", "", false
	}
	if !unexpired(parts[2]) {
		return "", "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", "", false
	}
	return parts[0], safeNext(string(raw)), true
}

func (s *Server) handleGitHubSignIn(w http.ResponseWriter, r *http.Request) {
	app, ok := s.githubApp(r.Context())
	if !ok {
		if s.setupRequired(r.Context()) {
			http.Redirect(w, r, "/setup", http.StatusFound)
			return
		}
		s.loginError(w, r, "GitHub sign-in is not set up yet: the admin has to create the GitHub App first")
		return
	}
	nonce := randomURLSafe(24)
	http.SetCookie(w, &http.Cookie{
		Name:     oauthCookie,
		Value:    s.oauthCookieValue(nonce, safeNext(r.URL.Query().Get("next")), time.Now().Add(oauthTTL).Unix()),
		Path:     "/auth/github",
		HttpOnly: true,
		Secure:   s.base.Scheme == "https",
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(oauthTTL.Seconds()),
	})
	q := url.Values{"client_id": {app.ClientID}, "redirect_uri": {s.githubCallbackURL()}, "state": {nonce}}
	http.Redirect(w, r, githubLoginURL+"/login/oauth/authorize?"+q.Encode(), http.StatusFound)
}

type githubUserToken struct {
	Token          string    `json:"token"`
	ExpiresAt      time.Time `json:"expiresAt,omitzero"`
	Refresh        string    `json:"refresh,omitempty"`
	RefreshExpires time.Time `json:"refreshExpires,omitzero"`
}

type githubTokenResponse struct {
	AccessToken           string `json:"access_token"`
	ExpiresIn             int64  `json:"expires_in"`
	RefreshToken          string `json:"refresh_token"`
	RefreshTokenExpiresIn int64  `json:"refresh_token_expires_in"`
	Error                 string `json:"error"`
	ErrorDescription      string `json:"error_description"`
}

func (t githubTokenResponse) userToken() githubUserToken {
	now := time.Now()
	out := githubUserToken{Token: t.AccessToken, Refresh: t.RefreshToken}
	if t.ExpiresIn > 0 {
		out.ExpiresAt = now.Add(time.Duration(t.ExpiresIn) * time.Second)
	}
	if t.RefreshTokenExpiresIn > 0 {
		out.RefreshExpires = now.Add(time.Duration(t.RefreshTokenExpiresIn) * time.Second)
	}
	return out
}

func githubOAuthToken(ctx context.Context, form url.Values) (githubTokenResponse, error) {
	var out githubTokenResponse
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, githubLoginURL+"/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return out, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := ghHTTP.Do(req)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err := json.Unmarshal(body, &out); err != nil {
		return out, fmt.Errorf("GitHub token exchange: %s", resp.Status)
	}
	if out.Error != "" {
		return out, fmt.Errorf("GitHub: %s", strings.TrimSpace(out.ErrorDescription+" ("+out.Error+")"))
	}
	if out.AccessToken == "" {
		return out, errors.New("GitHub returned no access token")
	}
	return out, nil
}

type githubProfile struct {
	ID        int64      `json:"id"`
	Login     string     `json:"login"`
	Name      string     `json:"name"`
	AvatarURL string     `json:"avatar_url"`
	CreatedAt *time.Time `json:"created_at"`
}

func (s *Server) handleGitHubSignInCallback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	w.Header().Set("Cache-Control", "no-store")
	c, err := r.Cookie(oauthCookie)
	http.SetCookie(w, &http.Cookie{Name: oauthCookie, Value: "", Path: "/auth/github", MaxAge: -1})
	if err != nil {
		s.loginError(w, r, "The sign-in attempt expired. Try again.")
		return
	}
	nonce, next, ok := s.parseOAuthCookie(c.Value)
	if !ok || r.URL.Query().Get("state") != nonce {
		s.loginError(w, r, "The sign-in attempt expired. Try again.")
		return
	}
	if e := r.URL.Query().Get("error"); e != "" {
		s.loginError(w, r, "GitHub did not sign you in: "+firstNonEmpty(r.URL.Query().Get("error_description"), e))
		return
	}
	app, ok := s.githubApp(ctx)
	if !ok {
		s.loginError(w, r, "GitHub sign-in is not set up yet")
		return
	}
	tok, err := githubOAuthToken(ctx, url.Values{
		"client_id":     {app.ClientID},
		"client_secret": {app.ClientSecret},
		"code":          {r.URL.Query().Get("code")},
		"redirect_uri":  {s.githubCallbackURL()},
	})
	if err != nil {
		s.loginError(w, r, err.Error())
		return
	}
	var profile githubProfile
	if err := githubDo(ctx, http.MethodGet, "/user", "Bearer "+tok.AccessToken, &profile); err != nil || profile.ID == 0 {
		s.loginError(w, r, "Could not read your GitHub profile")
		return
	}
	user, err := s.resolveSignIn(r, profile)
	if err != nil {
		s.loginError(w, r, err.Error())
		return
	}
	if user.Suspended() {
		s.recordSignIn(r, user.ID, "github (refused: suspended)")
		s.suspendedSignIn(w, r, user)
		return
	}
	if err := s.store.RecordLogin(ctx, user.ID, profile.ID, profile.Login, profile.Name, profile.AvatarURL); err != nil {
		s.loginError(w, r, err.Error())
		return
	}
	if err := s.saveGitHubUserToken(ctx, user.ID, tok.userToken()); err != nil {
		s.loginError(w, r, err.Error())
		return
	}
	s.forgetUserInstallations(user.ID)
	if unlinkedAdmin(user) && s.passwordSet(ctx) {
		s.store.DeleteSetting(ctx, "password")
		s.store.DeleteUserSessions(ctx, user.ID)
		s.log.Info("admin linked GitHub; password sign-in is now off", "login", profile.Login)
	}
	if profile.CreatedAt != nil {
		s.store.SetGitHubCreated(ctx, user.ID, *profile.CreatedAt)
	}
	if err := s.startSession(w, r, user.ID, "github"); err != nil {
		s.loginError(w, r, err.Error())
		return
	}
	go s.reconfigureUser(user.ID)
	http.Redirect(w, r, next, http.StatusFound)
}

var signInMu sync.Mutex

func (s *Server) resolveSignIn(r *http.Request, profile githubProfile) (api.User, error) {
	signInMu.Lock()
	defer signInMu.Unlock()
	ctx := r.Context()
	if u, err := s.store.UserByGitHubID(ctx, profile.ID); err == nil {
		return u, nil
	}
	admin, err := s.store.AdminUser(ctx)
	if errors.Is(err, store.ErrNotFound) {
		if err := s.mayClaimAdmin(ctx, r, profile.Login); err != nil {
			return api.User{}, err
		}
		admin = api.User{ID: "u" + randomID(10), GitHubID: profile.ID, Login: profile.Login, Admin: true, CreatedAt: time.Now().UTC()}
		if err := s.store.CreateUser(ctx, admin); err != nil {
			return api.User{}, err
		}
		s.log.Info("first sign-in: created the admin", "login", profile.Login)
		if s.cfg.AdminGitHub != "" {
			if err := s.store.SetSetting(ctx, adminPinSetting, s.cfg.AdminGitHub); err != nil {
				return api.User{}, err
			}
		}
		return admin, s.store.AdoptUnownedData(ctx, admin.ID)
	}
	if err != nil {
		return api.User{}, err
	}
	if admin.GitHubID == 0 {
		if admin.Login != "" && strings.EqualFold(admin.Login, profile.Login) {
			return admin, nil
		}
		if sessionUser, ok := s.sessionUserID(r); ok && sessionUser == admin.ID {
			if admin.Login != "" {
				return api.User{}, fmt.Errorf("this server's admin is pinned to @%s, so @%s cannot be linked", admin.Login, profile.Login)
			}
			return admin, nil
		}
	}
	if s.cfg.Signup == signupOpen {
		return s.signUp(ctx, profile)
	}
	if admin.GitHubID == 0 && admin.Login == "" {
		return api.User{}, fmt.Errorf("@%s has not been added to this server. If you are the admin, sign in with your password first, then link GitHub from Settings.", profile.Login)
	}
	return api.User{}, fmt.Errorf("@%s has not been added to this server. Ask the admin to add your GitHub username.", profile.Login)
}

const (
	signupInvite = "invite"
	signupOpen   = "open"
)

func signupMode(mode string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", signupInvite:
		return signupInvite, nil
	case signupOpen:
		return signupOpen, nil
	}
	return "", fmt.Errorf("signup must be invite or open, not %q", mode)
}

func (s *Server) signUp(ctx context.Context, profile githubProfile) (api.User, error) {
	u := api.User{ID: "u" + randomID(10), GitHubID: profile.ID, Login: profile.Login, Name: profile.Name, AvatarURL: profile.AvatarURL, Quota: s.cfg.DefaultQuota, CreatedAt: time.Now().UTC(), GitHubCreatedAt: profile.CreatedAt}
	if err := s.store.CreateUser(ctx, u); err != nil {
		return api.User{}, err
	}
	s.log.Info("open signup: created an account", "login", profile.Login)
	return u, nil
}

func ParseQuota(raw string) (api.Quota, error) {
	var q api.Quota
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		key, value, ok := strings.Cut(part, "=")
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if !ok || err != nil || n < 0 {
			return q, fmt.Errorf("quota part %q must look like cpus=4", part)
		}
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "cpus":
			q.CPUs = n
		case "memory":
			q.MemoryMB = n * 1024
		case "disk":
			q.DiskGB = n
		default:
			return q, fmt.Errorf("unknown quota %q; use cpus, memory (GB) and disk (GB)", key)
		}
	}
	return q, nil
}

func (s *Server) saveGitHubUserToken(ctx context.Context, userID string, t githubUserToken) error {
	return s.store.SetSettingJSON(ctx, store.UserSettingKey(userID, "github_user"), t)
}

var ghUserTokenMu sync.Mutex

func (s *Server) githubUserAccess(ctx context.Context, userID string) (string, error) {
	t, err := s.currentGitHubUserToken(ctx, userID)
	return t.Token, err
}

func (s *Server) currentGitHubUserToken(ctx context.Context, userID string) (githubUserToken, error) {
	ghUserTokenMu.Lock()
	defer ghUserTokenMu.Unlock()
	var t githubUserToken
	if found, _ := s.store.SettingJSON(ctx, store.UserSettingKey(userID, "github_user"), &t); !found || t.Token == "" {
		return githubUserToken{}, errSignInAgain
	}
	if t.ExpiresAt.IsZero() || time.Until(t.ExpiresAt) > api.GitHubUserTokenRotationLead {
		return t, nil
	}
	app, ok := s.githubApp(ctx)
	if !ok || t.Refresh == "" || !t.RefreshExpires.IsZero() && time.Now().After(t.RefreshExpires) {
		return githubUserToken{}, errSignInAgain
	}
	resp, err := githubOAuthToken(ctx, url.Values{
		"client_id":     {app.ClientID},
		"client_secret": {app.ClientSecret},
		"grant_type":    {"refresh_token"},
		"refresh_token": {t.Refresh},
	})
	if err != nil {
		s.log.Warn("refreshing a GitHub user token failed", "user", userID, "err", err)
		return githubUserToken{}, errSignInAgain
	}
	fresh := resp.userToken()
	if err := s.saveGitHubUserToken(ctx, userID, fresh); err != nil {
		return githubUserToken{}, err
	}
	return fresh, nil
}

var errSignInAgain = errors.New("GitHub access for this user has expired; sign in to the ent dashboard again")

func (s *Server) setupRequired(ctx context.Context) bool {
	if _, ok := s.githubApp(ctx); ok {
		return false
	}
	n, _ := s.store.CountUsers(ctx)
	return n == 0
}

func (s *Server) userView(ctx context.Context, u api.User) api.User {
	recs, err := s.store.ListUserSandboxes(ctx, u.ID)
	if err == nil {
		u.Usage = usageOf(recs)
	}
	return u
}

func usageOf(recs []store.SandboxRecord) api.Usage {
	var u api.Usage
	for _, r := range recs {
		if r.State == api.SandboxDeleting {
			continue
		}
		u.DiskGB += r.DiskGB
		if r.TemplateCopy() {
			continue
		}
		u.Sandboxes++
		if allocates(r.State) {
			u.CPUs += r.CPUs
			u.MemoryMB += r.MemoryMB
		}
	}
	return u
}

type quotaError struct{ msg string }

func (e quotaError) Error() string { return e.msg }

func (s *Server) lockQuota(userID string) (unlock func()) {
	held, _ := s.quotaLocks.LoadOrStore(userID, &sync.Mutex{})
	mu := held.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

func (s *Server) reserveQuota(ctx context.Context, userID string, cpus, memoryMB, diskGB int) (release func(), err error) {
	unlock := s.lockQuota(userID)
	if err := s.checkQuota(ctx, userID, cpus, memoryMB, diskGB); err != nil {
		unlock()
		return nil, err
	}
	return unlock, nil
}

func (s *Server) checkQuota(ctx context.Context, userID string, cpus, memoryMB, diskGB int) error {
	user, err := s.store.User(ctx, userID)
	if err != nil {
		return err
	}
	q := user.Quota
	if q.CPUs == 0 && q.MemoryMB == 0 && q.DiskGB == 0 {
		return nil
	}
	recs, err := s.store.ListUserSandboxes(ctx, userID)
	if err != nil {
		return err
	}
	used := usageOf(recs)
	var over []string
	if q.CPUs > 0 && used.CPUs+cpus > q.CPUs {
		over = append(over, fmt.Sprintf("%d vCPU (%d of %d in use)", cpus, used.CPUs, q.CPUs))
	}
	if q.MemoryMB > 0 && used.MemoryMB+memoryMB > q.MemoryMB {
		over = append(over, fmt.Sprintf("%s memory (%s of %s in use)", gb(memoryMB), gb(used.MemoryMB), gb(q.MemoryMB)))
	}
	if q.DiskGB > 0 && used.DiskGB+diskGB > q.DiskGB {
		over = append(over, fmt.Sprintf("%d GB disk (%d of %d GB in use)", diskGB, used.DiskGB, q.DiskGB))
	}
	if len(over) == 0 {
		return nil
	}
	advice := "Pick a smaller size, or ask an admin to raise your limit."
	if len(recs) > 0 {
		advice = "Pick a smaller size, stop or delete a sandbox, or ask an admin to raise your limit."
	}
	return quotaError{"over your limit: this needs " + strings.Join(over, ", ") + ". " + advice}
}

func gb(mb int) string {
	if mb%1024 == 0 {
		return fmt.Sprintf("%d GB", mb/1024)
	}
	return fmt.Sprintf("%.1f GB", float64(mb)/1024)
}

func writeQuotaOrError(w http.ResponseWriter, err error) {
	var refused startRefusal
	if errors.As(err, &refused) {
		writeJSON(w, http.StatusForbidden, api.Error{Error: refused.msg, Code: api.ErrorStartRefused, Link: refused.link})
		return
	}
	var qe quotaError
	if errors.As(err, &qe) {
		writeJSON(w, http.StatusForbidden, api.Error{Error: qe.msg, Code: "quota_exceeded"})
		return
	}
	writeError(w, http.StatusInternalServerError, err.Error())
}

func validQuota(q api.Quota) error {
	if q.CPUs < 0 || q.MemoryMB < 0 || q.DiskGB < 0 {
		return errors.New("quotas cannot be negative")
	}
	return nil
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.userView(r.Context(), principalFrom(r.Context()).user))
}

func validTimezone(name string) bool {
	if name == "" || name == "Local" || len(name) > 64 {
		return false
	}
	_, err := time.LoadLocation(name)
	return err == nil
}

func (s *Server) handleSetTimezone(w http.ResponseWriter, r *http.Request) {
	var req api.TimezoneRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !validTimezone(req.Timezone) {
		writeError(w, http.StatusBadRequest, "unknown time zone")
		return
	}
	user := principalFrom(r.Context()).user
	if user.ID == "" {
		writeError(w, http.StatusBadRequest, "no user")
		return
	}
	if req.Detected && !s.takesDetectedTimezone(r.Context(), user.ID, req.Timezone) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err := s.store.SetUserTimezone(r.Context(), user.ID, req.Timezone); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) takesDetectedTimezone(ctx context.Context, userID, zone string) bool {
	if store.UniversalTimezone(zone) {
		return false
	}
	u, err := s.store.User(ctx, userID)
	return err == nil && u.Timezone == ""
}

func (s *Server) userZoneKnown(ctx context.Context, userID string) bool {
	u, err := s.store.User(ctx, userID)
	return err == nil && validTimezone(u.Timezone)
}

func (s *Server) userLocation(ctx context.Context, userID string) *time.Location {
	if u, err := s.store.User(ctx, userID); err == nil && validTimezone(u.Timezone) {
		if loc, err := time.LoadLocation(u.Timezone); err == nil {
			return loc
		}
	}
	return time.UTC
}

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.store.Users(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	recs, err := s.store.ListSandboxes(r.Context(), "")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	byUser := map[string][]store.SandboxRecord{}
	for _, rec := range recs {
		byUser[rec.UserID] = append(byUser[rec.UserID], rec)
	}
	for i := range users {
		users[i].Usage = usageOf(byUser[users[i].ID])
	}
	writeJSON(w, http.StatusOK, users)
}

var loginDecoration = strings.NewReplacer("@", "", " ", "")

func githubLoginFrom(input string) string {
	login := strings.TrimSpace(input)
	for _, prefix := range []string{"https://", "http://", "www.", "github.com/"} {
		login = strings.TrimPrefix(login, prefix)
	}
	return loginDecoration.Replace(strings.TrimSuffix(login, "/"))
}

func (s *Server) handleAddUser(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req api.AddUserRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	login := githubLoginFrom(req.Login)
	if login == "" {
		writeError(w, http.StatusBadRequest, "enter a GitHub username")
		return
	}
	if len(login) > 39 || strings.ContainsAny(login, "/?#%") {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("%q is not a GitHub username; use the name from their profile, like octocat", login))
		return
	}
	quota := s.inviteQuota()
	if req.Quota != nil {
		quota = *req.Quota
	}
	if err := validQuota(quota); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	profile, err := s.lookupGitHubUser(ctx, principalFrom(ctx).user.ID, login)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if _, err := s.store.UserByGitHubID(ctx, profile.ID); err == nil {
		writeError(w, http.StatusConflict, "@"+profile.Login+" already has access")
		return
	}
	u := api.User{ID: "u" + randomID(10), GitHubID: profile.ID, Login: profile.Login, Name: profile.Name, AvatarURL: profile.AvatarURL, Quota: quota, CreatedAt: time.Now().UTC(), GitHubCreatedAt: profile.CreatedAt}
	if err := s.store.CreateUser(ctx, u); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	auditTarget(r, "user", u.ID, u.Login)
	auditDetail(r, "quota", u.Quota)
	writeJSON(w, http.StatusCreated, s.userView(ctx, u))
}

func (s *Server) inviteQuota() api.Quota {
	if s.cfg.DefaultQuota != (api.Quota{}) {
		return s.cfg.DefaultQuota
	}
	return api.InviteQuota
}

func (s *Server) lookupGitHubUser(ctx context.Context, viewerID, login string) (githubProfile, error) {
	var profile githubProfile
	auth := ""
	if token, err := s.githubUserAccess(ctx, viewerID); err == nil {
		auth = "Bearer " + token
	}
	err := githubDo(ctx, http.MethodGet, "/users/"+url.PathEscape(login), auth, &profile)
	if err != nil || profile.ID == 0 {
		if err != nil && !strings.Contains(err.Error(), "404") {
			return profile, fmt.Errorf("could not look up @%s on GitHub: %v", login, err)
		}
		return profile, fmt.Errorf("there is no GitHub user called @%s", login)
	}
	return profile, nil
}

func (s *Server) targetUser(w http.ResponseWriter, r *http.Request) (api.User, bool) {
	u, err := s.store.User(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "user not found")
		return u, false
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return u, false
	}
	return u, true
}

func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	u, ok := s.targetUser(w, r)
	if !ok {
		return
	}
	auditTarget(r, "user", u.ID, u.Login)
	var req api.UpdateUserRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Quota != nil {
		if err := validQuota(*req.Quota); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if u.Admin {
			writeError(w, http.StatusBadRequest, "the admin has no quota")
			return
		}
		if err := s.store.SetUserQuota(r.Context(), u.ID, *req.Quota); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		auditDetail(r, "from", u.Quota)
		auditDetail(r, "to", *req.Quota)
		u.Quota = *req.Quota
	}
	writeJSON(w, http.StatusOK, s.userView(r.Context(), u))
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	u, ok := s.targetUser(w, r)
	if !ok {
		return
	}
	auditTarget(r, "user", u.ID, u.Login)
	if u.Admin {
		writeError(w, http.StatusBadRequest, "admins cannot be deleted; remove their admin role first")
		return
	}
	ctx := r.Context()
	recs, err := s.store.ListUserSandboxes(ctx, u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.store.DeleteUser(ctx, u.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, rec := range recs {
		s.removeSandbox(ctx, rec, true)
	}
	s.forgetUserInstallations(u.ID)
	s.forgetSlackLinks(ctx, u.ID)
	s.seen.Delete(u.ID)
	auditDetail(r, "sandboxes", len(recs))
	w.WriteHeader(http.StatusNoContent)
}
