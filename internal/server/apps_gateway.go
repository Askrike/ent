package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/apps"
	"github.com/Askrike/ent/internal/brand"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	appToolsMaxAge   = 10 * time.Minute
	appConnectLimit  = 20 * time.Second
	appCallLimit     = 10 * time.Minute
	appToolsWait     = 15 * time.Second
	appToolNameLimit = 52
)

type remoteApp struct {
	mu      sync.Mutex
	session *mcp.ClientSession
	tools   []*mcp.Tool
	fetched time.Time
}

type authTransport struct {
	base   http.RoundTripper
	fixed  *credential
	cred   func(ctx context.Context, force bool) (credential, error)
	stepUp func(ctx context.Context, scopes []string)
}

func (t *authTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	send := func(force bool) (*http.Response, error) {
		c := credential{}
		if t.fixed != nil {
			c = *t.fixed
		} else {
			var err error
			if c, err = t.cred(req.Context(), force); err != nil {
				return nil, err
			}
		}
		out := req.Clone(req.Context())
		if force && req.GetBody != nil {
			body, err := req.GetBody()
			if err != nil {
				return nil, err
			}
			out.Body = body
		}
		if c.header != "" {
			out.Header.Set(c.header, c.value)
		}
		return t.base.RoundTrip(out)
	}
	resp, err := send(false)
	if err == nil && resp.StatusCode == http.StatusForbidden && t.stepUp != nil {
		if ch := apps.ParseScopeChallenge(resp.Header.Values("WWW-Authenticate")); ch.Error == "insufficient_scope" {
			resp.Body.Close()
			t.stepUp(req.Context(), ch.Scopes)
			return nil, errNeedsReconnect
		}
	}
	if err != nil || resp.StatusCode != http.StatusUnauthorized || t.fixed != nil || req.GetBody == nil {
		return resp, err
	}
	resp.Body.Close()
	return send(true)
}

func (s *Server) openRemote(ctx context.Context, a resolvedApp, transport *authTransport, onChange func()) (*mcp.ClientSession, error) {
	opts := &mcp.ClientOptions{}
	if onChange != nil {
		opts.ToolListChangedHandler = func(context.Context, *mcp.ToolListChangedRequest) { onChange() }
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "ent", Version: "1", Icons: brand.MCPIcons()}, opts)
	ctx, cancel := context.WithTimeout(ctx, appConnectLimit)
	defer cancel()
	return client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   a.def.MCPURL,
		HTTPClient: &http.Client{Transport: transport},
		MaxRetries: 2,
	}, nil)
}

func listAll(ctx context.Context, session *mcp.ClientSession) ([]*mcp.Tool, error) {
	var tools []*mcp.Tool
	for t, err := range session.Tools(ctx, nil) {
		if err != nil {
			return tools, err
		}
		tools = append(tools, t)
	}
	return tools, nil
}

func (s *Server) probeApp(ctx context.Context, a resolvedApp, c credential) (int, error) {
	if a.def.Native != "" {
		return s.probeMailApp(ctx, a, c)
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), appConnectLimit)
	defer cancel()
	session, err := s.openRemote(ctx, a, &authTransport{base: http.DefaultTransport, fixed: &c}, nil)
	if err != nil {
		return 0, err
	}
	defer session.Close()
	tools, err := listAll(ctx, session)
	return len(tools), err
}

func remoteKey(userID, appID string) string {
	return userID + "/" + appID
}

func (s *Server) remote(userID, appID string) *remoteApp {
	s.apps.mu.Lock()
	defer s.apps.mu.Unlock()
	s.apps.init()
	key := remoteKey(userID, appID)
	r, ok := s.apps.remotes[key]
	if !ok {
		r = &remoteApp{}
		s.apps.remotes[key] = r
	}
	return r
}

func (s *Server) dropRemote(userID, appID string) {
	s.apps.mu.Lock()
	s.apps.init()
	key := remoteKey(userID, appID)
	r := s.apps.remotes[key]
	delete(s.apps.remotes, key)
	s.apps.mu.Unlock()
	if r != nil {
		r.mu.Lock()
		if r.session != nil {
			go r.session.Close()
		}
		r.mu.Unlock()
	}
}

func (s *Server) closeRemotes() {
	s.apps.mu.Lock()
	remotes := s.apps.remotes
	s.apps.remotes = map[string]*remoteApp{}
	s.apps.mu.Unlock()
	for _, r := range remotes {
		r.mu.Lock()
		if r.session != nil {
			r.session.Close()
			r.session = nil
		}
		r.mu.Unlock()
	}
}

func (s *Server) dropRemotesFor(appID string) {
	s.apps.mu.Lock()
	s.apps.init()
	var users []string
	for key := range s.apps.remotes {
		if strings.HasSuffix(key, "/"+appID) {
			users = append(users, strings.TrimSuffix(key, "/"+appID))
		}
	}
	s.apps.mu.Unlock()
	for _, u := range users {
		s.dropRemote(u, appID)
	}
}

func (s *Server) remoteSession(ctx context.Context, userID string, a resolvedApp, r *remoteApp) (*mcp.ClientSession, error) {
	if r.session != nil {
		return r.session, nil
	}
	transport := &authTransport{base: http.DefaultTransport, cred: func(ctx context.Context, force bool) (credential, error) {
		return s.appCredential(context.WithoutCancel(ctx), userID, a, force)
	}, stepUp: func(ctx context.Context, scopes []string) {
		s.requireStepUp(context.WithoutCancel(ctx), userID, a, scopes)
	}}
	session, err := s.openRemote(context.WithoutCancel(ctx), a, transport, func() {
		go func() {
			r.mu.Lock()
			r.fetched = time.Time{}
			r.mu.Unlock()
			s.bumpApps(userID)
		}()
	})
	if err != nil {
		return nil, err
	}
	r.session = session
	return session, nil
}

func (s *Server) remoteTools(ctx context.Context, userID string, a resolvedApp) ([]*mcp.Tool, error) {
	r := s.remote(userID, a.def.ID)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.session != nil && time.Since(r.fetched) < appToolsMaxAge {
		return r.tools, nil
	}
	for attempt := 0; attempt < 2; attempt++ {
		session, err := s.remoteSession(ctx, userID, a, r)
		if err != nil {
			return nil, err
		}
		tools, err := listAll(ctx, session)
		if err == nil {
			r.tools = tools
			r.fetched = time.Now()
			return tools, nil
		}
		session.Close()
		r.session = nil
		if attempt == 1 || errors.Is(err, errNeedsReconnect) {
			return nil, err
		}
	}
	return nil, errors.New("unreachable")
}

var unsafeToolChars = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

func exposedToolName(appID, tool string) string {
	name := strings.ReplaceAll(appID, "-", "") + "_" + unsafeToolChars.ReplaceAllString(tool, "_")
	if len(name) <= appToolNameLimit {
		return name
	}
	sum := sha256.Sum256([]byte(appID + "/" + tool))
	return name[:appToolNameLimit-7] + "_" + hex.EncodeToString(sum[:])[:6]
}

type connectedApp struct {
	app  resolvedApp
	conn *storedConnection
}

func (s *Server) connectedApps(ctx context.Context, userID string) []connectedApp {
	list, _ := s.resolvedApps(ctx)
	conns := s.connections(ctx, userID)
	var out []connectedApp
	for _, a := range list {
		if !a.enabled || a.needsAdmin() != "" {
			continue
		}
		var conn *storedConnection
		for i := range conns {
			if conns[i].AppID == a.def.ID {
				conn = &conns[i]
			}
		}
		shared := a.def.Auth.Kind == apps.AuthNone || (a.def.Auth.Kind == apps.AuthKey && a.def.Auth.Shared)
		if conn == nil && !shared {
			continue
		}
		if conn == nil && a.def.Source == "builtin" {
			continue
		}
		out = append(out, connectedApp{app: a, conn: conn})
	}
	return out
}

func (s *Server) appTools(ctx context.Context, userID string) api.AppToolList {
	version, _ := s.appsVersion(userID)
	out := api.AppToolList{Version: version, Tools: []api.AppTool{}}
	connected := s.connectedApps(ctx, userID)
	type result struct {
		app   resolvedApp
		tools []*mcp.Tool
		err   error
	}
	results := make([]result, len(connected))
	var wg sync.WaitGroup
	for i, c := range connected {
		if c.conn != nil && c.conn.Status == api.AppNeedsReauth {
			results[i] = result{app: c.app, err: errNeedsReconnect}
			continue
		}
		if c.app.def.Native != "" {
			results[i] = result{app: c.app, tools: mailAppTools(c.app)}
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, appConnectLimit)
			defer cancel()
			tools, err := s.remoteTools(cctx, userID, c.app)
			results[i] = result{app: c.app, tools: tools, err: err}
			if c.conn != nil {
				go s.noteToolListing(context.WithoutCancel(ctx), userID, c.app.def.ID, len(tools), err)
			}
		}()
	}
	wg.Wait()
	for _, r := range results {
		if r.err != nil {
			if needsReconnect(r.err) {
				out.Errors = append(out.Errors, fmt.Sprintf("%s (%s) needs to be connected again. Call connect_app with app %q.", r.app.def.Name, r.app.def.ID, r.app.def.ID))
				continue
			}
			out.Errors = append(out.Errors, fmt.Sprintf("%s (%s): %v. Call connect_app with app %q to connect it again.", r.app.def.Name, r.app.def.ID, r.err, r.app.def.ID))
			continue
		}
		out.Apps = append(out.Apps, r.app.def.ID)
		for _, t := range r.tools {
			schema, _ := json.Marshal(t.InputSchema)
			if len(schema) == 0 || string(schema) == "null" {
				schema = json.RawMessage(`{"type":"object"}`)
			}
			var annotations json.RawMessage
			if t.Annotations != nil {
				annotations, _ = json.Marshal(t.Annotations)
			}
			out.Tools = append(out.Tools, api.AppTool{
				Name:        exposedToolName(r.app.def.ID, t.Name),
				Title:       t.Title,
				Description: "[" + r.app.def.Name + "] " + t.Description,
				InputSchema: schema,
				Annotations: annotations,
			})
		}
	}
	if slackTools := s.slackAppTools(ctx, userID); len(slackTools) > 0 {
		out.Apps = append(out.Apps, "slack")
		out.Tools = append(out.Tools, slackTools...)
	}
	sort.Slice(out.Tools, func(i, j int) bool { return out.Tools[i].Name < out.Tools[j].Name })
	return out
}

func (s *Server) noteToolListing(ctx context.Context, userID, appID string, tools int, err error) {
	conn, ok := s.connection(ctx, userID, appID)
	if !ok || conn.Status != api.AppConnected {
		return
	}
	switch {
	case err == nil && (conn.Tools != tools || conn.Error != ""):
		s.markConnection(ctx, userID, appID, api.AppConnected, "", tools)
	case err != nil && conn.Error == "":
		name := appID
		if a, ok := s.resolvedApp(ctx, appID); ok && a.def.Name != "" {
			name = a.def.Name
		}
		s.markConnection(ctx, userID, appID, api.AppConnected, toolListingProblem(name, err), -1)
	}
}

func (s *Server) callAppTool(ctx context.Context, userID string, call api.AppToolCall) *mcp.CallToolResult {
	fail := func(msg string) *mcp.CallToolResult {
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}}
	}
	if res, ok := s.callSlackTool(ctx, userID, call); ok {
		return res
	}
	for _, c := range s.connectedApps(ctx, userID) {
		prefix := strings.ReplaceAll(c.app.def.ID, "-", "") + "_"
		if !strings.HasPrefix(call.Name, prefix) {
			continue
		}
		if c.app.def.Native != "" {
			if res, ok := s.callMailTool(ctx, userID, c.app, call); ok {
				return res
			}
			continue
		}
		tools, err := s.remoteTools(ctx, userID, c.app)
		if err != nil {
			if needsReconnect(err) {
				return fail(fmt.Sprintf("%s needs to be connected again. Call connect_app with app %q, then try again.", c.app.def.Name, c.app.def.ID))
			}
			return fail(fmt.Sprintf("%s is not reachable: %v. If it needs to be connected again, call connect_app with app %q.", c.app.def.Name, err, c.app.def.ID))
		}
		for _, t := range tools {
			if exposedToolName(c.app.def.ID, t.Name) != call.Name {
				continue
			}
			args := map[string]any{}
			if len(call.Arguments) > 0 && string(call.Arguments) != "null" {
				if err := json.Unmarshal(call.Arguments, &args); err != nil {
					return fail("arguments must be a JSON object: " + err.Error())
				}
			}
			return s.callRemote(ctx, userID, c.app, t.Name, args)
		}
	}
	return fail("No connected app has a tool called " + call.Name + ". The list of app tools may have changed; check your tools again, or call connect_app.")
}

func (s *Server) callRemote(ctx context.Context, userID string, a resolvedApp, tool string, args map[string]any) *mcp.CallToolResult {
	r := s.remote(userID, a.def.ID)
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		r.mu.Lock()
		session, err := s.remoteSession(ctx, userID, a, r)
		r.mu.Unlock()
		if err != nil {
			lastErr = err
			break
		}
		cctx, cancel := context.WithTimeout(ctx, appCallLimit)
		res, err := session.CallTool(cctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		cancel()
		if err == nil {
			return res
		}
		lastErr = err
		if errors.Is(err, errNeedsReconnect) || ctx.Err() != nil {
			break
		}
		r.mu.Lock()
		if r.session == session {
			session.Close()
			r.session = nil
		}
		r.mu.Unlock()
	}
	msg := fmt.Sprintf("Calling %s on %s failed: %v", tool, a.def.Name, lastErr)
	if needsReconnect(lastErr) {
		msg = fmt.Sprintf("%s needs to be connected again. Call connect_app with app %q, then try again.", a.def.Name, a.def.ID)
	}
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}}
}

func (s *Server) handleMetaAppTools(w http.ResponseWriter, r *http.Request) {
	rec := metaSandbox(r)
	since := r.URL.Query().Get("version")
	version, changed := s.appsVersion(rec.UserID)
	if since != "" && since == version {
		select {
		case <-changed:
		case <-time.After(appToolsWait):
		case <-r.Context().Done():
			return
		}
	}
	writeJSON(w, http.StatusOK, s.appTools(r.Context(), rec.UserID))
}

func (s *Server) handleMetaCallAppTool(w http.ResponseWriter, r *http.Request) {
	var call api.AppToolCall
	if err := readJSON(r, &call); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.callAppToolPaying(r.Context(), metaSandbox(r), call))
}

func needsReconnect(err error) bool {
	return err != nil && (errors.Is(err, errNeedsReconnect) || strings.HasSuffix(err.Error(), errNeedsReconnect.Error()))
}
