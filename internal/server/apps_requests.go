package server

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/apps"
	"github.com/Askrike/ent/internal/store"
)

const (
	appRequestTTL  = 24 * time.Hour
	appRequestWait = 15 * time.Second
	appRequestPush = 45 * time.Second
)

type appRequestEntry struct {
	req     api.AppRequest
	userID  string
	changed chan struct{}
}

func (s *Server) publishAppRequest(e *appRequestEntry) {
	s.saveAppRequestsLocked()
	sb := api.Sandbox{ID: e.req.SandboxID, Name: e.req.SandboxName, UserID: e.userID}
	req := e.req
	s.events.Publish(api.Event{Type: api.EventAppRequest, Sandbox: &sb, UserID: e.userID, AppRequest: &req})
	close(e.changed)
	e.changed = make(chan struct{})
	if req.ClaudeID != "" {
		go s.publishSessions(req.SandboxID)
	}
}

func (s *Server) askingApps() map[string]string {
	s.apps.mu.Lock()
	defer s.apps.mu.Unlock()
	s.appRequestsLocked()
	names := map[string]string{}
	for _, e := range s.apps.requests {
		if e.req.ClaudeID != "" && e.req.State == api.AppRequestAsking && e.req.Kind != api.AppRequestPay {
			names[e.req.ClaudeID] = accountLabel(e.req.AppName, e.req.Account)
		}
	}
	return names
}

func (s *Server) appConnectURL(appID, account, requestID string) string {
	q := url.Values{}
	if requestID != "" {
		q.Set("request", requestID)
	}
	if account != "" {
		q.Set("account", account)
	}
	u := s.cfg.BaseURL + "/api/v1/apps/" + url.PathEscape(appID) + "/authorize"
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	return u
}

func (s *Server) availableAppNames(list []resolvedApp) string {
	var names []string
	for _, a := range list {
		if a.enabled && a.needsAdmin() == "" {
			names = append(names, a.def.Name+" ("+a.def.ID+")")
		}
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

func (s *Server) pickAmongApps(ctx context.Context, userID string, list []resolvedApp, candidates []apps.Def) (apps.Def, string) {
	byID := map[string]resolvedApp{}
	for _, a := range list {
		byID[a.def.ID] = a
	}
	var usable []resolvedApp
	for _, d := range candidates {
		if a := byID[d.ID]; a.enabled && a.needsAdmin() == "" {
			usable = append(usable, a)
		}
	}
	for _, a := range usable {
		for _, conn := range s.appConnections(ctx, userID, a.def.ID) {
			if conn.Status == api.AppConnected {
				return a.def, ""
			}
		}
	}
	switch len(usable) {
	case 0:
		return candidates[0], ""
	case 1:
		return usable[0].def, ""
	}
	names := make([]string, len(usable))
	for i, a := range usable {
		names[i] = fmt.Sprintf("%s (%q)", a.def.Name, a.def.ID)
	}
	return apps.Def{}, "Several apps match that: " + strings.Join(names, ", ") + ". Ask the user which one they use, then call connect_app again with its id."
}

func (s *Server) createAppRequest(ctx context.Context, rec store.SandboxRecord, in api.AppConnectCreate) (api.AppConnectResult, error) {
	if isSlackAppName(in.App) {
		return s.createSlackRequest(ctx, rec, in)
	}
	account, err := api.AppAccountName(in.Account)
	if err != nil {
		return api.AppConnectResult{Done: true, Message: fmt.Sprintf("%q is not a usable account name. %s Call connect_app again with such a name.", in.Account, err.Error())}, nil
	}
	list, _ := s.resolvedApps(ctx)
	var defs []apps.Def
	for _, a := range list {
		defs = append(defs, a.def)
	}
	candidates := apps.MatchAll(defs, in.App)
	if len(candidates) > 1 {
		pick, question := s.pickAmongApps(ctx, rec.UserID, list, candidates)
		if question != "" {
			return api.AppConnectResult{Done: true, Message: question}, nil
		}
		candidates = []apps.Def{pick}
	}
	admin := s.isAdminUser(ctx, rec.UserID)
	if len(candidates) == 0 {
		if admin && strings.TrimSpace(in.App) != "" {
			return s.askToConnect(ctx, rec, in, connectTarget{name: strings.TrimSpace(in.App), authKind: customAppAuthKind, url: s.adminAppsURL("")}), nil
		}
		offered := "This ent server offers no apps yet."
		if names := s.availableAppNames(list); names != "" {
			offered = "Apps this ent server offers: " + names + "."
		}
		return api.AppConnectResult{Done: true, Message: fmt.Sprintf("ent has no app called %q. %s An admin can add any other remote MCP server as a custom app in Admin → Apps (%s/admin/apps).", in.App, offered, s.cfg.BaseURL)}, nil
	}
	def := candidates[0]
	var a resolvedApp
	for _, r := range list {
		if r.def.ID == def.ID {
			a = r
		}
	}
	if admin && (!a.enabled || a.needsAdmin() != "") {
		return s.askToConnect(ctx, rec, in, connectTarget{id: a.def.ID, name: a.def.Name, domain: a.def.Domain, authKind: a.def.Auth.Kind, url: s.adminAppsURL(a.def.ID)}), nil
	}
	if !a.enabled {
		return api.AppConnectResult{Done: true, Message: a.def.Name + " is turned off on this ent server. Ask an admin to turn it on in Admin → Apps."}, nil
	}
	if msg := a.needsAdmin(); msg != "" {
		return api.AppConnectResult{Done: true, Message: msg}, nil
	}
	if a.def.Auth.Kind == apps.AuthNone || (a.def.Auth.Kind == apps.AuthKey && a.def.Auth.Shared) {
		return api.AppConnectResult{Done: true, Message: fmt.Sprintf("%s needs no sign-in on this server and has a single shared account; its tools are in this session as mcp__apps__%s*.", a.def.Name, api.AppToolPrefix(a.def.ID, ""))}, nil
	}
	conns := s.appConnections(ctx, rec.UserID, a.def.ID)
	if in.Account == "" && len(conns) > 0 {
		var stale []storedConnection
		for _, c := range conns {
			if c.Status != api.AppConnected {
				stale = append(stale, c)
			}
		}
		if len(stale) != 1 {
			return api.AppConnectResult{Done: true, Message: alreadyConnectedMessage(a, conns)}, nil
		}
		account = stale[0].Account
	}
	for _, c := range conns {
		if c.Account == account && c.Status == api.AppConnected {
			return api.AppConnectResult{Done: true, Message: alreadyConnectedMessage(a, conns)}, nil
		}
	}
	return s.askToConnect(ctx, rec, in, connectTarget{id: a.def.ID, account: account, name: a.def.Name, domain: a.def.Domain, authKind: a.def.Auth.Kind, url: func(requestID string) string { return s.appConnectURL(a.def.ID, account, requestID) }}), nil
}

func alreadyConnectedMessage(a resolvedApp, conns []storedConnection) string {
	var accounts []string
	for _, c := range conns {
		line := "mcp__apps__" + api.AppToolPrefix(a.def.ID, c.Account) + "*"
		var about []string
		if c.Account != "" {
			about = append(about, "account "+c.Account)
		}
		if c.Identity != "" {
			about = append(about, c.Identity)
		}
		if c.Status != api.AppConnected {
			about = append(about, "needs to be connected again: "+connectAppHint(a.def.ID, c.Account))
		}
		if len(about) > 0 {
			line += " (" + strings.Join(about, ", ") + ")"
		}
		accounts = append(accounts, line)
	}
	return fmt.Sprintf("%s is already connected. Its tools are in this session as %s. To connect another %s account as well, call connect_app again with app %q and account set to a short lowercase name for it, such as \"work\" or \"personal\"; its tools then appear as mcp__apps__%s<account>_*.", a.def.Name, strings.Join(accounts, "; "), a.def.Name, a.def.ID, api.AppToolPrefix(a.def.ID, ""))
}

const customAppAuthKind = "custom"

func (s *Server) isAdminUser(ctx context.Context, userID string) bool {
	u, err := s.store.User(ctx, userID)
	return err == nil && u.Admin
}

func (s *Server) adminAppsURL(appID string) func(string) string {
	return func(requestID string) string {
		q := url.Values{}
		if appID != "" {
			q.Set("connect", appID)
		}
		if requestID != "" {
			q.Set("request", requestID)
		}
		return s.cfg.BaseURL + "/admin/apps?" + q.Encode()
	}
}

func (s *Server) finishReadyAppRequests(ctx context.Context, appID string) {
	a, ok := s.resolvedApp(ctx, appID)
	if !ok || !a.enabled || a.needsAdmin() != "" {
		return
	}
	if a.def.Auth.Kind != apps.AuthNone && !(a.def.Auth.Kind == apps.AuthKey && a.def.Auth.Shared) {
		return
	}
	s.apps.mu.Lock()
	defer s.apps.mu.Unlock()
	s.appRequestsLocked()
	for _, e := range s.apps.requests {
		if e.req.AppID == appID && e.req.State == api.AppRequestAsking {
			e.req.State = api.AppRequestConnected
			e.req.Error = ""
			e.req.UpdatedAt = time.Now().UTC()
			s.publishAppRequest(e)
		}
	}
}

func (s *Server) retargetAppRequest(ctx context.Context, requestID, userID string, a resolvedApp) {
	s.apps.mu.Lock()
	defer s.apps.mu.Unlock()
	s.appRequestsLocked()
	e, ok := s.apps.requests[requestID]
	if !ok || e.userID != userID || e.req.State != api.AppRequestAsking || e.req.AuthKind != customAppAuthKind {
		return
	}
	e.req.AppID = a.def.ID
	e.req.AppName = a.def.Name
	e.req.AppDomain = a.def.Domain
	e.req.AuthKind = a.def.Auth.Kind
	e.req.ConnectURL = s.appConnectURL(a.def.ID, e.req.Account, requestID)
	e.req.Error = ""
	e.req.UpdatedAt = time.Now().UTC()
	s.publishAppRequest(e)
}

type connectTarget struct {
	id       string
	account  string
	name     string
	domain   string
	authKind string
	url      func(requestID string) string
}

func (s *Server) askToConnect(ctx context.Context, rec store.SandboxRecord, in api.AppConnectCreate, target connectTarget) api.AppConnectResult {
	now := time.Now().UTC()
	s.apps.mu.Lock()
	s.appRequestsLocked()
	for id, e := range s.apps.requests {
		if now.Sub(e.req.CreatedAt) > appRequestTTL {
			delete(s.apps.requests, id)
		}
	}
	for _, e := range s.apps.requests {
		if e.req.SandboxID == rec.ID && e.req.AppID == target.id && e.req.Account == target.account && e.req.State == api.AppRequestAsking && e.req.ClaudeID == in.ClaudeID {
			e.req.Reason = strings.TrimSpace(in.Reason)
			e.req.ToolUseID = in.ToolUseID
			e.req.UpdatedAt = now
			s.publishAppRequest(e)
			req := e.req
			s.apps.mu.Unlock()
			return api.AppConnectResult{Request: &req, Message: waitingAppMessage(req)}
		}
	}
	id := "ar_" + randomID(10)
	e := &appRequestEntry{
		userID:  rec.UserID,
		changed: make(chan struct{}),
		req: api.AppRequest{
			ID:          id,
			SandboxID:   rec.ID,
			SandboxName: rec.Name,
			ClaudeID:    in.ClaudeID,
			ToolUseID:   in.ToolUseID,
			AppID:       target.id,
			AppName:     target.name,
			Account:     target.account,
			AppDomain:   target.domain,
			AuthKind:    target.authKind,
			Reason:      strings.TrimSpace(in.Reason),
			State:       api.AppRequestAsking,
			ConnectURL:  target.url(id),
			CreatedAt:   now,
			UpdatedAt:   now,
		},
	}
	s.apps.requests[id] = e
	s.publishAppRequest(e)
	req := e.req
	s.apps.mu.Unlock()
	if req.ClaudeID != "" {
		go s.publishSessions(req.SandboxID)
	}
	go s.notifyAppRequest(context.WithoutCancel(ctx), rec, req)
	return api.AppConnectResult{Request: &req, Message: waitingAppMessage(req)}
}

func waitingAppMessage(req api.AppRequest) string {
	name := accountLabel(req.AppName, req.Account)
	return fmt.Sprintf("Waiting for the user to connect %s. A Connect %s card is showing in this session in the ent dashboard; they can also open %s", name, req.AppName, req.ConnectURL)
}

func (s *Server) notifyAppRequest(ctx context.Context, rec store.SandboxRecord, req api.AppRequest) {
	time.Sleep(appRequestPush)
	if current, ok := s.appRequest(req.ID); !ok || current.State != api.AppRequestAsking {
		return
	}
	subs, err := s.store.PushSubscriptions(ctx)
	if err != nil {
		return
	}
	msg := pushMessage{Title: "Connect " + accountLabel(req.AppName, req.Account), Body: pushBody("wants to use "+accountLabel(req.AppName, req.Account), rec.Name, req.Reason), URL: req.ConnectURL, Tag: req.ID}
	for _, sub := range subs {
		if sub.UserID != rec.UserID {
			continue
		}
		if err := s.deliver(ctx, sub, msg); err != nil {
			s.log.Warn("app request push failed", "sandbox", rec.Name, "err", err)
		}
	}
}

func (s *Server) appRequest(id string) (api.AppRequest, bool) {
	s.apps.mu.Lock()
	defer s.apps.mu.Unlock()
	s.appRequestsLocked()
	e, ok := s.apps.requests[id]
	if !ok {
		return api.AppRequest{}, false
	}
	return e.req, true
}

func (s *Server) requestedAccount(requestID, userID, appID string) string {
	s.apps.mu.Lock()
	defer s.apps.mu.Unlock()
	s.appRequestsLocked()
	e, ok := s.apps.requests[requestID]
	if !ok || e.userID != userID || e.req.AppID != appID {
		return ""
	}
	return e.req.Account
}

func (s *Server) updateAppRequest(id string, change func(*api.AppRequest)) {
	s.apps.mu.Lock()
	defer s.apps.mu.Unlock()
	s.appRequestsLocked()
	e, ok := s.apps.requests[id]
	if !ok {
		return
	}
	change(&e.req)
	e.req.UpdatedAt = time.Now().UTC()
	s.publishAppRequest(e)
}

func (s *Server) failAppRequest(id, problem string) {
	s.updateAppRequest(id, func(r *api.AppRequest) { r.Error = problem })
}

func (s *Server) finishAppRequests(userID, appID, account, state, problem string) {
	s.apps.mu.Lock()
	defer s.apps.mu.Unlock()
	s.appRequestsLocked()
	for _, e := range s.apps.requests {
		if e.userID == userID && e.req.AppID == appID && e.req.Account == account && e.req.State == api.AppRequestAsking {
			e.req.State = state
			e.req.Error = problem
			e.req.UpdatedAt = time.Now().UTC()
			s.publishAppRequest(e)
		}
	}
}

func (s *Server) waitAppRequest(ctx context.Context, id, sandboxID, since string) (api.AppRequest, error) {
	deadline := time.NewTimer(appRequestWait)
	defer deadline.Stop()
	for {
		s.apps.mu.Lock()
		s.appRequestsLocked()
		e, ok := s.apps.requests[id]
		if !ok || e.req.SandboxID != sandboxID {
			s.apps.mu.Unlock()
			return api.AppRequest{}, failWith(http.StatusNotFound, "this connect request expired; call connect_app again")
		}
		out := e.req
		changed := e.changed
		s.apps.mu.Unlock()
		if out.State != since || (out.Error != "" && since == api.AppRequestAsking) {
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

func (s *Server) handleMetaCreateAppRequest(w http.ResponseWriter, r *http.Request) {
	var in api.AppConnectCreate
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	out, err := s.createAppRequest(r.Context(), metaSandbox(r), in)
	if err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleMetaWaitAppRequest(w http.ResponseWriter, r *http.Request) {
	out, err := s.waitAppRequest(r.Context(), r.PathValue("rid"), metaSandbox(r).ID, r.URL.Query().Get("since"))
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) userAppRequests(userID string) []api.AppRequest {
	s.apps.mu.Lock()
	defer s.apps.mu.Unlock()
	s.appRequestsLocked()
	out := []api.AppRequest{}
	for _, e := range s.apps.requests {
		if e.userID == userID {
			out = append(out, e.req)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}

func (s *Server) handleListAppRequests(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.userAppRequests(currentUserID(r)))
}

func (s *Server) handleDeclineAppRequest(w http.ResponseWriter, r *http.Request) {
	userID := currentUserID(r)
	id := r.PathValue("rid")
	req, ok := s.appRequest(id)
	if !ok {
		writeError(w, http.StatusNotFound, "connect request not found")
		return
	}
	s.apps.mu.Lock()
	owner := s.apps.requests[id].userID
	s.apps.mu.Unlock()
	if owner != userID {
		writeError(w, http.StatusNotFound, "connect request not found")
		return
	}
	if req.State == api.AppRequestAsking {
		s.updateAppRequest(id, func(r *api.AppRequest) { r.State = api.AppRequestDeclined })
	}
	req, _ = s.appRequest(id)
	writeJSON(w, http.StatusOK, req)
}
