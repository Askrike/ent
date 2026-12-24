package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/apps"
	"golang.org/x/oauth2"
)

const (
	orgAppsSetting        = "apps.org"
	appConnectionsSetting = "apps.connections"
	appsDirEnv            = "ENT_APPS_DIR"
)

type orgApps struct {
	BuiltinOff    bool                       `json:"builtinOff,omitempty"`
	Custom        []customApp                `json:"custom,omitempty"`
	Settings      map[string]orgAppSetting   `json:"settings,omitempty"`
	Registrations map[string]appRegistration `json:"registrations,omitempty"`
	Unregistrable map[string]string          `json:"unregistrable,omitempty"`
}

type customApp struct {
	Def    apps.Def `json:"def"`
	Sealed []byte   `json:"sealed,omitempty"`
}

type orgAppSetting struct {
	Disabled bool   `json:"disabled,omitempty"`
	Enabled  bool   `json:"enabled,omitempty"`
	ClientID string `json:"clientId,omitempty"`
	Sealed   []byte `json:"sealed,omitempty"`
}

type orgAppSecrets struct {
	ClientSecret string `json:"clientSecret,omitempty"`
	SharedKey    string `json:"sharedKey,omitempty"`
}

type appRegistration struct {
	MCPURL      string         `json:"mcpUrl"`
	RedirectURI string         `json:"redirectUri"`
	Discovery   apps.Discovery `json:"discovery"`
	ClientID    string         `json:"clientId"`
	AuthMethod  string         `json:"authMethod,omitempty"`
	Sealed      []byte         `json:"sealed,omitempty"`
	At          time.Time      `json:"at"`
}

type storedConnection struct {
	AppID        string    `json:"appId"`
	Account      string    `json:"account,omitempty"`
	Identity     string    `json:"identity,omitempty"`
	Sealed       []byte    `json:"sealed"`
	Status       string    `json:"status"`
	Error        string    `json:"error,omitempty"`
	Tools        int       `json:"tools"`
	ConnectedAt  time.Time `json:"connectedAt"`
	StepUpScopes []string  `json:"stepUpScopes,omitempty"`
}

type connectionSecret struct {
	Token     *oauth2.Token  `json:"token,omitempty"`
	Key       string         `json:"key,omitempty"`
	Client    apps.Client    `json:"client"`
	Discovery apps.Discovery `json:"discovery"`
	Scopes    []string       `json:"scopes,omitempty"`
}

type resolvedApp struct {
	def           apps.Def
	enabled       bool
	clientID      string
	clientSecret  string
	sharedKey     string
	unregistrable bool
}

type appsState struct {
	mu             sync.Mutex
	epoch          string
	versions       map[string]int64
	changed        map[string]chan struct{}
	pending        map[string]pendingAuth
	pendingLoaded  bool
	requests       map[string]*appRequestEntry
	requestsLoaded bool
	remotes        map[string]*remoteApp
	credMu         sync.Mutex
	orgMu          sync.Mutex
	connMu         sync.Mutex
}

func (a *appsState) init() {
	if a.versions == nil {
		a.epoch = randomID(6)
		a.versions = map[string]int64{}
		a.changed = map[string]chan struct{}{}
		a.pending = map[string]pendingAuth{}
		a.requests = map[string]*appRequestEntry{}
		a.remotes = map[string]*remoteApp{}
	}
}

func (s *Server) appsDirs() []string {
	dirs := []string{filepath.Join(s.cfg.DataDir, "apps")}
	if d := os.Getenv(appsDirEnv); d != "" {
		dirs = append(dirs, d)
	}
	return dirs
}

func (s *Server) loadOrgApps(ctx context.Context) orgApps {
	var o orgApps
	s.store.SettingJSON(ctx, orgAppsSetting, &o)
	if o.Settings == nil {
		o.Settings = map[string]orgAppSetting{}
	}
	if o.Registrations == nil {
		o.Registrations = map[string]appRegistration{}
	}
	return o
}

func (s *Server) changeOrgApps(ctx context.Context, change func(*orgApps) error) error {
	s.apps.orgMu.Lock()
	defer s.apps.orgMu.Unlock()
	o := s.loadOrgApps(ctx)
	if err := change(&o); err != nil {
		return err
	}
	return s.store.SetSettingJSON(ctx, orgAppsSetting, o)
}

func (s *Server) sealApp(aad string, v any) ([]byte, error) {
	plain, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return s.store.Secrets().Seal(plain, []byte(aad)), nil
}

func (s *Server) openApp(aad string, sealed []byte, out any) error {
	if len(sealed) == 0 {
		return nil
	}
	plain, _, err := s.store.Secrets().Open(sealed, []byte(aad))
	if err != nil {
		return err
	}
	return json.Unmarshal(plain, out)
}

func (s *Server) fileApps() ([]apps.Def, []string) {
	var defs []apps.Def
	var problems []string
	for _, dir := range s.appsDirs() {
		d, errs := apps.LoadDir(dir)
		defs = append(defs, d...)
		for _, e := range errs {
			problems = append(problems, e.Error())
		}
	}
	return defs, problems
}

func (s *Server) resolvedApps(ctx context.Context) ([]resolvedApp, []string) {
	o := s.loadOrgApps(ctx)
	byID := map[string]int{}
	var out []resolvedApp
	put := func(r resolvedApp) {
		if i, ok := byID[r.def.ID]; ok {
			out[i] = r
			return
		}
		byID[r.def.ID] = len(out)
		out = append(out, r)
	}
	for _, d := range apps.Builtin {
		put(resolvedApp{def: d, enabled: !o.BuiltinOff})
	}
	files, problems := s.fileApps()
	for _, d := range files {
		put(resolvedApp{def: d, enabled: true, clientID: d.Auth.ClientID, clientSecret: d.Auth.ClientSecret, sharedKey: d.Auth.Key})
	}
	for _, c := range o.Custom {
		var sec orgAppSecrets
		s.openApp("app-custom:"+c.Def.ID, c.Sealed, &sec)
		put(resolvedApp{def: c.Def, enabled: true, clientID: c.Def.Auth.ClientID, clientSecret: sec.ClientSecret, sharedKey: sec.SharedKey})
	}
	for i := range out {
		set, ok := o.Settings[out[i].def.ID]
		if !ok {
			continue
		}
		switch {
		case set.Disabled:
			out[i].enabled = false
		case set.Enabled:
			out[i].enabled = true
		}
		if set.ClientID != "" {
			out[i].clientID = set.ClientID
		}
		var sec orgAppSecrets
		if s.openApp("app-setting:"+out[i].def.ID, set.Sealed, &sec) == nil {
			if sec.ClientSecret != "" {
				out[i].clientSecret = sec.ClientSecret
			}
			if sec.SharedKey != "" {
				out[i].sharedKey = sec.SharedKey
			}
		}
	}
	for i := range out {
		out[i].unregistrable = o.Unregistrable[out[i].def.ID] == out[i].def.MCPURL
		out[i].def.Auth.ClientSecret = ""
		out[i].def.Auth.Key = ""
	}
	return out, problems
}

func (s *Server) resolvedApp(ctx context.Context, id string) (resolvedApp, bool) {
	list, _ := s.resolvedApps(ctx)
	for _, a := range list {
		if a.def.ID == id {
			return a, true
		}
	}
	return resolvedApp{}, false
}

func registrationRefusedMessage(name string) string {
	return name + " does not let new apps register automatically. An admin can add a client ID and secret in Admin → Apps."
}

func (a resolvedApp) needsClient() bool {
	return a.def.Auth.Kind == apps.AuthOAuth && (a.unregistrable || slices.Contains(apps.NeedsClient, a.def.ID))
}

func (a resolvedApp) needsAdmin() string {
	switch a.def.Auth.Kind {
	case apps.AuthOAuth:
		if a.clientID == "" && slices.Contains(apps.NeedsClient, a.def.ID) {
			return a.def.Name + " does not let new apps register automatically, so an admin must first create an OAuth app there and enter its client ID and secret in Admin → Apps."
		}
		if a.clientID == "" && a.unregistrable {
			return registrationRefusedMessage(a.def.Name)
		}
	case apps.AuthKey:
		if a.def.Auth.Shared && a.sharedKey == "" {
			return "An admin must enter the shared key for " + a.def.Name + " in Admin → Apps."
		}
	}
	return ""
}

func (c storedConnection) is(appID, account string) bool {
	return c.AppID == appID && c.Account == account
}

func (c storedConnection) view() api.AppConnection {
	return api.AppConnection{Account: c.Account, Identity: c.Identity, Status: c.Status, Error: c.Error, ConnectedAt: c.ConnectedAt, Tools: c.Tools}
}

func (s *Server) appView(a resolvedApp, conns []storedConnection) api.App {
	v := api.App{
		ID:          a.def.ID,
		Name:        a.def.Name,
		Description: a.def.Description,
		Category:    a.def.Category,
		Domain:      a.def.Domain,
		MCPURL:      a.def.MCPURL,
		Source:      a.def.Source,
		Enabled:     a.enabled,
		NeedsAdmin:  a.needsAdmin(),
		Auth: api.AppAuth{
			Kind:            a.def.Auth.Kind,
			Scopes:          a.def.Auth.Scopes,
			ClientID:        a.clientID,
			HasClientSecret: a.clientSecret != "",
			SetupURL:        a.def.Auth.SetupURL,
			SetupHint:       a.def.Auth.SetupHint,
			NeedsClient:     a.needsClient(),
			Header:          a.def.Auth.Header,
			Prefix:          a.def.Auth.Prefix,
			KeyURL:          a.def.Auth.KeyURL,
			Shared:          a.def.Auth.Shared,
			HasSharedKey:    a.sharedKey != "",
		},
	}
	v.Ready = v.Enabled && v.NeedsAdmin == ""
	for _, c := range conns {
		v.Connections = append(v.Connections, c.view())
	}
	if len(v.Connections) > 0 {
		v.Connection = &v.Connections[0]
	} else if a.def.Auth.Kind == apps.AuthNone || (a.def.Auth.Kind == apps.AuthKey && a.def.Auth.Shared && a.sharedKey != "") {
		v.Connection = &api.AppConnection{Status: api.AppConnected}
	}
	return v
}

func (s *Server) connections(ctx context.Context, userID string) []storedConnection {
	var conns []storedConnection
	s.userSetting(ctx, userID, appConnectionsSetting, &conns)
	return conns
}

func (s *Server) connection(ctx context.Context, userID, appID, account string) (storedConnection, bool) {
	for _, c := range s.connections(ctx, userID) {
		if c.is(appID, account) {
			return c, true
		}
	}
	return storedConnection{}, false
}

func connectionsOf(conns []storedConnection, appID string) []storedConnection {
	var out []storedConnection
	for _, c := range conns {
		if c.AppID == appID {
			out = append(out, c)
		}
	}
	slices.SortStableFunc(out, func(a, b storedConnection) int { return strings.Compare(a.Account, b.Account) })
	return out
}

func (s *Server) appConnections(ctx context.Context, userID, appID string) []storedConnection {
	return connectionsOf(s.connections(ctx, userID), appID)
}

func (s *Server) changeConnections(ctx context.Context, userID string, change func([]storedConnection) []storedConnection) error {
	s.apps.connMu.Lock()
	defer s.apps.connMu.Unlock()
	return s.setUserSetting(ctx, userID, appConnectionsSetting, change(s.connections(ctx, userID)))
}

func connectionAAD(userID, appID, account string) string {
	aad := "app-connection:" + userID + ":" + appID
	if account != "" {
		aad += ":" + account
	}
	return aad
}

func accountLabel(name, account string) string {
	if account == "" {
		return name
	}
	return name + " (" + account + ")"
}

func (s *Server) saveConnection(ctx context.Context, userID, appID, account string, secret connectionSecret, probe probeResult) error {
	sealed, err := s.sealApp(connectionAAD(userID, appID, account), secret)
	if err != nil {
		return err
	}
	err = s.changeConnections(ctx, userID, func(conns []storedConnection) []storedConnection {
		conns = slices.DeleteFunc(conns, func(c storedConnection) bool { return c.is(appID, account) })
		return append(conns, storedConnection{AppID: appID, Account: account, Identity: probe.identity, Sealed: sealed, Status: api.AppConnected, Tools: probe.tools, ConnectedAt: time.Now().UTC()})
	})
	if err == nil {
		s.dropRemote(userID, appID, account)
		s.bumpApps(userID)
	}
	return err
}

func sentence(msg string) string {
	if msg == "" {
		return msg
	}
	r, size := utf8.DecodeRuneInString(msg)
	msg = string(unicode.ToUpper(r)) + msg[size:]
	if !strings.HasSuffix(msg, ".") {
		msg += "."
	}
	return msg
}

func signedOutProblem(name string) string {
	return name + " signed you out, or the sign-in expired. Sign in again to keep using it."
}

var appUnreachableSigns = []string{"not found", "bad gateway", "service unavailable", "gateway timeout", "no such host", "connection refused", "deadline exceeded", "timeout", "eof"}

func appUnreachable(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	for _, sign := range appUnreachableSigns {
		if strings.Contains(lower, sign) {
			return true
		}
	}
	return false
}

func keyRefusal(name string, err error) string {
	reason := lastReason(err)
	if appUnreachable(err) {
		return name + " is not answering at its address right now (" + reason + "), so ent could not check the key and saved nothing. Try again later."
	}
	return name + " did not accept that key (" + reason + "). Check that you copied all of it."
}

func lastReason(err error) string {
	reason := err.Error()
	if i := strings.LastIndex(reason, ": "); i >= 0 {
		reason = reason[i+2:]
	}
	return strings.Trim(strings.TrimSpace(reason), `"`)
}

const signInServerDownText = "sign-in server did not answer"

func signInServerDown(name string, err error) error {
	return errors.New(name + "'s " + signInServerDownText + " (" + lastReason(err) + "), so ent could not renew the sign-in. You are still signed in; try again in a minute.")
}

func signInUnreachable(name, mcpURL string, err error) string {
	return "ent could not reach " + name + "'s sign-in at " + hostOf(mcpURL) + " (" + lastReason(err) + "). Try again in a minute. If it keeps failing, ask an admin to check the app's MCP server URL."
}

func toolListingProblem(name string, err error) string {
	return "Connected, but " + name + " did not list its tools (" + lastReason(err) + "). Disconnect and connect it again, or ask an admin to check the app."
}

func (s *Server) markConnection(ctx context.Context, userID, appID, account, status, problem string, tools int) {
	s.changeConnections(ctx, userID, func(conns []storedConnection) []storedConnection {
		for i := range conns {
			if conns[i].is(appID, account) {
				changed := conns[i].Status != status
				conns[i].Status = status
				conns[i].Error = problem
				if tools >= 0 {
					conns[i].Tools = tools
				}
				if changed {
					go s.bumpApps(userID)
				}
			}
		}
		return conns
	})
}

func (s *Server) bumpApps(userID string) {
	s.apps.mu.Lock()
	s.apps.init()
	s.apps.versions[userID]++
	if ch, ok := s.apps.changed[userID]; ok {
		close(ch)
		delete(s.apps.changed, userID)
	}
	s.apps.mu.Unlock()
	s.events.Publish(api.Event{Type: api.EventApps, UserID: userID})
}

func (s *Server) bumpAllApps(ctx context.Context) {
	users, err := s.store.Users(ctx)
	if err != nil {
		return
	}
	for _, u := range users {
		s.bumpApps(u.ID)
	}
}

func (s *Server) appsVersion(userID string) (string, <-chan struct{}) {
	s.apps.mu.Lock()
	defer s.apps.mu.Unlock()
	s.apps.init()
	ch, ok := s.apps.changed[userID]
	if !ok {
		ch = make(chan struct{})
		s.apps.changed[userID] = ch
	}
	return s.apps.epoch + "-" + strconv.FormatInt(s.apps.versions[userID], 10), ch
}

func (s *Server) appsRedirectURL() string {
	return s.cfg.BaseURL + "/api/v1/apps/callback"
}

func (s *Server) handleListApps(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := principalFrom(ctx).user
	list, _ := s.resolvedApps(ctx)
	conns := s.connections(ctx, user.ID)
	out := api.AppsList{Admin: user.Admin, RedirectURL: s.appsRedirectURL(), Apps: []api.App{}}
	for _, a := range list {
		mine := connectionsOf(conns, a.def.ID)
		if len(mine) == 0 && (!a.enabled || a.needsAdmin() != "") {
			continue
		}
		out.Apps = append(out.Apps, s.appView(a, mine))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAdminListApps(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := principalFrom(ctx).user
	list, problems := s.resolvedApps(ctx)
	conns := s.connections(ctx, user.ID)
	out := api.AppsList{Admin: true, RedirectURL: s.appsRedirectURL(), Apps: []api.App{}, FileErrors: problems, AppsDir: s.appsDirs()[0]}
	for _, a := range list {
		out.Apps = append(out.Apps, s.appView(a, connectionsOf(conns, a.def.ID)))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) turnBuiltinAppsOffOnFreshInstall(ctx context.Context) error {
	if !s.awaitingFirstAdmin(ctx) {
		return nil
	}
	found, err := s.store.SettingJSON(ctx, orgAppsSetting, &orgApps{})
	if err != nil || found {
		return err
	}
	return s.changeOrgApps(ctx, func(o *orgApps) error {
		o.BuiltinOff = true
		return nil
	})
}

func (s *Server) handleSetAppKey(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := principalFrom(ctx).user
	a, ok := s.resolvedApp(ctx, r.PathValue("app"))
	if !ok || !a.enabled {
		writeError(w, http.StatusNotFound, "no such app")
		return
	}
	if a.def.Auth.Kind != apps.AuthKey || a.def.Auth.Shared {
		writeError(w, http.StatusBadRequest, a.def.Name+" does not take a personal key")
		return
	}
	var req api.AppKeyRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	key := strings.TrimSpace(req.Key)
	if key == "" {
		writeError(w, http.StatusBadRequest, "Paste the key first.")
		return
	}
	account, err := api.AppAccountName(req.Account)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if account == "" && req.RequestID != "" {
		account = s.requestedAccount(req.RequestID, user.ID, a.def.ID)
	}
	probe, err := s.probeApp(ctx, a, credential{header: a.def.Auth.Header, value: a.def.Auth.Prefix + key})
	if err != nil {
		writeError(w, http.StatusBadRequest, keyRefusal(a.def.Name, err))
		return
	}
	if err := s.saveConnection(ctx, user.ID, a.def.ID, account, connectionSecret{Key: key}, probe); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.finishAppRequests(user.ID, a.def.ID, account, api.AppRequestConnected, "")
	writeJSON(w, http.StatusOK, s.appView(a, s.appConnections(ctx, user.ID, a.def.ID)))
}

func (s *Server) handleDeleteAppConnection(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := principalFrom(ctx).user
	appID := r.PathValue("app")
	account, err := api.AppAccountName(r.URL.Query().Get("account"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.changeConnections(ctx, user.ID, func(conns []storedConnection) []storedConnection {
		return slices.DeleteFunc(conns, func(c storedConnection) bool { return c.is(appID, account) })
	}); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.dropRemote(user.ID, appID, account)
	s.bumpApps(user.ID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAdminSetApp(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("app")
	if _, ok := s.resolvedApp(ctx, id); !ok {
		writeError(w, http.StatusNotFound, "no such app")
		return
	}
	var req api.AppSettingsRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	err := s.changeOrgApps(ctx, func(o *orgApps) error {
		set := o.Settings[id]
		if req.Enabled != nil {
			set.Disabled = !*req.Enabled
			set.Enabled = *req.Enabled
		}
		if req.ClientID != nil {
			if set.ClientID != strings.TrimSpace(*req.ClientID) {
				delete(o.Registrations, id)
			}
			set.ClientID = strings.TrimSpace(*req.ClientID)
		}
		if req.ClientSecret != nil || req.SharedKey != nil {
			var sec orgAppSecrets
			s.openApp("app-setting:"+id, set.Sealed, &sec)
			if req.ClientSecret != nil {
				sec.ClientSecret = strings.TrimSpace(*req.ClientSecret)
			}
			if req.SharedKey != nil {
				sec.SharedKey = strings.TrimSpace(*req.SharedKey)
			}
			sealed, err := s.sealApp("app-setting:"+id, sec)
			if err != nil {
				return err
			}
			set.Sealed = sealed
		}
		o.Settings[id] = set
		return nil
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.dropRemotesFor(id)
	s.bumpAllApps(ctx)
	s.finishReadyAppRequests(ctx, id)
	a, _ := s.resolvedApp(ctx, id)
	writeJSON(w, http.StatusOK, s.appView(a, nil))
}

func (s *Server) handleAdminAddApp(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req api.CustomAppRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	def := apps.Def{
		ID:          req.ID,
		Name:        req.Name,
		Description: strings.TrimSpace(req.Description),
		Domain:      strings.TrimSpace(req.Domain),
		Category:    "Custom",
		MCPURL:      strings.TrimSpace(req.MCPURL),
		Source:      "custom",
		Auth: apps.Auth{
			Kind:     req.AuthKind,
			Scopes:   req.Scopes,
			ClientID: strings.TrimSpace(req.ClientID),
			Header:   strings.TrimSpace(req.Header),
			Prefix:   req.Prefix,
			KeyURL:   strings.TrimSpace(req.KeyURL),
			Shared:   req.Shared,
		},
	}
	if strings.TrimSpace(req.ID) == "" && strings.TrimSpace(req.Name) != "" && apps.Slug(req.Name) == "" {
		writeError(w, http.StatusBadRequest, "Give the app a name with at least two letters or digits.")
		return
	}
	if err := def.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, sentence(err.Error()))
		return
	}
	if def.ID == "slack" {
		writeError(w, http.StatusBadRequest, "Slack is ent's own Slack app; set it up on the Slack card instead.")
		return
	}
	if existing, ok := s.resolvedApp(ctx, def.ID); ok {
		writeError(w, http.StatusConflict, "There is already an app called "+existing.def.Name+". Give this one another name, or use the gear on "+existing.def.Name+" to change how it signs in.")
		return
	}
	sealed, err := s.sealApp("app-custom:"+def.ID, orgAppSecrets{ClientSecret: strings.TrimSpace(req.ClientSecret), SharedKey: strings.TrimSpace(req.SharedKey)})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	err = s.changeOrgApps(ctx, func(o *orgApps) error {
		o.Custom = slices.DeleteFunc(o.Custom, func(c customApp) bool { return c.Def.ID == def.ID })
		o.Custom = append(o.Custom, customApp{Def: def, Sealed: sealed})
		delete(o.Registrations, def.ID)
		return nil
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	auditTarget(r, "app", def.ID, def.Name)
	s.dropRemotesFor(def.ID)
	s.bumpAllApps(ctx)
	a, _ := s.resolvedApp(ctx, def.ID)
	if req.RequestID != "" {
		s.retargetAppRequest(ctx, req.RequestID, principalFrom(ctx).user.ID, a)
	}
	s.finishReadyAppRequests(ctx, def.ID)
	view := s.appView(a, nil)
	view.Warning = unansweredMCPServer(ctx, def.MCPURL)
	writeJSON(w, http.StatusOK, view)
}

const mcpProbeLimit = 6 * time.Second

func unansweredMCPServer(ctx context.Context, mcpURL string) string {
	ctx, cancel := context.WithTimeout(ctx, mcpProbeLimit)
	defer cancel()
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"ent","version":"1"}}}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, mcpURL, strings.NewReader(body))
	if err != nil {
		return ""
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	reason := ""
	resp, err := appsHTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return slowMCPServerWarning(hostOf(mcpURL), mcpProbeLimit)
		}
		reason = lastReason(err)
	} else {
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone || resp.StatusCode >= 500 {
			reason = strings.TrimSpace(resp.Status)
		}
	}
	if reason == "" {
		return ""
	}
	return "ent added it, but its MCP server at " + hostOf(mcpURL) + " did not answer (" + reason + "), so nobody can connect it yet. Check the URL with the gear; to use another one, remove the app and add it again."
}

func slowMCPServerWarning(host string, limit time.Duration) string {
	return "ent added it, but its MCP server at " + host + " did not answer within " + limit.String() + ". If it is only slow, people can still connect it and the sign-in takes longer; if it is down or the URL is wrong, nobody can. Check the URL with the gear; to use another one, remove the app and add it again."
}

func (s *Server) handleAdminDeleteApp(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("app")
	found := false
	err := s.changeOrgApps(ctx, func(o *orgApps) error {
		n := len(o.Custom)
		o.Custom = slices.DeleteFunc(o.Custom, func(c customApp) bool { return c.Def.ID == id })
		found = n != len(o.Custom)
		delete(o.Registrations, id)
		delete(o.Settings, id)
		return nil
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "only apps added in the dashboard can be removed here; built-in apps can be turned off, and apps from files are removed by deleting their file")
		return
	}
	s.forgetConnections(ctx, id)
	s.dropRemotesFor(id)
	s.bumpAllApps(ctx)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) forgetConnections(ctx context.Context, appID string) {
	users, err := s.store.Users(ctx)
	if err != nil {
		s.log.Warn("listing users to forget app connections failed", "app", appID, "err", err)
		return
	}
	for _, u := range users {
		if len(s.appConnections(ctx, u.ID, appID)) == 0 {
			continue
		}
		s.changeConnections(ctx, u.ID, func(conns []storedConnection) []storedConnection {
			return slices.DeleteFunc(conns, func(c storedConnection) bool { return c.AppID == appID })
		})
	}
}
