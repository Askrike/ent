package server

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/apps"
	"github.com/Askrike/ent/internal/brand"
	"golang.org/x/oauth2"
)

const (
	appAuthTTL          = 15 * time.Minute
	appRepeatWait       = 10 * time.Second
	callbackWorkTimeout = time.Minute
	appDiscoveryMaxAge  = 24 * time.Hour
)

var errNeedsReconnect = errors.New("needs to be connected again")

var appsHTTP = &http.Client{Timeout: 20 * time.Second}

type pendingAuth struct {
	userID    string
	appID     string
	account   string
	verifier  string
	requestID string
	returnTo  string
	discovery apps.Discovery
	client    apps.Client
	scopes    []string
	expires   time.Time
	used      bool
}

type credential struct {
	header string
	value  string
}

func (s *Server) appClient(ctx context.Context, a resolvedApp) (apps.Discovery, apps.Client, error) {
	if disc, ok := apps.StaticDiscovery(a.def); ok {
		method := "none"
		if a.clientSecret != "" {
			method = "client_secret_post"
		}
		return disc, apps.Client{ID: a.clientID, Secret: a.clientSecret, AuthMethod: method}, nil
	}
	redirect := s.appsRedirectURL()
	o := s.loadOrgApps(ctx)
	reg, cached := o.Registrations[a.def.ID]
	fresh := cached && reg.MCPURL == a.def.MCPURL && reg.RedirectURI == redirect && time.Since(reg.At) < appDiscoveryMaxAge
	if fresh && (a.clientID == "" || a.clientID == reg.ClientID) {
		client := apps.Client{ID: reg.ClientID, AuthMethod: reg.AuthMethod}
		var sec orgAppSecrets
		if err := s.openApp("app-registration:"+a.def.ID, reg.Sealed, &sec); err == nil {
			client.Secret = sec.ClientSecret
		}
		if a.clientID != "" {
			client.Secret = a.clientSecret
		}
		return reg.Discovery, client, nil
	}
	disc, err := apps.Discover(ctx, appsHTTP, a.def.MCPURL)
	if err != nil {
		return disc, apps.Client{}, err
	}
	var client apps.Client
	if a.clientID != "" {
		client = apps.Client{ID: a.clientID, Secret: a.clientSecret}
	} else {
		client, err = apps.Register(ctx, appsHTTP, disc, redirect, "ent ("+hostOf(s.cfg.BaseURL)+")", s.cfg.BaseURL, s.cfg.BaseURL+brand.AvatarPath, apps.SelectScopes(a.def, disc, nil))
		if errors.Is(err, apps.ErrRegistrationRefused) || errors.Is(err, apps.ErrNoRegistration) {
			s.changeOrgApps(ctx, func(o *orgApps) error {
				if o.Unregistrable == nil {
					o.Unregistrable = map[string]string{}
				}
				o.Unregistrable[a.def.ID] = a.def.MCPURL
				return nil
			})
		}
		if err != nil {
			return disc, client, err
		}
	}
	sealed, _ := s.sealApp("app-registration:"+a.def.ID, orgAppSecrets{ClientSecret: client.Secret})
	s.changeOrgApps(ctx, func(o *orgApps) error {
		o.Registrations[a.def.ID] = appRegistration{MCPURL: a.def.MCPURL, RedirectURI: redirect, Discovery: disc, ClientID: client.ID, AuthMethod: client.AuthMethod, Sealed: sealed, At: time.Now().UTC()}
		return nil
	})
	return disc, client, nil
}

func (s *Server) grantedScopes(ctx context.Context, userID, appID, account string) []string {
	conn, ok := s.connection(ctx, userID, appID, account)
	if !ok {
		return nil
	}
	var secret connectionSecret
	if s.openApp(connectionAAD(userID, appID, account), conn.Sealed, &secret) != nil {
		return conn.StepUpScopes
	}
	return apps.UnionScopes(secret.Scopes, conn.StepUpScopes)
}

func (s *Server) requireStepUp(ctx context.Context, userID string, a resolvedApp, account string, scopes []string) {
	problem := accountLabel(a.def.Name, account) + " asked for more access"
	if len(scopes) > 0 {
		problem += " (" + strings.Join(scopes, " ") + ")"
	}
	problem += ". Connect it again to grant it."
	s.changeConnections(ctx, userID, func(conns []storedConnection) []storedConnection {
		for i := range conns {
			if conns[i].is(a.def.ID, account) {
				conns[i].Status = api.AppNeedsReauth
				conns[i].Error = problem
				conns[i].StepUpScopes = apps.UnionScopes(conns[i].StepUpScopes, scopes)
			}
		}
		return conns
	})
	go s.bumpApps(userID)
}

func hostOf(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}
	return raw
}

func (s *Server) handleAuthorizeApp(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := principalFrom(ctx).user
	a, ok := s.resolvedApp(ctx, r.PathValue("app"))
	if !ok || !a.enabled {
		appPage(w, http.StatusNotFound, "App not available", "This app is not in your ent server's catalogue, or an admin turned it off.", "")
		return
	}
	requestID := r.URL.Query().Get("request")
	returnTo := safeReturn(r.URL.Query().Get("return"))
	account, err := api.AppAccountName(r.URL.Query().Get("account"))
	if err != nil {
		appPage(w, http.StatusBadRequest, "Could not connect "+a.def.Name, err.Error(), "/settings/apps")
		return
	}
	if account == "" && requestID != "" {
		account = s.requestedAccount(requestID, user.ID, a.def.ID)
	}
	if a.def.Auth.Kind != apps.AuthOAuth {
		target := "/settings/apps?connect=" + url.QueryEscape(a.def.ID)
		if requestID != "" {
			target += "&request=" + url.QueryEscape(requestID)
		}
		if account != "" {
			target += "&account=" + url.QueryEscape(account)
		}
		http.Redirect(w, r, target, http.StatusFound)
		return
	}
	if msg := a.needsAdmin(); msg != "" {
		appPage(w, http.StatusConflict, a.def.Name+" needs an admin first", msg, "/settings/apps")
		return
	}
	disc, client, err := s.appClient(ctx, a)
	if errors.Is(err, apps.ErrRegistrationRefused) || errors.Is(err, apps.ErrNoRegistration) {
		msg := registrationRefusedMessage(a.def.Name)
		if requestID != "" {
			s.failAppRequest(requestID, msg)
		}
		appPage(w, http.StatusConflict, a.def.Name+" needs an admin first", msg, "/settings/apps")
		return
	}
	if err != nil {
		s.log.Warn("starting an app sign-in failed", "app", a.def.ID, "err", err)
		msg := signInUnreachable(a.def.Name, a.def.MCPURL, err)
		if requestID != "" {
			s.failAppRequest(requestID, msg)
		}
		appPage(w, http.StatusBadGateway, "Could not connect "+a.def.Name, msg, "/settings/apps")
		return
	}
	scopes := apps.SelectScopes(a.def, disc, s.grantedScopes(ctx, user.ID, a.def.ID, account))
	verifier := oauth2.GenerateVerifier()
	state := randomHex(16)
	s.apps.mu.Lock()
	s.appsPendingLocked(ctx)
	now := time.Now()
	for k, p := range s.apps.pending {
		if now.After(p.expires) {
			delete(s.apps.pending, k)
		}
	}
	s.apps.pending[state] = pendingAuth{userID: user.ID, appID: a.def.ID, account: account, verifier: verifier, requestID: requestID, returnTo: returnTo, discovery: disc, client: client, scopes: scopes, expires: now.Add(appAuthTTL)}
	s.saveAppsPendingLocked(ctx)
	s.apps.mu.Unlock()
	cfg := apps.Config(disc, client, s.appsRedirectURL(), scopes)
	http.Redirect(w, r, apps.AuthCodeURL(cfg, disc, state, verifier, a.def.Auth.Params), http.StatusFound)
}

func (s *Server) browserAuth(next http.HandlerFunc) http.HandlerFunc {
	authed := s.auth(next)
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := s.authenticate(r); !ok {
			http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusFound)
			return
		}
		authed(w, r)
	}
}

func callbackContext(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), callbackWorkTimeout)
}

func safeReturn(raw string) string {
	if strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//") {
		return raw
	}
	return ""
}

func (s *Server) handleAppCallback(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := callbackContext(r)
	defer cancel()
	r = r.WithContext(ctx)
	q := r.URL.Query()
	state := q.Get("state")
	s.apps.mu.Lock()
	s.appsPendingLocked(r.Context())
	p, ok := s.apps.pending[state]
	if ok && !p.used {
		used := p
		used.used = true
		s.apps.pending[state] = used
		s.saveAppsPendingLocked(r.Context())
	}
	s.apps.mu.Unlock()
	if !ok || time.Now().After(p.expires) {
		appPage(w, http.StatusBadRequest, "This sign-in link expired", "Start again from Settings → Apps or from the card in your session.", "/settings/apps")
		return
	}
	if p.used {
		s.repeatedAppCallback(w, r, p)
		return
	}

	a, _ := s.resolvedApp(ctx, p.appID)
	name := accountLabel(cmpOr(a.def.Name, p.appID), p.account)
	if e := q.Get("error"); e != "" {
		msg, problem := callbackRefusal(cmpOr(a.def.Name, p.appID), p.account, e, q.Get("error_description"))
		if p.requestID != "" {
			state := api.AppRequestAsking
			if e == "access_denied" {
				state = api.AppRequestDeclined
			}
			s.updateAppRequest(p.requestID, func(req *api.AppRequest) {
				req.State = state
				req.Error = problem
			})
		}
		appPage(w, http.StatusBadRequest, name+" was not connected", msg, p.returnTo)
		return
	}
	cfg := apps.Config(p.discovery, p.client, s.appsRedirectURL(), p.scopes)
	tok, err := apps.Exchange(ctx, appsHTTP, cfg, p.discovery, q.Get("code"), p.verifier)
	if err != nil {
		if p.requestID != "" {
			s.failAppRequest(p.requestID, err.Error())
		}
		appPage(w, http.StatusBadGateway, name+" was not connected", "Its sign-in server refused the code: "+err.Error(), p.returnTo)
		return
	}
	secret := connectionSecret{Token: tok, Client: p.client, Discovery: p.discovery, Scopes: p.scopes}
	probe, probeErr := s.probeApp(ctx, a, credential{header: "Authorization", value: "Bearer " + tok.AccessToken})
	if err := s.saveConnection(ctx, p.userID, p.appID, p.account, secret, probe); err != nil {
		appPage(w, http.StatusInternalServerError, name+" was not connected", err.Error(), p.returnTo)
		return
	}
	if probeErr != nil {
		s.markConnection(ctx, p.userID, p.appID, p.account, api.AppConnected, toolListingProblem(name, probeErr), -1)
	}
	s.finishAppRequests(p.userID, p.appID, p.account, api.AppRequestConnected, "")
	if p.returnTo != "" {
		http.Redirect(w, r, p.returnTo, http.StatusFound)
		return
	}
	if probeErr != nil {
		appPage(w, http.StatusOK, name+" is connected, but its tools did not load", toolListingProblem(name, probeErr), "")
		return
	}
	appPage(w, http.StatusOK, name+" is connected", fmt.Sprintf("Claude can use %s's %d tools in your sandboxes now, including in sessions that are already running. You can close this tab.", name, probe.tools), "")
}

func callbackRefusal(appName, account, code, description string) (string, string) {
	msg := strings.TrimSpace(description)
	if msg == "" {
		msg = accountLabel(appName, account) + " answered " + code + "."
	}
	if code == "access_denied" {
		connected := "it"
		if account != "" {
			connected = "the " + account + " account"
		}
		return "The sign-in on " + appName + "'s page was cancelled or refused, so ent did not connect " + connected + ".", ""
	}
	return msg, msg
}

func (s *Server) repeatedAppCallback(w http.ResponseWriter, r *http.Request, p pendingAuth) {
	a, _ := s.resolvedApp(r.Context(), p.appID)
	name := accountLabel(cmpOr(a.def.Name, p.appID), p.account)
	if e := r.URL.Query().Get("error"); e != "" {
		msg, _ := callbackRefusal(cmpOr(a.def.Name, p.appID), p.account, e, r.URL.Query().Get("error_description"))
		appPage(w, http.StatusBadRequest, name+" was not connected", msg, p.returnTo)
		return
	}
	deadline := time.Now().Add(appRepeatWait)
	for {
		if conn, ok := s.connection(r.Context(), p.userID, p.appID, p.account); ok && conn.Status == api.AppConnected && conn.ConnectedAt.After(p.expires.Add(-appAuthTTL)) {
			if p.returnTo != "" {
				http.Redirect(w, r, p.returnTo, http.StatusFound)
				return
			}
			appPage(w, http.StatusOK, name+" is connected", "Claude can use "+name+" in your sandboxes now. You can close this tab.", "")
			return
		}
		if time.Now().After(deadline) || r.Context().Err() != nil {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	appPage(w, http.StatusBadRequest, "This sign-in link was already used", "Check "+name+" in Settings → Apps, or start again from there.", "/settings/apps")
}

func appPage(w http.ResponseWriter, status int, title, message, link string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if link == "" && status != http.StatusOK {
		link = "/settings/apps"
	}
	more := ""
	if link != "" {
		more = `<p><a href="` + html.EscapeString(link) + `">Go back to ent</a></p>`
	}
	closer := ""
	if status == http.StatusOK {
		closer = `<script>if(window.opener){try{window.opener.postMessage({type:"ent-app-connected"},location.origin)}catch(e){}setTimeout(function(){window.close()},1200)}</script>`
	}
	fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="icon" type="image/svg+xml" href="/favicon.svg"><title>%s · ent</title><style>:root{color-scheme:light dark}body{margin:0;min-height:100vh;display:grid;place-items:center;background:#fff;color:#171717;font:14px/1.5 ui-sans-serif,system-ui,-apple-system,'Segoe UI',Roboto,sans-serif;-webkit-font-smoothing:antialiased}main{max-width:440px;padding:32px;box-sizing:border-box;width:100%%}h1{font-size:18px;font-weight:600;letter-spacing:-.01em;margin:0 0 6px}p{color:#5f5f5f;margin:0 0 14px}a{color:#171717;font-weight:500}.k{display:inline-block;margin-bottom:20px;font-weight:600;color:#171717}@media (prefers-color-scheme:dark){body{background:#0a0a0a;color:#ededed}p{color:#a1a1a1}a,.k{color:#ededed}}</style></head><body><main><div class="k">ent</div><h1>%s</h1><p>%s</p>%s</main>%s</body></html>`,
		html.EscapeString(title), html.EscapeString(title), html.EscapeString(message), more, closer)
}

func (s *Server) appCredential(ctx context.Context, userID string, a resolvedApp, account string, force bool) (credential, error) {
	switch a.def.Auth.Kind {
	case apps.AuthNone:
		return credential{}, nil
	case apps.AuthKey:
		if a.def.Auth.Shared {
			if a.sharedKey == "" {
				return credential{}, errors.New(a.needsAdmin())
			}
			return credential{header: a.def.Auth.Header, value: a.def.Auth.Prefix + a.sharedKey}, nil
		}
	}
	name := accountLabel(a.def.Name, account)
	aad := connectionAAD(userID, a.def.ID, account)
	conn, ok := s.connection(ctx, userID, a.def.ID, account)
	if !ok {
		return credential{}, fmt.Errorf("%s is not connected", name)
	}
	if conn.Status == api.AppNeedsReauth && !force {
		return credential{}, errNeedsReconnect
	}
	var secret connectionSecret
	if err := s.openApp(aad, conn.Sealed, &secret); err != nil {
		return credential{}, err
	}
	if a.def.Auth.Kind == apps.AuthKey {
		return credential{header: a.def.Auth.Header, value: a.def.Auth.Prefix + secret.Key}, nil
	}
	if secret.Token == nil {
		return credential{}, errNeedsReconnect
	}
	if secret.Token.Valid() && !force {
		return credential{header: "Authorization", value: "Bearer " + secret.Token.AccessToken}, nil
	}
	s.apps.credMu.Lock()
	defer s.apps.credMu.Unlock()
	if latest, ok := s.connection(ctx, userID, a.def.ID, account); ok {
		var again connectionSecret
		if s.openApp(aad, latest.Sealed, &again) == nil && again.Token != nil && again.Token.AccessToken != secret.Token.AccessToken && again.Token.Valid() {
			return credential{header: "Authorization", value: "Bearer " + again.Token.AccessToken}, nil
		}
	}
	if secret.Token.RefreshToken == "" {
		s.markConnection(ctx, userID, a.def.ID, account, api.AppNeedsReauth, signedOutProblem(name), -1)
		return credential{}, errNeedsReconnect
	}
	cfg := apps.Config(secret.Discovery, secret.Client, s.appsRedirectURL(), secret.Scopes)
	tok, err := apps.Refresh(ctx, appsHTTP, cfg, secret.Token)
	if err != nil {
		s.log.Warn("refreshing an app sign-in failed", "app", a.def.ID, "account", account, "user", userID, "err", err)
		if !apps.RefreshRefused(err) {
			return credential{}, signInServerDown(name, err)
		}
		s.markConnection(ctx, userID, a.def.ID, account, api.AppNeedsReauth, signedOutProblem(name), -1)
		return credential{}, errNeedsReconnect
	}
	if tok.RefreshToken == "" {
		tok.RefreshToken = secret.Token.RefreshToken
	}
	secret.Token = tok
	sealed, err := s.sealApp(aad, secret)
	if err != nil {
		return credential{}, err
	}
	s.changeConnections(ctx, userID, func(conns []storedConnection) []storedConnection {
		for i := range conns {
			if conns[i].is(a.def.ID, account) {
				conns[i].Sealed = sealed
				conns[i].Status = api.AppConnected
				conns[i].Error = ""
			}
		}
		return conns
	})
	return credential{header: "Authorization", value: "Bearer " + tok.AccessToken}, nil
}
