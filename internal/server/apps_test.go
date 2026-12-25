package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/apps"
	"github.com/Askrike/ent/internal/store"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type fakeApp struct {
	*httptest.Server
	mu        sync.Mutex
	valid     map[string]bool
	issued    atomic.Int32
	refreshes atomic.Int32
	expiresIn int
	registers atomic.Int32
	callArgs  chan json.RawMessage

	challengeScope  string
	resourceScopes  []string
	serverScopes    []string
	registerStatus  int
	registeredScope string
	registeredLogo  string
	insufficient    string
	refuseRefresh   bool
	tokenDown       bool
}

func newFakeApp(t *testing.T) *fakeApp {
	f := &fakeApp{valid: map[string]bool{}, expiresIn: 3600, callArgs: make(chan json.RawMessage, 8)}
	mcpServer := mcp.NewServer(&mcp.Implementation{Name: "fake", Version: "1"}, nil)
	mcp.AddTool(mcpServer, &mcp.Tool{Name: "echo", Description: "Echo the text back."}, func(ctx context.Context, req *mcp.CallToolRequest, in struct {
		Text string `json:"text"`
	}) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "echo: " + in.Text}}}, nil, nil
	})
	streamable := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return mcpServer }, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		f.mu.Lock()
		ok := f.valid[tok]
		insufficient := f.insufficient
		f.mu.Unlock()
		if !ok {
			challenge := `Bearer resource_metadata="` + f.URL + `/.well-known/oauth-protected-resource/mcp"`
			if f.challengeScope != "" {
				challenge += `, scope="` + f.challengeScope + `"`
			}
			w.Header().Set("WWW-Authenticate", challenge)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if insufficient != "" {
			w.Header().Set("WWW-Authenticate", `Bearer error="insufficient_scope", scope="`+insufficient+`", resource_metadata="`+f.URL+`/.well-known/oauth-protected-resource/mcp"`)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Method == http.MethodPost {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			var msg struct {
				Method string `json:"method"`
				Params struct {
					Arguments json.RawMessage `json:"arguments"`
				} `json:"params"`
			}
			if json.Unmarshal(body, &msg) == nil && msg.Method == "tools/call" {
				select {
				case f.callArgs <- msg.Params.Arguments:
				default:
				}
			}
		}
		streamable.ServeHTTP(w, r)
	})
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"resource": f.URL + "/mcp", "authorization_servers": []string{f.URL}, "scopes_supported": f.resourceScopes})
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"issuer": f.URL, "authorization_endpoint": f.URL + "/authorize", "token_endpoint": f.URL + "/token",
			"registration_endpoint": f.URL + "/register", "response_types_supported": []string{"code"},
			"code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"},
			"scopes_supported": f.serverScopes,
		})
	})
	mux.HandleFunc("/register", func(w http.ResponseWriter, r *http.Request) {
		f.registers.Add(1)
		var meta struct {
			Scope string `json:"scope"`
			Logo  string `json:"logo_uri"`
		}
		json.NewDecoder(r.Body).Decode(&meta)
		f.mu.Lock()
		f.registeredScope = meta.Scope
		f.registeredLogo = meta.Logo
		f.mu.Unlock()
		if f.registerStatus != 0 {
			w.WriteHeader(f.registerStatus)
			w.Write([]byte(`Forbidden`))
			return
		}
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]any{"client_id": "client-1", "redirect_uris": []string{"https://ent.example.com/api/v1/apps/callback"}, "token_endpoint_auth_method": "none"})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		down := f.tokenDown
		f.mu.Unlock()
		if down {
			http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
			return
		}
		r.ParseForm()
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			if r.Form.Get("code") != "good-code" || r.Form.Get("code_verifier") == "" || r.Form.Get("resource") != f.URL+"/mcp" {
				w.WriteHeader(http.StatusBadRequest)
				json.NewEncoder(w).Encode(map[string]any{"error": "invalid_grant"})
				return
			}
		case "refresh_token":
			f.mu.Lock()
			refuse := f.refuseRefresh
			f.mu.Unlock()
			if refuse || r.Form.Get("refresh_token") != "refresh-1" {
				w.WriteHeader(http.StatusBadRequest)
				json.NewEncoder(w).Encode(map[string]any{"error": "invalid_grant"})
				return
			}
			f.refreshes.Add(1)
		}
		tok := fmt.Sprintf("access-%d", f.issued.Add(1))
		f.mu.Lock()
		f.valid = map[string]bool{tok: true}
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"access_token": tok, "token_type": "Bearer", "refresh_token": "refresh-1", "expires_in": f.expiresIn})
	})
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" {
			w.Header().Set("Content-Type", "application/json")
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(func() {
		f.CloseClientConnections()
		f.Close()
	})
	return f
}

func (f *fakeApp) revokeAll() {
	f.mu.Lock()
	f.valid = map[string]bool{}
	f.mu.Unlock()
}

func addFakeApp(t *testing.T, s *Server, admin api.User, f *fakeApp) {
	t.Helper()
	body := fmt.Sprintf(`{"name":"Fake Tracker","mcpUrl":%q,"authKind":"oauth"}`, f.URL+"/mcp")
	rec := httptest.NewRecorder()
	s.handleAdminAddApp(rec, withUser(httptest.NewRequest(http.MethodPost, "/api/v1/admin/apps", strings.NewReader(body)), admin))
	if rec.Code != http.StatusOK {
		t.Fatalf("add app: %d %s", rec.Code, rec.Body)
	}
}

func authorizeFake(t *testing.T, s *Server, u api.User, requestID string) *httptest.ResponseRecorder {
	t.Helper()
	target := "/api/v1/apps/fake-tracker/authorize"
	if requestID != "" {
		target += "?request=" + requestID
	}
	authReq := httptest.NewRequest(http.MethodGet, target, nil)
	authReq.SetPathValue("app", "fake-tracker")
	rec := httptest.NewRecorder()
	s.handleAuthorizeApp(rec, withUser(authReq, u))
	return rec
}

func authorizeFakeURL(t *testing.T, s *Server, u api.User, requestID string) url.Values {
	t.Helper()
	rec := authorizeFake(t, s, u, requestID)
	if rec.Code != http.StatusFound {
		t.Fatalf("authorize: %d %s", rec.Code, rec.Body)
	}
	loc, _ := url.Parse(rec.Header().Get("Location"))
	return loc.Query()
}

func signInFake(t *testing.T, s *Server, u api.User, requestID string) *httptest.ResponseRecorder {
	t.Helper()
	q := authorizeFakeURL(t, s, u, requestID)
	if q.Get("code_challenge_method") != "S256" || q.Get("client_id") != "client-1" || q.Get("resource") == "" {
		t.Fatalf("authorize URL is missing PKCE, client or resource: %s", q.Encode())
	}
	cb := httptest.NewRecorder()
	s.handleAppCallback(cb, httptest.NewRequest(http.MethodGet, "/api/v1/apps/callback?code=good-code&state="+url.QueryEscape(q.Get("state")), nil))
	return cb
}

func TestAppConnectFromChatEndToEnd(t *testing.T) {
	s := newTestServer(t)
	f := newFakeApp(t)
	admin := addUser(t, s, "admin", true)
	member := addUser(t, s, "member", false)
	addFakeApp(t, s, admin, f)
	sandbox := store.SandboxRecord{ID: "sbtest", Name: "box", UserID: member.ID}

	before := s.appTools(t.Context(), member.ID)
	if len(before.Tools) != 0 {
		t.Fatalf("tools before connecting: %+v", before.Tools)
	}

	created, err := s.createAppRequest(t.Context(), sandbox, api.AppConnectCreate{App: "Fake Tracker", Reason: "to file bugs", ToolUseID: "toolu_1", ClaudeID: "c1"})
	if err != nil || created.Done || created.Request == nil {
		t.Fatalf("create request: %+v %v", created, err)
	}
	if !strings.Contains(created.Request.ConnectURL, "/api/v1/apps/fake-tracker/authorize?request=") {
		t.Fatalf("connect URL: %s", created.Request.ConnectURL)
	}

	sessions := []api.ClaudeSession{{ID: "c1", SandboxID: sandbox.ID, Running: true, Working: true}}
	s.annotateSessions(t.Context(), sessions)
	if sessions[0].SignIn != "Fake Tracker" {
		t.Fatalf("a session waiting for a Connect card should need the person: %+v", sessions[0])
	}

	waited := make(chan api.AppRequest, 1)
	go func() {
		out, _ := s.waitAppRequest(context.Background(), created.Request.ID, sandbox.ID, api.AppRequestAsking)
		waited <- out
	}()

	cb := signInFake(t, s, member, created.Request.ID)
	if cb.Code != http.StatusOK || !strings.Contains(cb.Body.String(), "is connected") {
		t.Fatalf("callback: %d %s", cb.Code, cb.Body)
	}
	select {
	case got := <-waited:
		if got.State != api.AppRequestConnected {
			t.Fatalf("request state %q", got.State)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("waiting request did not wake up")
	}

	settled := []api.ClaudeSession{{ID: "c1", SandboxID: sandbox.ID, Running: true, Working: true}}
	s.annotateSessions(t.Context(), settled)
	if settled[0].SignIn != "" {
		t.Fatalf("a connected card still needs the person: %+v", settled[0])
	}

	after := s.appTools(t.Context(), member.ID)
	if len(after.Tools) != 1 || after.Tools[0].Name != "faketracker_echo" || after.Version == before.Version {
		t.Fatalf("tools after connecting: %+v (version %s → %s)", after.Tools, before.Version, after.Version)
	}
	res := s.callAppTool(t.Context(), member.ID, api.AppToolCall{Name: "faketracker_echo", Arguments: json.RawMessage(`{"text":"hi"}`)})
	if res.IsError || res.Content[0].(*mcp.TextContent).Text != "echo: hi" {
		t.Fatalf("call: %+v", res)
	}

	if adminTools := s.appTools(t.Context(), admin.ID); len(adminTools.Tools) != 0 {
		t.Fatalf("another user sees the member's connection: %+v", adminTools.Tools)
	}

	again, _ := s.createAppRequest(t.Context(), sandbox, api.AppConnectCreate{App: "fake-tracker"})
	if !again.Done || !strings.Contains(again.Message, "already connected") {
		t.Fatalf("second connect: %+v", again)
	}
	if n := f.registers.Load(); n != 1 {
		t.Fatalf("registered %d times", n)
	}
	f.mu.Lock()
	logo := f.registeredLogo
	f.mu.Unlock()
	if logo != s.cfg.BaseURL+"/icons/avatar.png" {
		t.Fatalf("registered with logo %q, want ent's picture", logo)
	}
}

func TestAppTokensRefreshWhenRejected(t *testing.T) {
	s := newTestServer(t)
	f := newFakeApp(t)
	admin := addUser(t, s, "admin", true)
	addFakeApp(t, s, admin, f)
	if cb := signInFake(t, s, admin, ""); cb.Code != http.StatusOK {
		t.Fatalf("callback: %d %s", cb.Code, cb.Body)
	}
	if res := s.callAppTool(t.Context(), admin.ID, api.AppToolCall{Name: "faketracker_echo", Arguments: json.RawMessage(`{"text":"one"}`)}); res.IsError {
		t.Fatalf("first call: %+v", res.Content)
	}
	f.revokeAll()
	s.dropRemote(admin.ID, "fake-tracker", "")
	res := s.callAppTool(t.Context(), admin.ID, api.AppToolCall{Name: "faketracker_echo", Arguments: json.RawMessage(`{"text":"two"}`)})
	if res.IsError {
		t.Fatalf("call after revoke: %+v", res.Content[0])
	}
	if f.refreshes.Load() < 1 {
		t.Fatal("token was not refreshed")
	}
}

func TestAppToolCallWithoutArgumentsSendsEmptyObject(t *testing.T) {
	s := newTestServer(t)
	f := newFakeApp(t)
	admin := addUser(t, s, "admin", true)
	addFakeApp(t, s, admin, f)
	if cb := signInFake(t, s, admin, ""); cb.Code != http.StatusOK {
		t.Fatalf("callback: %d %s", cb.Code, cb.Body)
	}
	for _, raw := range []json.RawMessage{nil, json.RawMessage(`null`)} {
		s.callAppTool(t.Context(), admin.ID, api.AppToolCall{Name: "faketracker_echo", Arguments: raw})
		select {
		case got := <-f.callArgs:
			if string(got) != "{}" {
				t.Fatalf("arguments %q were sent as %s, want {}", raw, got)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the app never received the call")
		}
	}
}

func TestDisabledAppIsHiddenAndRefused(t *testing.T) {
	s := newTestServer(t)
	turnBuiltinAppsOn(t, s)
	admin := addUser(t, s, "admin", true)
	member := addUser(t, s, "member", false)
	off := false
	body, _ := json.Marshal(api.AppSettingsRequest{Enabled: &off})
	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/apps/linear", strings.NewReader(string(body)))
	req.SetPathValue("app", "linear")
	rec := httptest.NewRecorder()
	s.handleAdminSetApp(rec, withUser(req, admin))
	if rec.Code != http.StatusOK {
		t.Fatalf("disable: %d %s", rec.Code, rec.Body)
	}
	list := httptest.NewRecorder()
	s.handleListApps(list, withUser(httptest.NewRequest(http.MethodGet, "/api/v1/apps", nil), member))
	if strings.Contains(list.Body.String(), `"id":"linear"`) {
		t.Fatal("members still see a disabled app")
	}
	out, _ := s.createAppRequest(t.Context(), store.SandboxRecord{ID: "sb", UserID: member.ID}, api.AppConnectCreate{App: "linear"})
	if !out.Done || !strings.Contains(out.Message, "turned off") {
		t.Fatalf("connect disabled app: %+v", out)
	}
	unknown, _ := s.createAppRequest(t.Context(), store.SandboxRecord{ID: "sb", UserID: member.ID}, api.AppConnectCreate{App: "nonexistent-thing"})
	if !unknown.Done || !strings.Contains(unknown.Message, "Notion (notion)") {
		t.Fatalf("unknown app: %+v", unknown)
	}
}

func TestMembersOnlySeeAppsTheyCanConnect(t *testing.T) {
	s := newTestServer(t)
	turnBuiltinAppsOn(t, s)
	admin := addUser(t, s, "admin", true)
	member := addUser(t, s, "member", false)
	listFor := func(u api.User) api.AppsList {
		rec := httptest.NewRecorder()
		s.handleListApps(rec, withUser(httptest.NewRequest(http.MethodGet, "/api/v1/apps", nil), u))
		var out api.AppsList
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	has := func(list api.AppsList, id string) bool {
		return slices.ContainsFunc(list.Apps, func(a api.App) bool { return a.ID == id })
	}
	if has(listFor(member), "hubspot") {
		t.Fatal("members see HubSpot before an admin set it up")
	}
	if !has(listFor(member), "linear") {
		t.Fatal("members no longer see Linear")
	}
	if !slices.Contains(appIDs(t, s, s.handleAdminListApps, admin), "hubspot") {
		t.Fatal("admins no longer see HubSpot waiting for setup")
	}
	id := "flow-client"
	body, _ := json.Marshal(api.AppSettingsRequest{ClientID: &id})
	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/apps/hubspot", strings.NewReader(string(body)))
	req.SetPathValue("app", "hubspot")
	rec := httptest.NewRecorder()
	s.handleAdminSetApp(rec, withUser(req, admin))
	if rec.Code != http.StatusOK {
		t.Fatalf("set client: %d %s", rec.Code, rec.Body)
	}
	if !has(listFor(member), "hubspot") {
		t.Fatal("members do not see HubSpot after an admin set it up")
	}
}

func TestMembersKeepAnAppTheyConnectedAfterAnAdminTurnsItOff(t *testing.T) {
	s := newTestServer(t)
	f := newFakeApp(t)
	admin := addUser(t, s, "admin", true)
	member := addUser(t, s, "member", false)
	addFakeApp(t, s, admin, f)
	if cb := signInFake(t, s, member, ""); cb.Code != http.StatusOK {
		t.Fatalf("connect: %d %s", cb.Code, cb.Body)
	}
	off := false
	body, _ := json.Marshal(api.AppSettingsRequest{Enabled: &off})
	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/apps/fake-tracker", strings.NewReader(string(body)))
	req.SetPathValue("app", "fake-tracker")
	rec := httptest.NewRecorder()
	s.handleAdminSetApp(rec, withUser(req, admin))
	if rec.Code != http.StatusOK {
		t.Fatalf("turn off: %d %s", rec.Code, rec.Body)
	}
	list := httptest.NewRecorder()
	s.handleListApps(list, withUser(httptest.NewRequest(http.MethodGet, "/api/v1/apps", nil), member))
	var out api.AppsList
	if err := json.Unmarshal(list.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(out.Apps, func(a api.App) bool { return a.ID == "fake-tracker" })
	if i < 0 || out.Apps[i].Enabled || len(out.Apps[i].Connections) != 1 {
		t.Fatalf("a member cannot see, and so cannot disconnect, an app turned off after they connected it: %+v", out.Apps)
	}
	if tools := s.appTools(t.Context(), member.ID); len(tools.Tools) != 0 {
		t.Fatalf("a turned-off app still gives Claude tools: %+v", tools.Tools)
	}
}

func TestExposedToolNamesFitClaudeLimits(t *testing.T) {
	long := exposedToolName("very-long-app-name", "", strings.Repeat("do_something_", 8))
	if len("mcp__apps__"+long) > 64 {
		t.Fatalf("%q is too long", long)
	}
	if got := exposedToolName("linear", "work", "create issue!"); got != "linear_work_create_issue_" {
		t.Fatalf("account tool name: %q", got)
	}
	if a, b := exposedToolName("very-long-app-name", "", strings.Repeat("x", 80)), exposedToolName("very-long-app-name", "two", strings.Repeat("x", 80)); a == b || len(b) > appToolNameLimit {
		t.Fatalf("long names for two accounts: %q %q", a, b)
	}
	if exposedToolName("linear", "", "create issue!") != "linear_create_issue_" {
		t.Fatalf("got %q", exposedToolName("linear", "", "create issue!"))
	}
}

func TestAppAuthorizeRequestsChallengedScopesAndOfflineAccess(t *testing.T) {
	s := newTestServer(t)
	f := newFakeApp(t)
	f.challengeScope = "mcp operator"
	f.resourceScopes = []string{"mcp", "operator", "admin"}
	f.serverScopes = []string{"openid", "mcp", "operator", "admin", "offline_access"}
	admin := addUser(t, s, "admin", true)
	addFakeApp(t, s, admin, f)
	q := authorizeFakeURL(t, s, admin, "")
	if got := q.Get("scope"); got != "mcp operator offline_access" {
		t.Fatalf("scope %q, want the challenged scopes plus offline_access", got)
	}
	f.mu.Lock()
	registered := f.registeredScope
	f.mu.Unlock()
	if registered != "mcp operator offline_access" {
		t.Fatalf("registered with scope %q", registered)
	}
}

func TestAppAuthorizeFallsBackToResourceScopes(t *testing.T) {
	s := newTestServer(t)
	f := newFakeApp(t)
	f.resourceScopes = []string{"read", "write"}
	f.serverScopes = []string{"read", "write"}
	admin := addUser(t, s, "admin", true)
	addFakeApp(t, s, admin, f)
	if got := authorizeFakeURL(t, s, admin, "").Get("scope"); got != "read write" {
		t.Fatalf("scope %q", got)
	}
}

func TestAppAuthorizeOmitsScopeWhenNoneAdvertised(t *testing.T) {
	s := newTestServer(t)
	f := newFakeApp(t)
	f.serverScopes = []string{"openid", "profile"}
	admin := addUser(t, s, "admin", true)
	addFakeApp(t, s, admin, f)
	if q := authorizeFakeURL(t, s, admin, ""); q.Has("scope") {
		t.Fatalf("scope %q sent although the resource advertises none", q.Get("scope"))
	}
}

func TestAppRefusedRegistrationNeedsAnAdmin(t *testing.T) {
	s := newTestServer(t)
	f := newFakeApp(t)
	f.registerStatus = http.StatusForbidden
	admin := addUser(t, s, "admin", true)
	member := addUser(t, s, "member", false)
	addFakeApp(t, s, admin, f)
	sandbox := store.SandboxRecord{ID: "sbtest", Name: "box", UserID: member.ID}
	created, err := s.createAppRequest(t.Context(), sandbox, api.AppConnectCreate{App: "fake-tracker"})
	if err != nil || created.Request == nil {
		t.Fatalf("create request: %+v %v", created, err)
	}
	want := "Fake Tracker does not let new apps register automatically. An admin can add a client ID and secret in Admin → Apps."
	rec := authorizeFake(t, s, member, created.Request.ID)
	body := rec.Body.String()
	if rec.Code != http.StatusConflict || !strings.Contains(body, html.EscapeString(want)) || strings.Contains(body, "Forbidden") || !strings.Contains(body, "Go back to ent") {
		t.Fatalf("authorize: %d %s", rec.Code, body)
	}
	a := mustResolve(t, s, "fake-tracker")
	if a.needsAdmin() != want || !s.appView(a, nil).Auth.NeedsClient {
		t.Fatalf("app does not ask for an admin client: %q", a.needsAdmin())
	}
	again := authorizeFake(t, s, member, "")
	if again.Code != http.StatusConflict || f.registers.Load() != 1 {
		t.Fatalf("second authorize: %d, registered %d times", again.Code, f.registers.Load())
	}
	retry, _ := s.createAppRequest(t.Context(), sandbox, api.AppConnectCreate{App: "fake-tracker"})
	if !retry.Done || retry.Message != want {
		t.Fatalf("connect after refusal: %+v", retry)
	}
}

func TestAppCallbackErrorPagesLinkBack(t *testing.T) {
	s := newTestServer(t)
	f := newFakeApp(t)
	admin := addUser(t, s, "admin", true)
	addFakeApp(t, s, admin, f)
	q := authorizeFakeURL(t, s, admin, "")
	cb := httptest.NewRecorder()
	s.handleAppCallback(cb, httptest.NewRequest(http.MethodGet, "/api/v1/apps/callback?error=access_denied&state="+url.QueryEscape(q.Get("state")), nil))
	if cb.Code != http.StatusBadRequest || !strings.Contains(cb.Body.String(), `<a href="/settings/apps">Go back to ent</a>`) || !strings.Contains(cb.Body.String(), "was cancelled or refused") || strings.Contains(cb.Body.String(), "access_denied") {
		t.Fatalf("callback: %d %s", cb.Code, cb.Body)
	}
	started := time.Now()
	reloaded := httptest.NewRecorder()
	s.handleAppCallback(reloaded, httptest.NewRequest(http.MethodGet, "/api/v1/apps/callback?error=access_denied&state="+url.QueryEscape(q.Get("state")), nil))
	if time.Since(started) > time.Second || !strings.Contains(reloaded.Body.String(), "was cancelled or refused") {
		t.Fatalf("reloaded refusal after %v: %s", time.Since(started), reloaded.Body)
	}
	missing := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/apps/nope/authorize", nil)
	req.SetPathValue("app", "nope")
	s.handleAuthorizeApp(missing, withUser(req, admin))
	if !strings.Contains(missing.Body.String(), "Go back to ent") {
		t.Fatalf("unknown app page has no link: %s", missing.Body)
	}
}

func TestAppInsufficientScopeAsksToReconnectWithMoreScopes(t *testing.T) {
	s := newTestServer(t)
	f := newFakeApp(t)
	f.challengeScope = "mcp.read"
	admin := addUser(t, s, "admin", true)
	addFakeApp(t, s, admin, f)
	if cb := signInFake(t, s, admin, ""); cb.Code != http.StatusOK {
		t.Fatalf("callback: %d %s", cb.Code, cb.Body)
	}
	if _, err := s.remoteTools(t.Context(), admin.ID, mustResolve(t, s, "fake-tracker"), ""); err != nil {
		t.Fatalf("tools: %v", err)
	}
	f.mu.Lock()
	f.insufficient = "mcp.write"
	f.mu.Unlock()
	res := s.callAppTool(t.Context(), admin.ID, api.AppToolCall{Name: "faketracker_echo", Arguments: json.RawMessage(`{"text":"hi"}`)})
	if !res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "needs to be connected again") {
		t.Fatalf("call with too little scope: %+v", res.Content[0])
	}
	conn, _ := s.connection(t.Context(), admin.ID, "fake-tracker", "")
	if conn.Status != api.AppNeedsReauth || !strings.Contains(conn.Error, "mcp.write") {
		t.Fatalf("connection: %+v", conn)
	}
	if got := authorizeFakeURL(t, s, admin, "").Get("scope"); got != "mcp.read mcp.write" {
		t.Fatalf("reconnect scope %q, want the old and the challenged scope", got)
	}
}

func mustResolve(t *testing.T, s *Server, id string) resolvedApp {
	t.Helper()
	a, ok := s.resolvedApp(t.Context(), id)
	if !ok {
		t.Fatalf("app %s not found", id)
	}
	return a
}

func TestAppCallbackLoadedTwiceShowsTheConnection(t *testing.T) {
	s := newTestServer(t)
	f := newFakeApp(t)
	admin := addUser(t, s, "admin", true)
	addFakeApp(t, s, admin, f)
	q := authorizeFakeURL(t, s, admin, "")
	target := "/api/v1/apps/callback?code=good-code&state=" + url.QueryEscape(q.Get("state"))
	first := httptest.NewRecorder()
	s.handleAppCallback(first, httptest.NewRequest(http.MethodGet, target, nil))
	if first.Code != http.StatusOK {
		t.Fatalf("first callback: %d %s", first.Code, first.Body)
	}
	again := httptest.NewRecorder()
	s.handleAppCallback(again, httptest.NewRequest(http.MethodGet, target, nil))
	if again.Code != http.StatusOK || !strings.Contains(again.Body.String(), "is connected") {
		t.Fatalf("repeated callback: %d %s", again.Code, again.Body)
	}
	unknown := httptest.NewRecorder()
	s.handleAppCallback(unknown, httptest.NewRequest(http.MethodGet, "/api/v1/apps/callback?code=good-code&state=nope", nil))
	if unknown.Code != http.StatusBadRequest || !strings.Contains(unknown.Body.String(), "expired") {
		t.Fatalf("unknown state: %d %s", unknown.Code, unknown.Body)
	}
}

func TestAdminSetsUpUnknownAppFromTheChatCard(t *testing.T) {
	s := newTestServer(t)
	f := newFakeApp(t)
	admin := addUser(t, s, "admin", true)
	sandbox := store.SandboxRecord{ID: "sbtest", Name: "box", UserID: admin.ID}

	created, err := s.createAppRequest(t.Context(), sandbox, api.AppConnectCreate{App: "Fake Tracker", ToolUseID: "toolu_new"})
	if err != nil || created.Done || created.Request == nil {
		t.Fatalf("unknown app for an admin: %+v %v", created, err)
	}
	if created.Request.AuthKind != customAppAuthKind || created.Request.AppID != "" || created.Request.AppName != "Fake Tracker" {
		t.Fatalf("request = %+v", created.Request)
	}

	body := fmt.Sprintf(`{"name":"Fake Tracker","mcpUrl":%q,"authKind":"oauth","requestId":%q}`, f.URL+"/mcp", created.Request.ID)
	rec := httptest.NewRecorder()
	s.handleAdminAddApp(rec, withUser(httptest.NewRequest(http.MethodPost, "/api/v1/admin/apps", strings.NewReader(body)), admin))
	if rec.Code != http.StatusOK {
		t.Fatalf("add app: %d %s", rec.Code, rec.Body)
	}
	got, _ := s.appRequest(created.Request.ID)
	if got.AppID != "fake-tracker" || got.AuthKind != "oauth" || got.State != api.AppRequestAsking || !strings.Contains(got.ConnectURL, "/api/v1/apps/fake-tracker/authorize?request=") {
		t.Fatalf("retargeted request = %+v", got)
	}
	cb := signInFake(t, s, admin, created.Request.ID)
	if cb.Code != http.StatusOK {
		t.Fatalf("callback: %d %s", cb.Code, cb.Body)
	}
	if got, _ := s.appRequest(created.Request.ID); got.State != api.AppRequestConnected {
		t.Fatalf("after sign-in: %+v", got)
	}
}

func TestAdminTurnsOnAppFromTheChatCardAndRequestsSurviveRestart(t *testing.T) {
	s := newTestServer(t)
	f := newFakeApp(t)
	admin := addUser(t, s, "admin", true)
	member := addUser(t, s, "member", false)
	addFakeApp(t, s, admin, f)
	off := false
	body, _ := json.Marshal(api.AppSettingsRequest{Enabled: &off})
	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/apps/fake-tracker", strings.NewReader(string(body)))
	req.SetPathValue("app", "fake-tracker")
	s.handleAdminSetApp(httptest.NewRecorder(), withUser(req, admin))

	if out, _ := s.createAppRequest(t.Context(), store.SandboxRecord{ID: "sbm", UserID: member.ID}, api.AppConnectCreate{App: "fake-tracker"}); !out.Done {
		t.Fatalf("a member gets a card for a turned-off app: %+v", out)
	}
	created, _ := s.createAppRequest(t.Context(), store.SandboxRecord{ID: "sba", UserID: admin.ID}, api.AppConnectCreate{App: "fake-tracker"})
	if created.Done || created.Request == nil || !strings.Contains(created.Request.ConnectURL, "/admin/apps?connect=fake-tracker") {
		t.Fatalf("turned-off app for an admin: %+v", created)
	}

	s.apps.mu.Lock()
	s.apps.requests = map[string]*appRequestEntry{}
	s.apps.requestsLoaded = false
	s.apps.mu.Unlock()
	got, ok := s.appRequest(created.Request.ID)
	if !ok || got.AppID != "fake-tracker" || got.State != api.AppRequestAsking {
		t.Fatalf("after a restart: %+v %v", got, ok)
	}
}

func TestAdminCannotAddAnAppOverAnExistingOne(t *testing.T) {
	s := newTestServer(t)
	f := newFakeApp(t)
	admin := addUser(t, s, "admin", true)
	addFakeApp(t, s, admin, f)
	for _, body := range []string{
		fmt.Sprintf(`{"name":"Fake Tracker","mcpUrl":%q,"authKind":"none"}`, "https://other.example.com/mcp"),
		`{"name":"Linear","mcpUrl":"https://other.example.com/mcp","authKind":"none"}`,
	} {
		rec := httptest.NewRecorder()
		s.handleAdminAddApp(rec, withUser(httptest.NewRequest(http.MethodPost, "/api/v1/admin/apps", strings.NewReader(body)), admin))
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "There is already an app called") {
			t.Fatalf("%s: %d %s", body, rec.Code, rec.Body)
		}
	}
	if a, _ := s.resolvedApp(t.Context(), "fake-tracker"); a.def.MCPURL != f.URL+"/mcp" {
		t.Fatalf("existing app was replaced: %s", a.def.MCPURL)
	}
	for body, want := range map[string]string{
		`{"name":"!!","mcpUrl":"https://x.example.com/mcp"}`:    "Give the app a name with at least two letters or digits.",
		`{"name":"Plain","mcpUrl":"http://x.example.com/mcp"}`:  "The MCP URL of Plain must be an https:// address.",
		`{"name":"Slack","mcpUrl":"https://x.example.com/mcp"}`: "set it up on the Slack card",
	} {
		rec := httptest.NewRecorder()
		s.handleAdminAddApp(rec, withUser(httptest.NewRequest(http.MethodPost, "/api/v1/admin/apps", strings.NewReader(body)), admin))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("%s: %d %s", body, rec.Code, rec.Body)
		}
	}
}

func TestAppSignInServerOutageKeepsTheConnection(t *testing.T) {
	s := newTestServer(t)
	f := newFakeApp(t)
	admin := addUser(t, s, "admin", true)
	addFakeApp(t, s, admin, f)
	if cb := signInFake(t, s, admin, ""); cb.Code != http.StatusOK {
		t.Fatalf("callback: %d %s", cb.Code, cb.Body)
	}
	f.revokeAll()
	f.mu.Lock()
	f.tokenDown = true
	f.mu.Unlock()
	a, _ := s.resolvedApp(t.Context(), "fake-tracker")
	_, err := s.appCredential(t.Context(), admin.ID, a, "", true)
	if err == nil || errors.Is(err, errNeedsReconnect) || !strings.Contains(err.Error(), "You are still signed in") {
		t.Fatalf("refresh during an outage: %v", err)
	}
	if conn, _ := s.connection(t.Context(), admin.ID, "fake-tracker", ""); conn.Status != api.AppConnected {
		t.Fatalf("connection after an outage: %+v", conn)
	}
	f.mu.Lock()
	f.tokenDown = false
	f.mu.Unlock()
	if _, err := s.appCredential(t.Context(), admin.ID, a, "", true); err != nil {
		t.Fatalf("refresh after the outage: %v", err)
	}
}

func TestRevokedAppSignInSaysToSignInAgainInPlainWords(t *testing.T) {
	s := newTestServer(t)
	f := newFakeApp(t)
	admin := addUser(t, s, "admin", true)
	addFakeApp(t, s, admin, f)
	if cb := signInFake(t, s, admin, ""); cb.Code != http.StatusOK {
		t.Fatalf("callback: %d %s", cb.Code, cb.Body)
	}
	f.revokeAll()
	f.mu.Lock()
	f.refuseRefresh = true
	f.mu.Unlock()
	a, _ := s.resolvedApp(t.Context(), "fake-tracker")
	if _, err := s.appCredential(t.Context(), admin.ID, a, "", true); err == nil {
		t.Fatal("refresh with a revoked token worked")
	}
	conn, _ := s.connection(t.Context(), admin.ID, "fake-tracker", "")
	if conn.Status != api.AppNeedsReauth || conn.Error != "Fake Tracker signed you out, or the sign-in expired. Sign in again to keep using it." {
		t.Fatalf("connection: %+v", conn)
	}
}

func TestToolListingProblemNamesTheReasonOnly(t *testing.T) {
	got := toolListingProblem("Tracker", errors.New(`calling "initialize": sending "initialize": Forbidden`))
	if got != "Connected, but Tracker did not list its tools (Forbidden). Disconnect and connect it again, or ask an admin to check the app." {
		t.Fatal(got)
	}
}

func TestUnreachableSignInNamesTheHostAndReasonOnly(t *testing.T) {
	err := errors.New(`could not find how to sign in to https://mcp.example.invalid/mcp: Get "https://mcp.example.invalid/.well-known/openid-configuration": dial tcp: lookup mcp.example.invalid on 127.0.0.53:53: no such host`)
	got := signInUnreachable("Tracker", "https://mcp.example.invalid/mcp", err)
	if got != "ent could not reach Tracker's sign-in at mcp.example.invalid (no such host). Try again in a minute. If it keeps failing, ask an admin to check the app's MCP server URL." {
		t.Fatal(got)
	}
}

func TestRemovingACustomAppForgetsEveryonesConnection(t *testing.T) {
	s := newTestServer(t)
	f := newFakeApp(t)
	admin := addUser(t, s, "admin", true)
	addFakeApp(t, s, admin, f)
	if cb := signInFake(t, s, admin, ""); cb.Code != http.StatusOK {
		t.Fatalf("callback: %d %s", cb.Code, cb.Body)
	}
	del := httptest.NewRequest(http.MethodDelete, "/api/v1/admin/apps/fake-tracker", nil)
	del.SetPathValue("app", "fake-tracker")
	rec := httptest.NewRecorder()
	s.handleAdminDeleteApp(rec, withUser(del, admin))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if _, ok := s.connection(t.Context(), admin.ID, "fake-tracker", ""); ok {
		t.Fatal("the connection outlived its app")
	}
	addFakeApp(t, s, admin, f)
	if _, ok := s.connection(t.Context(), admin.ID, "fake-tracker", ""); ok {
		t.Fatal("adding the app again brought the old connection back")
	}
}

func TestUnknownAppAnswerListsOnlyAppsMembersCanConnect(t *testing.T) {
	s := newTestServer(t)
	turnBuiltinAppsOn(t, s)
	member := addUser(t, s, "member", false)
	out, err := s.createAppRequest(t.Context(), store.SandboxRecord{ID: "sb", UserID: member.ID}, api.AppConnectCreate{App: "nonexistent tracker"})
	if err != nil || !out.Done {
		t.Fatalf("%+v %v", out, err)
	}
	if strings.Contains(out.Message, "HubSpot") || !strings.Contains(out.Message, "Linear (linear)") {
		t.Fatal(out.Message)
	}
	err = s.changeOrgApps(t.Context(), func(o *orgApps) error {
		o.Settings = map[string]orgAppSetting{}
		for _, d := range apps.Builtin {
			o.Settings[d.ID] = orgAppSetting{Disabled: true}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	out, _ = s.createAppRequest(t.Context(), store.SandboxRecord{ID: "sb", UserID: member.ID}, api.AppConnectCreate{App: "nonexistent tracker"})
	if !strings.Contains(out.Message, "This ent server offers no apps yet.") {
		t.Fatal(out.Message)
	}
}

func TestRevokedAppToolCallAsksToConnectAgainWithoutTransportNoise(t *testing.T) {
	s := newTestServer(t)
	f := newFakeApp(t)
	admin := addUser(t, s, "admin", true)
	addFakeApp(t, s, admin, f)
	if cb := signInFake(t, s, admin, ""); cb.Code != http.StatusOK {
		t.Fatalf("callback: %d %s", cb.Code, cb.Body)
	}
	f.revokeAll()
	f.mu.Lock()
	f.refuseRefresh = true
	f.mu.Unlock()
	s.dropRemote(admin.ID, "fake-tracker", "")
	res := s.callAppTool(t.Context(), admin.ID, api.AppToolCall{Name: "faketracker_echo", Arguments: json.RawMessage(`{"text":"x"}`)})
	text := res.Content[0].(*mcp.TextContent).Text
	if !res.IsError || text != `Fake Tracker needs to be connected again. Call connect_app with app "fake-tracker", then try again.` {
		t.Fatal(text)
	}
}

func turnBuiltinAppsOn(t *testing.T, s *Server) {
	t.Helper()
	if err := s.changeOrgApps(t.Context(), func(o *orgApps) error {
		o.BuiltinOff = false
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func appIDs(t *testing.T, s *Server, handler http.HandlerFunc, u api.User) []string {
	t.Helper()
	rec := httptest.NewRecorder()
	handler(rec, withUser(httptest.NewRequest(http.MethodGet, "/api/v1/apps", nil), u))
	var out api.AppsList
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var ids []string
	for _, a := range out.Apps {
		ids = append(ids, a.ID)
	}
	return ids
}

func TestFreshInstallStartsWithBuiltinAppsOff(t *testing.T) {
	s := newTestServer(t)
	admin := addUser(t, s, "admin", true)
	if ids := appIDs(t, s, s.handleListApps, admin); len(ids) != 0 {
		t.Fatalf("a fresh install offers apps nobody turned on: %v", ids)
	}
	all := appIDs(t, s, s.handleAdminListApps, admin)
	if !slices.Contains(all, "linear") {
		t.Fatalf("admins do not see the off apps to turn on: %v", all)
	}
	if mustResolve(t, s, "linear").enabled {
		t.Fatal("linear starts on")
	}
	on := true
	body, _ := json.Marshal(api.AppSettingsRequest{Enabled: &on})
	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/apps/linear", strings.NewReader(string(body)))
	req.SetPathValue("app", "linear")
	rec := httptest.NewRecorder()
	s.handleAdminSetApp(rec, withUser(req, admin))
	if rec.Code != http.StatusOK {
		t.Fatalf("turn on: %d %s", rec.Code, rec.Body)
	}
	if ids := appIDs(t, s, s.handleListApps, admin); !slices.Equal(ids, []string{"linear"}) {
		t.Fatalf("after turning linear on: %v", ids)
	}
}

func TestExistingInstallKeepsBuiltinAppsOn(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{BaseURL: "https://ent.example.com", DataDir: dir, Addr: ":0"}
	first, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.store.SetSettingJSON(t.Context(), orgAppsSetting, orgApps{}); err != nil {
		t.Fatal(err)
	}
	addUser(t, first, "admin", true)
	first.Close()
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if !mustResolve(t, s, "linear").enabled {
		t.Fatal("restarting a server with users turned its apps off")
	}
}

func TestSettingsAppsListsOnlyUsableAppsForAdminsToo(t *testing.T) {
	s := newTestServer(t)
	turnBuiltinAppsOn(t, s)
	admin := addUser(t, s, "admin", true)
	member := addUser(t, s, "member", false)
	off := false
	body, _ := json.Marshal(api.AppSettingsRequest{Enabled: &off})
	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/apps/linear", strings.NewReader(string(body)))
	req.SetPathValue("app", "linear")
	s.handleAdminSetApp(httptest.NewRecorder(), withUser(req, admin))
	for _, u := range []api.User{admin, member} {
		ids := appIDs(t, s, s.handleListApps, u)
		if slices.Contains(ids, "linear") || slices.Contains(ids, "hubspot") {
			t.Fatalf("%s sees apps that are off or need setup: %v", u.Login, ids)
		}
	}
	all := appIDs(t, s, s.handleAdminListApps, admin)
	if !slices.Contains(all, "linear") || !slices.Contains(all, "hubspot") {
		t.Fatalf("the admin list misses apps: %v", all)
	}
}

func TestAppCallProblemDuringAnOutageKeepsClaudeFromReconnecting(t *testing.T) {
	hint := `connect_app with app "tracker"`
	tokenDown := errors.New(`calling "initialize": sending "initialize": rejected by transport: Post "https://tracker.example/mcp": Tracker's sign-in server did not answer (Service Unavailable), so ent could not renew the sign-in. You are still signed in; try again in a minute.`)
	if got := appCallProblem("Tracker", "tracker_whoami", hint, tokenDown); got != "Tracker's sign-in server did not answer, so ent could not renew its sign-in. The user is still signed in: try tracker_whoami again in a minute, and do not call connect_app for this." {
		t.Fatal(got)
	}
	mcpDown := errors.New(`calling "initialize": rejected by transport: sending "initialize": Bad Gateway`)
	if got := appCallProblem("Tracker", "list_tickets", hint, mcpDown); got != "Tracker's MCP server is not answering right now (Bad Gateway). The user is still connected: try list_tickets again in a minute, and do not call connect_app for this. If it keeps failing, tell the user Tracker is not answering." {
		t.Fatal(got)
	}
	if got := appCallProblem("Tracker", "list_tickets", hint, errNeedsReconnect); got != `Tracker needs to be connected again. Call connect_app with app "tracker", then try again.` {
		t.Fatal(got)
	}
	toolErr := errors.New(`calling "tools/call": invalid params: missing title`)
	if got := appCallProblem("Tracker", "create_ticket", hint, toolErr); got != `Calling create_ticket on Tracker failed: calling "tools/call": invalid params: missing title` {
		t.Fatal(got)
	}
}

func TestAppCallProblemPassesAToolsOwnNotFoundThrough(t *testing.T) {
	err := fmt.Errorf("calling %q: %w", "tools/call", &jsonrpc.Error{Code: -32602, Message: "ticket not found"})
	if got := appCallProblem("Tracker", "get_ticket", "connect_app", err); !strings.HasPrefix(got, "Calling get_ticket on Tracker failed: ") {
		t.Fatal(got)
	}
}

func TestAddingACustomAppWarnsWhenItsMCPServerDoesNotAnswer(t *testing.T) {
	s := newTestServer(t)
	f := newFakeApp(t)
	admin := addUser(t, s, "admin", true)
	missing := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(missing.Close)
	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close()
	cases := []struct {
		name, url, warning string
	}{
		{"Answering Tracker", f.URL + "/mcp", ""},
		{"Wrong Path", missing.URL + "/nope", "did not answer (404 Not Found)"},
		{"Closed Port", closedURL + "/mcp", "did not answer (connection refused)"},
	}
	for _, c := range cases {
		body := fmt.Sprintf(`{"name":%q,"mcpUrl":%q,"authKind":"oauth"}`, c.name, c.url)
		rec := httptest.NewRecorder()
		s.handleAdminAddApp(rec, withUser(httptest.NewRequest(http.MethodPost, "/api/v1/admin/apps", strings.NewReader(body)), admin))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", c.name, rec.Code, rec.Body)
		}
		var got api.App
		json.Unmarshal(rec.Body.Bytes(), &got)
		if c.warning == "" && got.Warning != "" || !strings.Contains(got.Warning, c.warning) {
			t.Fatalf("%s: warning %q", c.name, got.Warning)
		}
	}
}

func TestASlowMCPServerIsNotCalledUnconnectable(t *testing.T) {
	got := slowMCPServerWarning("mcp.example.com", 6*time.Second)
	if !strings.Contains(got, "did not answer within 6s") || !strings.Contains(got, "people can still connect it") || strings.Contains(got, "nobody can connect it yet") {
		t.Fatal(got)
	}
}

func TestCallingATurnedOffAppSaysAnAdminTurnedItOff(t *testing.T) {
	s := newTestServer(t)
	f := newFakeApp(t)
	admin := addUser(t, s, "admin", true)
	addFakeApp(t, s, admin, f)
	if cb := signInFake(t, s, admin, ""); cb.Code != http.StatusOK {
		t.Fatalf("callback: %d %s", cb.Code, cb.Body)
	}
	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/apps/fake-tracker", strings.NewReader(`{"enabled":false}`))
	req.SetPathValue("app", "fake-tracker")
	rec := httptest.NewRecorder()
	s.handleAdminSetApp(rec, withUser(req, admin))
	if rec.Code != http.StatusOK {
		t.Fatalf("turn off: %d %s", rec.Code, rec.Body)
	}
	res := s.callAppTool(t.Context(), admin.ID, api.AppToolCall{Name: "faketracker_echo", Arguments: json.RawMessage(`{"text":"hi"}`)})
	text := res.Content[0].(*mcp.TextContent).Text
	if !res.IsError || !strings.HasPrefix(text, "Fake Tracker was turned off by an admin") {
		t.Fatal(text)
	}
	res = s.callAppTool(t.Context(), admin.ID, api.AppToolCall{Name: "nothing_here"})
	if text := res.Content[0].(*mcp.TextContent).Text; !strings.HasPrefix(text, "No connected app has a tool called nothing_here") {
		t.Fatal(text)
	}
}

func TestRefusedSignInNamesTheAppAndTheAccountApart(t *testing.T) {
	msg, problem := callbackRefusal("Tracker", "work", "access_denied", "")
	if msg != "The sign-in on Tracker's page was cancelled or refused, so ent did not connect the work account." || problem != "" {
		t.Fatalf("work account refusal: %q %q", msg, problem)
	}
	if msg, _ := callbackRefusal("Tracker", "", "access_denied", ""); msg != "The sign-in on Tracker's page was cancelled or refused, so ent did not connect it." {
		t.Fatalf("default account refusal: %q", msg)
	}
	if msg, problem := callbackRefusal("Tracker", "work", "server_error", ""); msg != "Tracker (work) answered server_error." || problem != msg {
		t.Fatalf("other refusal: %q %q", msg, problem)
	}
}
