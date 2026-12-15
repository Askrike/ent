package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const (
	loginRequestTTL     = 24 * time.Hour
	loginWaitLimit      = 15 * time.Second
	loginTerminalExpiry = 90 * time.Second
	loginPushDelay      = 45 * time.Second
	EventLoginRequest   = "login_request"
)

var relatedLoginDomains = map[string][]string{
	"youtube.com":  {"youtube.com", "google.com", "accounts.google.com", "youtube-nocookie.com"},
	"google.com":   {"google.com", "accounts.google.com"},
	"gmail.com":    {"google.com", "accounts.google.com", "mail.google.com"},
	"github.com":   {"github.com"},
	"outlook.com":  {"login.microsoftonline.com", "login.live.com", "live.com", "outlook.live.com", "outlook.office.com", "office.com", "microsoft.com"},
	"x.com":        {"x.com", "twitter.com"},
	"linkedin.com": {"linkedin.com"},
}

var signInPages = map[string]string{
	"youtube.com": "https://accounts.google.com/ServiceLogin?service=youtube&continue=https://www.youtube.com/",
	"google.com":  "https://accounts.google.com/",
	"github.com":  "https://github.com/login",
	"outlook.com": "https://login.live.com/",
	"x.com":       "https://x.com/i/flow/login",
}

type loginRequestEntry struct {
	req     api.SiteLoginRequest
	userID  string
	cookies *api.CookieImport
	changed chan struct{}
}

type terminalPresence struct {
	browsers    []string
	needsAccess []string
	seen        time.Time
}

type loginRequests struct {
	mu        sync.Mutex
	byID      map[string]*loginRequestEntry
	terminals map[string]map[string]terminalPresence
}

func NormalizeSite(raw string) string {
	site := strings.ToLower(strings.TrimSpace(raw))
	if u, err := url.Parse(site); err == nil && u.Host != "" {
		site = u.Hostname()
	}
	site = strings.TrimPrefix(site, "www.")
	return strings.TrimSuffix(site, "/")
}

func LoginDomains(site string) []string {
	if d, ok := relatedLoginDomains[site]; ok {
		return slices.Clone(d)
	}
	return []string{site}
}

func signInPage(site, given string) string {
	if given != "" {
		return given
	}
	if page, ok := signInPages[site]; ok {
		return page
	}
	if strings.HasPrefix(site, "localhost") || strings.HasPrefix(site, "127.0.0.1") {
		return "http://" + site + "/"
	}
	return "https://" + site + "/"
}

func (l *loginRequests) init() {
	if l.byID == nil {
		l.byID = map[string]*loginRequestEntry{}
		l.terminals = map[string]map[string]terminalPresence{}
	}
}

func (l *loginRequests) browsersFor(sandboxID string, now time.Time) ([]string, []string) {
	var browsers, blocked []string
	readable := map[string]bool{}
	for id, t := range l.terminals[sandboxID] {
		if now.Sub(t.seen) > loginTerminalExpiry {
			delete(l.terminals[sandboxID], id)
			continue
		}
		for _, b := range t.browsers {
			if !slices.Contains(browsers, b) {
				browsers = append(browsers, b)
			}
			if !slices.Contains(t.needsAccess, b) {
				readable[b] = true
			}
		}
	}
	for _, b := range browsers {
		if !readable[b] {
			blocked = append(blocked, b)
		}
	}
	if browsers == nil {
		browsers = []string{}
	}
	slices.SortFunc(browsers, func(a, b string) int {
		if readable[a] != readable[b] {
			if readable[a] {
				return -1
			}
			return 1
		}
		if d := api.BrowserRank(a) - api.BrowserRank(b); d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	return browsers, blocked
}

func (l *loginRequests) attachTerminals(r *api.SiteLoginRequest, now time.Time) {
	r.Terminals, r.NeedsAccess = l.browsersFor(r.SandboxID, now)
}

func clearFailure(r *api.SiteLoginRequest) {
	r.Detail, r.Problem, r.App, r.Alternatives, r.Failure = "", "", "", nil, ""
}

func stopAfterFailure(r *api.SiteLoginRequest) {
	r.Failure = r.Detail
	if r.Failure == "" {
		r.Failure = "the last attempt did not work"
	}
	r.State = api.LoginDeclined
}

func (s *Server) endLoginRequests(sandboxID string) {
	s.logins.mu.Lock()
	defer s.logins.mu.Unlock()
	s.logins.init()
	now := time.Now().UTC()
	for _, e := range s.logins.byID {
		if e.req.SandboxID != sandboxID || e.req.Settled() {
			continue
		}
		e.req.Detail = "the sandbox stopped before the sign-in finished"
		stopAfterFailure(&e.req)
		e.req.UpdatedAt = now
		s.publishLoginRequest(e)
	}
}

func (s *Server) askingSignIns() map[string]string {
	s.logins.mu.Lock()
	defer s.logins.mu.Unlock()
	s.logins.init()
	sites := map[string]string{}
	for _, e := range s.logins.byID {
		if e.req.ClaudeID != "" && e.req.State == api.LoginAsking {
			sites[e.req.ClaudeID] = e.req.Site
		}
	}
	return sites
}

func (s *Server) loadLoginRequests(ctx context.Context) error {
	stored, err := s.store.LoginRequestsSince(ctx, time.Now().Add(-loginRequestTTL))
	if err != nil {
		return err
	}
	s.logins.mu.Lock()
	defer s.logins.mu.Unlock()
	s.logins.init()
	for _, r := range stored {
		e := &loginRequestEntry{userID: r.UserID, changed: make(chan struct{})}
		if err := json.Unmarshal(r.Data, &e.req); err != nil {
			s.log.Warn("skip unreadable login request", "id", r.ID, "err", err)
			continue
		}
		if len(e.req.Fields) == 0 {
			e.req.Fields = api.DefaultLoginFields()
		}
		s.logins.byID[r.ID] = e
	}
	return nil
}

func (s *Server) saveLoginRequest(e *loginRequestEntry) {
	req := e.req
	req.Terminals, req.NeedsAccess = nil, nil
	data, err := json.Marshal(req)
	if err == nil {
		err = s.store.PutLoginRequest(context.Background(), store.StoredLoginRequest{ID: req.ID, SandboxID: req.SandboxID, UserID: e.userID, Data: data, CreatedAt: req.CreatedAt})
	}
	if err != nil {
		s.log.Warn("save login request", "id", req.ID, "err", err)
	}
}

func (s *Server) publishLoginRequest(e *loginRequestEntry) {
	s.saveLoginRequest(e)
	sb := api.Sandbox{ID: e.req.SandboxID, Name: e.req.SandboxName, UserID: e.userID}
	s.events.Publish(api.Event{Type: EventLoginRequest, Sandbox: &sb, LoginRequest: &e.req})
	close(e.changed)
	e.changed = make(chan struct{})
}

func (s *Server) createLoginRequest(ctx context.Context, rec store.SandboxRecord, in api.SiteLoginCreate) (api.SiteLoginRequest, error) {
	site := NormalizeSite(in.Site)
	if site == "" {
		return api.SiteLoginRequest{}, failWith(http.StatusBadRequest, "site is required, for example youtube.com")
	}
	fields, err := api.NormalizeLoginFields(in.Fields)
	if err != nil {
		return api.SiteLoginRequest{}, failWith(http.StatusBadRequest, err.Error())
	}
	now := time.Now().UTC()
	s.logins.mu.Lock()
	s.logins.init()
	for id, e := range s.logins.byID {
		if now.Sub(e.req.CreatedAt) > loginRequestTTL {
			delete(s.logins.byID, id)
		}
	}
	if err := s.store.DeleteLoginRequestsBefore(ctx, now.Add(-loginRequestTTL)); err != nil {
		s.log.Warn("prune login requests", "err", err)
	}
	e := &loginRequestEntry{
		userID:  rec.UserID,
		changed: make(chan struct{}),
		req: api.SiteLoginRequest{
			ID:          "lr_" + randomID(10),
			SandboxID:   rec.ID,
			SandboxName: rec.Name,
			ToolUseID:   in.ToolUseID,
			ClaudeID:    in.ClaudeID,
			Site:        site,
			Reason:      strings.TrimSpace(in.Reason),
			URL:         signInPage(site, in.URL),
			Domains:     LoginDomains(site),
			Fields:      fields,
			State:       api.LoginAsking,
			CreatedAt:   now,
			UpdatedAt:   now,
		},
	}
	s.logins.attachTerminals(&e.req, now)
	s.logins.byID[e.req.ID] = e
	s.publishLoginRequest(e)
	req := e.req
	s.logins.mu.Unlock()
	if req.ClaudeID != "" {
		go s.publishSessions(req.SandboxID)
	}
	go s.notifyLoginRequest(context.WithoutCancel(ctx), rec, req)
	return req, nil
}

func (s *Server) notifyLoginRequest(ctx context.Context, rec store.SandboxRecord, req api.SiteLoginRequest) {
	time.Sleep(loginPushDelay)
	if current, _, ok := s.loginRequest(req.ID); !ok || current.State != api.LoginAsking || current.Method != "" {
		return
	}
	subs, err := s.store.PushSubscriptions(ctx)
	if err != nil {
		return
	}
	msg := pushMessage{
		Title: "Sign in to " + req.Site,
		Body:  pushBody("needs you to sign in", rec.Name, req.Reason),
		URL:   fmt.Sprintf("/sandboxes/%s/logins/%s", rec.Name, req.ID),
		Tag:   req.ID,
	}
	for _, sub := range subs {
		if sub.UserID != rec.UserID {
			continue
		}
		if err := s.deliver(ctx, sub, msg); err != nil {
			s.log.Warn("login push failed", "sandbox", rec.Name, "err", err)
		}
	}
}

func (s *Server) updateLoginRequest(id, sandboxID string, change func(*loginRequestEntry) error) (api.SiteLoginRequest, error) {
	s.logins.mu.Lock()
	defer s.logins.mu.Unlock()
	s.logins.init()
	e, ok := s.logins.byID[id]
	if !ok || e.req.SandboxID != sandboxID {
		return api.SiteLoginRequest{}, failWith(http.StatusNotFound, "login request not found")
	}
	wasAsking := e.req.State == api.LoginAsking
	if err := change(e); err != nil {
		return e.req, err
	}
	e.req.UpdatedAt = time.Now().UTC()
	s.publishLoginRequest(e)
	if wasAsking != (e.req.State == api.LoginAsking) && e.req.ClaudeID != "" {
		go s.publishSessions(e.req.SandboxID)
	}
	return e.req, nil
}

func (s *Server) loginRequest(id string) (api.SiteLoginRequest, string, bool) {
	s.logins.mu.Lock()
	defer s.logins.mu.Unlock()
	s.logins.init()
	e, ok := s.logins.byID[id]
	if !ok {
		return api.SiteLoginRequest{}, "", false
	}
	s.logins.attachTerminals(&e.req, time.Now())
	return e.req, e.userID, true
}

func (s *Server) waitLoginRequest(ctx context.Context, id, sandboxID, since string) (api.SiteLoginWait, error) {
	deadline := time.NewTimer(loginWaitLimit)
	defer deadline.Stop()
	for {
		s.logins.mu.Lock()
		s.logins.init()
		e, ok := s.logins.byID[id]
		if !ok || e.req.SandboxID != sandboxID {
			s.logins.mu.Unlock()
			return api.SiteLoginWait{}, failWith(http.StatusNotFound, "login request not found")
		}
		s.logins.attachTerminals(&e.req, time.Now())
		out := api.SiteLoginWait{Request: e.req, Import: e.cookies}
		e.cookies = nil
		changed := e.changed
		s.logins.mu.Unlock()
		if out.Import != nil || out.Request.State != since {
			return out, nil
		}
		select {
		case <-ctx.Done():
			return out, ctx.Err()
		case <-deadline.C:
			return out, nil
		case <-changed:
		}
	}
}

func (s *Server) answerLoginRequest(ctx context.Context, rec store.SandboxRecord, id string, in api.SiteLoginAnswer) (api.SiteLoginRequest, error) {
	var saved *api.SavedLogin
	var savedFields []api.LoginField
	if in.Action == api.LoginMethodPassword {
		req, _, ok := s.loginRequest(id)
		if !ok || req.SandboxID != rec.ID {
			return api.SiteLoginRequest{}, failWith(http.StatusNotFound, "login request not found")
		}
		login, err := s.saveLogin(ctx, rec.UserID, rec.ID, req, in)
		if err != nil {
			return api.SiteLoginRequest{}, err
		}
		saved = &login
		if l, ok := s.findLogin(ctx, rec.UserID, login.ID); ok {
			savedFields = l.filledFields()
		}
	}
	return s.updateLoginRequest(id, rec.ID, func(e *loginRequestEntry) error {
		if e.req.Settled() && e.req.State != api.LoginFailed && in.Action != "retry" {
			return failWith(http.StatusConflict, "this login request is already "+strings.ReplaceAll(e.req.State, "_", " "))
		}
		if in.Action == "decline" && e.req.State == api.LoginFailed {
			stopAfterFailure(&e.req)
			return nil
		}
		switch in.Action {
		case api.LoginMethodHere, api.LoginMethodImport, api.LoginMethodPassword, "retry":
			clearFailure(&e.req)
		}
		switch in.Action {
		case api.LoginMethodHere:
			e.req.State, e.req.Method = api.LoginSigningIn, api.LoginMethodHere
		case api.LoginMethodImport:
			e.req.State, e.req.Method, e.req.Browser = api.LoginImporting, api.LoginMethodImport, in.Browser
		case api.LoginMethodPassword:
			e.req.State, e.req.Method, e.req.LoginID, e.req.LoginHasTOTP, e.req.LoginFields = api.LoginCredentials, api.LoginMethodPassword, saved.ID, saved.HasTOTP, savedFields
			if saved.Via != "" {
				e.req.LoginVia, e.req.LoginAccount = saved.Via, saved.Username
			}
			e.req.Detail = signsInWith(saved.Username)
		case "done":
			if e.req.State != api.LoginSigningIn {
				return failWith(http.StatusConflict, "nothing to confirm")
			}
			e.req.State, e.req.Detail = api.LoginVerifying, "Checking the sign-in in the sandbox's Chrome"
		case "decline":
			e.req.State, e.req.Detail = api.LoginDeclined, ""
		case "retry":
			e.req.State, e.req.Method, e.req.Browser = api.LoginAsking, "", ""
		default:
			return failWith(http.StatusBadRequest, "action must be here, import, password, done, decline or retry")
		}
		return nil
	})
}

func signsInWith(username string) string {
	if username == "" {
		return "Claude signs in with the login you gave"
	}
	return "Claude signs in with " + username
}

func (s *Server) deliverCookies(rec store.SandboxRecord, id string, in api.CookieImport) (api.SiteLoginRequest, error) {
	if len(in.Cookies) == 0 {
		return s.updateLoginRequest(id, rec.ID, func(e *loginRequestEntry) error {
			if e.req.Settled() && e.req.State != api.LoginFailed {
				return failWith(http.StatusConflict, "this login request is already "+strings.ReplaceAll(e.req.State, "_", " "))
			}
			e.req.State, e.req.Method = api.LoginFailed, api.LoginMethodImport
			if in.Browser != "" {
				e.req.Browser = in.Browser
			}
			e.req.Detail = "No " + e.req.Site + " cookies in " + cmpOr(in.Browser, "that browser") + ": sign in there first, or pick another way"
			if in.Error != "" {
				e.req.Detail = in.Error
			}
			e.req.Problem, e.req.App, e.req.Alternatives, e.req.Failure = in.Problem, in.App, in.Alternatives, ""
			return nil
		})
	}
	return s.updateLoginRequest(id, rec.ID, func(e *loginRequestEntry) error {
		if e.req.Settled() && e.req.State != api.LoginFailed {
			return failWith(http.StatusConflict, "this login request is already "+strings.ReplaceAll(e.req.State, "_", " "))
		}
		e.cookies = &in
		clearFailure(&e.req)
		e.req.State, e.req.Method, e.req.Browser = api.LoginVerifying, api.LoginMethodImport, in.Browser
		e.req.Detail = fmt.Sprintf("Copying %d cookies from %s into the sandbox's Chrome", len(in.Cookies), in.Browser)
		return nil
	})
}

func (s *Server) noteTerminal(sandboxID, terminalID string, browsers, needsAccess []string) {
	s.logins.mu.Lock()
	defer s.logins.mu.Unlock()
	s.logins.init()
	if s.logins.terminals[sandboxID] == nil {
		s.logins.terminals[sandboxID] = map[string]terminalPresence{}
	}
	s.logins.terminals[sandboxID][terminalID] = terminalPresence{browsers: browsers, needsAccess: needsAccess, seen: time.Now()}
}

func (s *Server) dropTerminal(sandboxID, terminalID string) {
	s.logins.mu.Lock()
	defer s.logins.mu.Unlock()
	s.logins.init()
	delete(s.logins.terminals[sandboxID], terminalID)
}

func (s *Server) sandboxLoginRequests(sandboxID string) []api.SiteLoginRequest {
	s.logins.mu.Lock()
	defer s.logins.mu.Unlock()
	s.logins.init()
	now := time.Now()
	out := []api.SiteLoginRequest{}
	for _, e := range s.logins.byID {
		if e.req.SandboxID == sandboxID {
			s.logins.attachTerminals(&e.req, now)
			out = append(out, e.req)
		}
	}
	slices.SortFunc(out, func(a, b api.SiteLoginRequest) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return out
}

func (s *Server) handleListLoginRequests(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.sandboxLoginRequests(rec.ID))
}

func (s *Server) handleGetLoginRequest(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	req, _, found := s.loginRequest(r.PathValue("rid"))
	if !found || req.SandboxID != rec.ID {
		writeError(w, http.StatusNotFound, "login request not found")
		return
	}
	writeJSON(w, http.StatusOK, req)
}

func (s *Server) handleAnswerLoginRequest(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	var in api.SiteLoginAnswer
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	req, err := s.answerLoginRequest(r.Context(), rec, r.PathValue("rid"), in)
	if err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, req)
}

func (s *Server) handleImportCookies(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	var in api.CookieImport
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	req, err := s.deliverCookies(rec, r.PathValue("rid"), in)
	if err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, req)
}

func (s *Server) handleFindLoginRequest(w http.ResponseWriter, r *http.Request) {
	req, userID, found := s.loginRequest(r.PathValue("rid"))
	p := principalFrom(r.Context())
	if !found || (!p.admin() && userID != p.user.ID) {
		writeError(w, http.StatusNotFound, "login request not found")
		return
	}
	writeJSON(w, http.StatusOK, req)
}

func (s *Server) handleTerminalPresence(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	var in struct {
		Terminal    string   `json:"terminal"`
		Browsers    []string `json:"browsers"`
		NeedsAccess []string `json:"needsAccess"`
		Gone        bool     `json:"gone"`
	}
	if err := readJSON(r, &in); err != nil || in.Terminal == "" {
		writeError(w, http.StatusBadRequest, "terminal is required")
		return
	}
	if in.Gone {
		s.dropTerminal(rec.ID, in.Terminal)
	} else {
		s.noteTerminal(rec.ID, in.Terminal, in.Browsers, in.NeedsAccess)
	}
	writeJSON(w, http.StatusOK, s.sandboxLoginRequests(rec.ID))
}

func (s *Server) handleMetaCreateLoginRequest(w http.ResponseWriter, r *http.Request) {
	var in api.SiteLoginCreate
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	req, err := s.createLoginRequest(r.Context(), metaSandbox(r), in)
	if err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, req)
}

func (s *Server) handleMetaWaitLoginRequest(w http.ResponseWriter, r *http.Request) {
	out, err := s.waitLoginRequest(r.Context(), r.PathValue("rid"), metaSandbox(r).ID, r.URL.Query().Get("since"))
	if err != nil && !errors.Is(err, context.Canceled) {
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleMetaLoginProgress(w http.ResponseWriter, r *http.Request) {
	var in api.SiteLoginProgress
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	rec := metaSandbox(r)
	var granted *storedLogin
	if in.State == api.LoginCredentials {
		l, ok := s.findLogin(r.Context(), rec.UserID, in.LoginID)
		if !ok || !slices.Contains(l.Sandboxes, rec.ID) {
			writeError(w, http.StatusNotFound, "no such login for this sandbox")
			return
		}
		granted = &l
	}
	req, err := s.updateLoginRequest(r.PathValue("rid"), rec.ID, func(e *loginRequestEntry) error {
		if in.Window != nil {
			e.req.Window = in.Window
		}
		if in.State == "" {
			return nil
		}
		if e.req.Settled() && in.State != e.req.State && !(e.req.State == api.LoginFailed && in.State == api.LoginAsking) && !(e.req.State == api.LoginFailed && in.State == api.LoginDeclined) {
			return failWith(http.StatusConflict, "this login request is already "+strings.ReplaceAll(e.req.State, "_", " "))
		}
		if e.req.State == api.LoginFailed && in.State == api.LoginDeclined {
			stopAfterFailure(&e.req)
			return nil
		}
		if in.State == api.LoginSignedIn && e.req.LoginID != "" {
			s.markLoginRefreshed(context.WithoutCancel(r.Context()), e.userID, e.req.LoginID)
		}
		switch in.State {
		case api.LoginAsking, api.LoginSigningIn, api.LoginImporting, api.LoginVerifying, api.LoginSignedIn, api.LoginFailed, api.LoginDeclined, api.LoginCredentials:
			if in.State != api.LoginFailed {
				clearFailure(&e.req)
			}
			e.req.State, e.req.Detail = in.State, in.Detail
			if in.State == api.LoginAsking {
				e.req.Method, e.req.Browser = "", ""
			}
			if in.Method != "" {
				e.req.Method = in.Method
			}
			if in.Browser != "" {
				e.req.Browser = in.Browser
			}
			if granted != nil {
				e.req.LoginID, e.req.LoginHasTOTP, e.req.LoginFields = granted.ID, granted.HasTOTP, granted.filledFields()
				e.req.LoginVia, e.req.LoginAccount = granted.Via, granted.account()
			}
			return nil
		}
		return failWith(http.StatusBadRequest, "unknown state "+in.State)
	})
	if err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, req)
}
