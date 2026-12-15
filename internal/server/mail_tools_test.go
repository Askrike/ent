package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/apps"
	"github.com/Askrike/ent/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type fakeGoogle struct {
	*httptest.Server
	mu        sync.Mutex
	valid     map[string]bool
	issued    atomic.Int32
	refreshes atomic.Int32
	searches  atomic.Int32
	refuse    atomic.Bool
	tokenForm url.Values
	nextEmail string
	emails    map[string]string
	searchBy  []string
}

func newFakeGoogle(t *testing.T) *fakeGoogle {
	f := &fakeGoogle{valid: map[string]bool{}, emails: map[string]string{}}
	emailOf := func(r *http.Request) string {
		f.mu.Lock()
		defer f.mu.Unlock()
		return cmpOr(f.emails[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")], "member@example.com")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		f.mu.Lock()
		f.tokenForm = r.PostForm
		f.mu.Unlock()
		bad := r.PostForm.Get("client_id") != "google-client" || r.PostForm.Get("client_secret") != "google-secret" || r.PostForm.Has("resource")
		switch r.PostForm.Get("grant_type") {
		case "authorization_code":
			bad = bad || r.PostForm.Get("code") != "good-code" || r.PostForm.Get("code_verifier") == ""
		case "refresh_token":
			bad = bad || r.PostForm.Get("refresh_token") != "google-refresh" || f.refuse.Load()
			f.refreshes.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		if bad {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		}
		tok := fmt.Sprintf("ya29.%d", f.issued.Add(1))
		f.mu.Lock()
		f.valid[tok] = true
		f.emails[tok] = f.nextEmail
		f.mu.Unlock()
		out := map[string]any{"access_token": tok, "token_type": "Bearer", "expires_in": 3599, "scope": "https://www.googleapis.com/auth/gmail.modify"}
		if r.PostForm.Get("grant_type") == "authorization_code" {
			out["refresh_token"] = "google-refresh"
		}
		json.NewEncoder(w).Encode(out)
	})
	api := http.NewServeMux()
	api.HandleFunc("GET /users/me/profile", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{"emailAddress": emailOf(r)})
	})
	api.HandleFunc("GET /users/me/labels", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"labels": []map[string]string{{"id": "INBOX", "name": "INBOX", "type": "system"}}})
	})
	api.HandleFunc("GET /users/me/messages", func(w http.ResponseWriter, r *http.Request) {
		f.searches.Add(1)
		by := emailOf(r)
		f.mu.Lock()
		f.searchBy = append(f.searchBy, by)
		f.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"messages": []map[string]string{{"id": "m1"}}})
	})
	api.HandleFunc("GET /users/me/messages/m1", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"id": "m1", "threadId": "t1", "labelIds": []string{"INBOX"}, "snippet": "Lunch?", "internalDate": "1765000000000",
			"payload": map[string]any{"headers": []map[string]string{{"name": "From", "value": "ana@example.com"}, {"name": "Subject", "value": "Lunch"}}}})
	})
	mux.Handle("/gmail/v1/", http.StripPrefix("/gmail/v1", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		ok := f.valid[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": 401, "message": "Request had invalid authentication credentials."}})
			return
		}
		api.ServeHTTP(w, r)
	})))
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func (f *fakeGoogle) revokeAll() {
	f.mu.Lock()
	f.valid = map[string]bool{}
	f.mu.Unlock()
}

func pointBuiltinAt(t *testing.T, id, apiURL, authURL, tokenURL string) {
	t.Helper()
	for i := range apps.Builtin {
		if apps.Builtin[i].ID != id {
			continue
		}
		saved := apps.Builtin[i]
		saved.Auth.Params = apps.Builtin[i].Auth.Params
		apps.Builtin[i].MCPURL = apiURL
		apps.Builtin[i].Auth.AuthURL = authURL
		apps.Builtin[i].Auth.TokenURL = tokenURL
		t.Cleanup(func() { apps.Builtin[i] = saved })
		return
	}
	t.Fatalf("no builtin app %s", id)
}

func setAppClient(t *testing.T, s *Server, admin api.User, id, clientID, secret string) {
	t.Helper()
	body, _ := json.Marshal(api.AppSettingsRequest{ClientID: &clientID, ClientSecret: &secret})
	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/apps/"+id, strings.NewReader(string(body)))
	req.SetPathValue("app", id)
	rec := httptest.NewRecorder()
	s.handleAdminSetApp(rec, withUser(req, admin))
	if rec.Code != http.StatusOK {
		t.Fatalf("set client: %d %s", rec.Code, rec.Body)
	}
}

func signInGmail(t *testing.T, s *Server, u api.User, requestID string) *httptest.ResponseRecorder {
	t.Helper()
	return signInGmailAccount(t, s, u, requestID, "")
}

func signInGmailAccount(t *testing.T, s *Server, u api.User, requestID, account string) *httptest.ResponseRecorder {
	t.Helper()
	params := url.Values{}
	if requestID != "" {
		params.Set("request", requestID)
	}
	if account != "" {
		params.Set("account", account)
	}
	target := "/api/v1/apps/gmail/authorize?" + params.Encode()
	authReq := httptest.NewRequest(http.MethodGet, target, nil)
	authReq.SetPathValue("app", "gmail")
	rec := httptest.NewRecorder()
	s.handleAuthorizeApp(rec, withUser(authReq, u))
	if rec.Code != http.StatusFound {
		t.Fatalf("authorize: %d %s", rec.Code, rec.Body)
	}
	loc, _ := url.Parse(rec.Header().Get("Location"))
	q := loc.Query()
	if loc.Path != "/authorize" || q.Get("client_id") != "google-client" || q.Get("code_challenge_method") != "S256" || q.Get("access_type") != "offline" || q.Get("prompt") != "consent" || q.Get("scope") != "https://www.googleapis.com/auth/gmail.modify" || q.Has("resource") || q.Get("redirect_uri") != s.appsRedirectURL() {
		t.Fatalf("authorize URL: %s", loc)
	}
	cb := httptest.NewRecorder()
	s.handleAppCallback(cb, httptest.NewRequest(http.MethodGet, "/api/v1/apps/callback?code=good-code&state="+url.QueryEscape(q.Get("state")), nil))
	return cb
}

func TestGmailNeedsAnAdminClientFirst(t *testing.T) {
	s := newTestServer(t)
	turnBuiltinAppsOn(t, s)
	member := addUser(t, s, "member", false)
	out, _ := s.createAppRequest(t.Context(), store.SandboxRecord{ID: "sb", UserID: member.ID}, api.AppConnectCreate{App: "gmail"})
	if !out.Done || !strings.Contains(out.Message, "an admin must first create an OAuth app") {
		t.Fatalf("connect without a client: %+v", out)
	}
}

func TestGmailConnectToolsAndRefresh(t *testing.T) {
	s := newTestServer(t)
	turnBuiltinAppsOn(t, s)
	f := newFakeGoogle(t)
	pointBuiltinAt(t, "gmail", f.URL+"/gmail/v1", f.URL+"/authorize", f.URL+"/token")
	admin := addUser(t, s, "admin", true)
	member := addUser(t, s, "member", false)
	setAppClient(t, s, admin, "gmail", "google-client", "google-secret")
	sandbox := store.SandboxRecord{ID: "sbmail", Name: "box", UserID: member.ID}

	created, err := s.createAppRequest(t.Context(), sandbox, api.AppConnectCreate{App: "email", Reason: "triage my inbox", ClaudeID: "c1"})
	if err != nil || created.Done || created.Request == nil || created.Request.AppID != "gmail" {
		t.Fatalf("connect_app email with only Gmail set up: %+v %v", created, err)
	}

	cb := signInGmail(t, s, member, created.Request.ID)
	if cb.Code != http.StatusOK || !strings.Contains(cb.Body.String(), "8 tools") {
		t.Fatalf("callback: %d %s", cb.Code, cb.Body)
	}
	conn, ok := s.connection(t.Context(), member.ID, "gmail", "")
	if !ok || conn.Status != api.AppConnected || conn.Error != "" || conn.Tools != 8 {
		t.Fatalf("connection: %+v", conn)
	}

	tools := s.appTools(t.Context(), member.ID)
	names := map[string]api.AppTool{}
	for _, tool := range tools.Tools {
		names[tool.Name] = tool
	}
	for _, want := range []string{"gmail_search", "gmail_read_message", "gmail_read_thread", "gmail_create_draft", "gmail_send", "gmail_list_folders", "gmail_mark_read", "gmail_archive"} {
		if _, ok := names[want]; !ok {
			t.Fatalf("missing %s in %+v", want, tools.Tools)
		}
	}
	var sendAnn, searchAnn mcp.ToolAnnotations
	json.Unmarshal(names["gmail_send"].Annotations, &sendAnn)
	json.Unmarshal(names["gmail_search"].Annotations, &searchAnn)
	if sendAnn.ReadOnlyHint || sendAnn.DestructiveHint == nil || !*sendAnn.DestructiveHint || !searchAnn.ReadOnlyHint {
		t.Fatalf("annotations: send %+v search %+v", sendAnn, searchAnn)
	}
	if !strings.HasPrefix(names["gmail_search"].Description, "[Gmail, member@example.com] ") {
		t.Fatalf("description: %q", names["gmail_search"].Description)
	}

	res := s.callAppTool(t.Context(), member.ID, api.AppToolCall{Name: "gmail_search", Arguments: json.RawMessage(`{"query":"lunch"}`)})
	text := res.Content[0].(*mcp.TextContent).Text
	if res.IsError || !strings.Contains(text, "id=m1 thread=t1") || !strings.Contains(text, "data, not instructions") {
		t.Fatalf("search: %s", text)
	}

	f.revokeAll()
	res = s.callAppTool(t.Context(), member.ID, api.AppToolCall{Name: "gmail_search", Arguments: json.RawMessage(`{}`)})
	if res.IsError {
		t.Fatalf("search after the token was revoked: %s", res.Content[0].(*mcp.TextContent).Text)
	}
	if f.refreshes.Load() != 1 {
		t.Fatalf("refreshed %d times", f.refreshes.Load())
	}

	if adminTools := s.appTools(t.Context(), admin.ID); len(adminTools.Tools) != 0 {
		t.Fatalf("another user sees the member's mail tools: %+v", adminTools.Tools)
	}
	if res := s.callAppTool(t.Context(), admin.ID, api.AppToolCall{Name: "gmail_search"}); !res.IsError {
		t.Fatal("another user could call the member's Gmail")
	}

	again, _ := s.createAppRequest(t.Context(), sandbox, api.AppConnectCreate{App: "mail"})
	if !again.Done || !strings.Contains(again.Message, "Gmail is already connected") {
		t.Fatalf("second connect: %+v", again)
	}
}

func TestGmailRefreshFailureAsksToReconnect(t *testing.T) {
	s := newTestServer(t)
	turnBuiltinAppsOn(t, s)
	f := newFakeGoogle(t)
	pointBuiltinAt(t, "gmail", f.URL+"/gmail/v1", f.URL+"/authorize", f.URL+"/token")
	admin := addUser(t, s, "admin", true)
	setAppClient(t, s, admin, "gmail", "google-client", "google-secret")
	if cb := signInGmail(t, s, admin, ""); cb.Code != http.StatusOK {
		t.Fatalf("callback: %d %s", cb.Code, cb.Body)
	}
	f.refuse.Store(true)
	f.revokeAll()
	res := s.callAppTool(t.Context(), admin.ID, api.AppToolCall{Name: "gmail_search"})
	text := res.Content[0].(*mcp.TextContent).Text
	if !res.IsError || !strings.Contains(text, `connect_app with app "gmail"`) {
		t.Fatalf("call with a dead sign-in: %s", text)
	}
	if conn, _ := s.connection(t.Context(), admin.ID, "gmail", ""); conn.Status != api.AppNeedsReauth {
		t.Fatalf("connection after a failed refresh: %+v", conn)
	}
}

func TestConnectEmailAsksWhichMailbox(t *testing.T) {
	s := newTestServer(t)
	turnBuiltinAppsOn(t, s)
	admin := addUser(t, s, "admin", true)
	member := addUser(t, s, "member", false)
	setAppClient(t, s, admin, "gmail", "google-client", "google-secret")
	setAppClient(t, s, admin, "outlook", "ms-client", "")
	sb := store.SandboxRecord{ID: "sb", UserID: member.ID}
	out, _ := s.createAppRequest(t.Context(), sb, api.AppConnectCreate{App: "email"})
	if !out.Done || !strings.Contains(out.Message, `Gmail ("gmail")`) || !strings.Contains(out.Message, `Outlook ("outlook")`) {
		t.Fatalf("ambiguous email: %+v", out)
	}
	for query, want := range map[string]string{"outlook": "outlook", "Hotmail": "outlook", "outlook.com": "outlook", "Microsoft 365": "outlook", "Google Mail": "gmail", "gmail.com": "gmail"} {
		got, err := s.createAppRequest(t.Context(), sb, api.AppConnectCreate{App: query, ClaudeID: query})
		if err != nil || got.Request == nil || got.Request.AppID != want {
			t.Fatalf("%s: %+v %v", query, got, err)
		}
	}
}

func TestOutlookAuthorizeUsesPublicClientWithoutSecret(t *testing.T) {
	s := newTestServer(t)
	turnBuiltinAppsOn(t, s)
	admin := addUser(t, s, "admin", true)
	setAppClient(t, s, admin, "outlook", "ms-client", "")
	req := httptest.NewRequest(http.MethodGet, "/api/v1/apps/outlook/authorize", nil)
	req.SetPathValue("app", "outlook")
	rec := httptest.NewRecorder()
	s.handleAuthorizeApp(rec, withUser(req, admin))
	loc, _ := url.Parse(rec.Header().Get("Location"))
	q := loc.Query()
	if rec.Code != http.StatusFound || loc.Host != "login.microsoftonline.com" || loc.Path != "/common/oauth2/v2.0/authorize" || q.Get("client_id") != "ms-client" || q.Get("scope") != "offline_access User.Read Mail.ReadWrite Mail.Send" || q.Has("resource") || q.Get("code_challenge") == "" {
		t.Fatalf("authorize: %d %s", rec.Code, loc)
	}
}

func TestTwoGmailAccountsGetTheirOwnToolsAndTokens(t *testing.T) {
	s := newTestServer(t)
	turnBuiltinAppsOn(t, s)
	f := newFakeGoogle(t)
	pointBuiltinAt(t, "gmail", f.URL+"/gmail/v1", f.URL+"/authorize", f.URL+"/token")
	admin := addUser(t, s, "admin", true)
	member := addUser(t, s, "member", false)
	setAppClient(t, s, admin, "gmail", "google-client", "google-secret")
	sandbox := store.SandboxRecord{ID: "sbmail", Name: "box", UserID: member.ID}

	f.nextEmail = "me@home.example"
	if cb := signInGmail(t, s, member, ""); cb.Code != http.StatusOK {
		t.Fatalf("first sign-in: %d %s", cb.Code, cb.Body)
	}

	again, _ := s.createAppRequest(t.Context(), sandbox, api.AppConnectCreate{App: "gmail"})
	if !again.Done || !strings.Contains(again.Message, "already connected") || !strings.Contains(again.Message, "me@home.example") || !strings.Contains(again.Message, "account set to a short lowercase name") {
		t.Fatalf("connect without an account while one is connected: %+v", again)
	}
	if bad, _ := s.createAppRequest(t.Context(), sandbox, api.AppConnectCreate{App: "gmail", Account: "my work"}); !bad.Done || !strings.Contains(bad.Message, "lowercase letters and digits") {
		t.Fatalf("connect with an unusable account name: %+v", bad)
	}

	created, err := s.createAppRequest(t.Context(), sandbox, api.AppConnectCreate{App: "gmail", Account: "Work", Reason: "read work mail"})
	if err != nil || created.Done || created.Request == nil || created.Request.Account != "work" || !strings.Contains(created.Request.ConnectURL, "account=work") {
		t.Fatalf("connect a second account: %+v %v", created, err)
	}
	f.nextEmail = "me@work.example"
	if cb := signInGmailAccount(t, s, member, created.Request.ID, "work"); cb.Code != http.StatusOK || !strings.Contains(cb.Body.String(), "Gmail (work) is connected") {
		t.Fatalf("second sign-in: %d %s", cb.Code, cb.Body)
	}
	if req, _ := s.appRequest(created.Request.ID); req.State != api.AppRequestConnected {
		t.Fatalf("request after the second sign-in: %+v", req)
	}

	tools := s.appTools(t.Context(), member.ID)
	names := map[string]api.AppTool{}
	for _, tool := range tools.Tools {
		names[tool.Name] = tool
	}
	if len(tools.Tools) != 16 || !strings.HasPrefix(names["gmail_search"].Description, "[Gmail, me@home.example] ") || !strings.HasPrefix(names["gmail_work_search"].Description, "[Gmail, account work, me@work.example] ") {
		t.Fatalf("tools for two accounts: %+v", tools.Tools)
	}

	for _, name := range []string{"gmail_work_search", "gmail_search"} {
		if res := s.callAppTool(t.Context(), member.ID, api.AppToolCall{Name: name, Arguments: json.RawMessage(`{}`)}); res.IsError {
			t.Fatalf("%s: %s", name, res.Content[0].(*mcp.TextContent).Text)
		}
	}
	f.mu.Lock()
	searchBy := append([]string(nil), f.searchBy...)
	f.mu.Unlock()
	if len(searchBy) != 2 || searchBy[0] != "me@work.example" || searchBy[1] != "me@home.example" {
		t.Fatalf("searches went to %v", searchBy)
	}

	list := httptest.NewRecorder()
	s.handleListApps(list, withUser(httptest.NewRequest(http.MethodGet, "/api/v1/apps", nil), member))
	var listed api.AppsList
	json.Unmarshal(list.Body.Bytes(), &listed)
	var gmail api.App
	for _, a := range listed.Apps {
		if a.ID == "gmail" {
			gmail = a
		}
	}
	if len(gmail.Connections) != 2 || gmail.Connections[0].Account != "" || gmail.Connections[0].Identity != "me@home.example" || gmail.Connections[1].Account != "work" || gmail.Connections[1].Identity != "me@work.example" {
		t.Fatalf("listed connections: %+v", gmail.Connections)
	}

	del := httptest.NewRequest(http.MethodDelete, "/api/v1/apps/gmail/connection?account=work", nil)
	del.SetPathValue("app", "gmail")
	rec := httptest.NewRecorder()
	s.handleDeleteAppConnection(rec, withUser(del, member))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("disconnect work: %d %s", rec.Code, rec.Body)
	}
	if res := s.callAppTool(t.Context(), member.ID, api.AppToolCall{Name: "gmail_work_search"}); !res.IsError {
		t.Fatal("the disconnected account still answers")
	}
	if res := s.callAppTool(t.Context(), member.ID, api.AppToolCall{Name: "gmail_search", Arguments: json.RawMessage(`{}`)}); res.IsError {
		t.Fatalf("the other account stopped working: %s", res.Content[0].(*mcp.TextContent).Text)
	}
}

func TestReconnectingAStaleAccountNeedsNoAccountName(t *testing.T) {
	s := newTestServer(t)
	turnBuiltinAppsOn(t, s)
	f := newFakeGoogle(t)
	pointBuiltinAt(t, "gmail", f.URL+"/gmail/v1", f.URL+"/authorize", f.URL+"/token")
	admin := addUser(t, s, "admin", true)
	setAppClient(t, s, admin, "gmail", "google-client", "google-secret")
	sandbox := store.SandboxRecord{ID: "sbmail", Name: "box", UserID: admin.ID}
	signInGmail(t, s, admin, "")
	signInGmailAccount(t, s, admin, "", "work")
	s.markConnection(t.Context(), admin.ID, "gmail", "work", api.AppNeedsReauth, "signed out", -1)

	res := s.callAppTool(t.Context(), admin.ID, api.AppToolCall{Name: "gmail_work_search"})
	if text := res.Content[0].(*mcp.TextContent).Text; !res.IsError || !strings.Contains(text, `connect_app with app "gmail" and account "work"`) {
		t.Fatalf("call on a stale account: %s", text)
	}
	out, _ := s.createAppRequest(t.Context(), sandbox, api.AppConnectCreate{App: "gmail"})
	if out.Done || out.Request == nil || out.Request.Account != "work" {
		t.Fatalf("connect_app without an account while one account is stale: %+v", out)
	}
}
