package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

func webhookRoutine(t *testing.T, s *Server, body string) (api.Routine, string) {
	t.Helper()
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	addSizedSandbox(t, s, alice.ID, "sbwork", "node", api.SandboxStopped)
	created := callBody(s, "POST", "/api/v1/routines", token, body)
	if created.Code != http.StatusCreated {
		t.Fatalf("create routine: %d %s", created.Code, created.Body)
	}
	r := decode[api.Routine](t, created)
	return r, token
}

func postHook(s *Server, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestSignedWebhookNeedsAGitHubStyleSignature(t *testing.T) {
	s := newTestServer(t)
	r, token := webhookRoutine(t, s, `{"name":"hook","prompt":"look at {{ref}}","action":"start","place":{"kind":"sandbox","sandbox":"sbwork"},"policy":{"overlap":"parallel"},"triggers":[{"kind":"webhook","secret":"it's a secret"}]}`)
	hook := r.Triggers[0]
	if !hook.Signed || hook.Secret != "it's a secret" {
		t.Fatalf("the secret is not shown once on creation: %+v", hook)
	}
	path := strings.TrimPrefix(hook.URL, s.cfg.BaseURL)
	body := `{"ref":"main"}`
	for _, sig := range []string{"", "sha256=00", webhookSignature("wrong secret", []byte(body)), strings.TrimPrefix(webhookSignature("it's a secret", []byte(body)), "sha256=")} {
		if got := postHook(s, path, body, map[string]string{signatureHeader: sig}); got.Code != http.StatusUnauthorized {
			t.Fatalf("signature %q accepted: %d", sig, got.Code)
		}
	}
	if got := postHook(s, path, body, map[string]string{signatureHeader: webhookSignature("it's a secret", []byte(body))}); got.Code != http.StatusAccepted {
		t.Fatalf("a valid signature was refused: %d %s", got.Code, got.Body)
	}

	listed := decode[api.Routine](t, callBody(s, "GET", "/api/v1/routines/"+r.ID, token, ""))
	if !listed.Triggers[0].Signed || listed.Triggers[0].Secret != "" {
		t.Fatalf("the secret is shown again later: %+v", listed.Triggers[0])
	}

	made := decode[api.RoutineTrigger](t, callBody(s, "PUT", "/api/v1/routines/"+r.ID+"/triggers/"+hook.ID+"/signing", token, "{}"))
	if !strings.HasPrefix(made.Secret, generatedSecretPrefix) || len(made.Secret) < 40 {
		t.Fatalf("no random secret was made: %+v", made)
	}
	if got := postHook(s, path, body, map[string]string{signatureHeader: webhookSignature("it's a secret", []byte(body))}); got.Code != http.StatusUnauthorized {
		t.Fatalf("the old secret still works: %d", got.Code)
	}
	if got := callBody(s, "DELETE", "/api/v1/routines/"+r.ID+"/triggers/"+hook.ID+"/signing", token, ""); got.Code != http.StatusOK {
		t.Fatalf("remove signing: %d", got.Code)
	}
	if got := postHook(s, path, `{"ref":"dev"}`, nil); got.Code != http.StatusAccepted {
		t.Fatalf("an unsigned webhook was refused after removing its secret: %d", got.Code)
	}
}

func TestWebhookCallsAreRateLimitedPerTrigger(t *testing.T) {
	s := newTestServer(t)
	s.gates.webhooks = newLimiter(webhookRate(3), 10)
	r, _ := webhookRoutine(t, s, `{"name":"hook","prompt":"go","action":"start","place":{"kind":"sandbox","sandbox":"sbwork"},"policy":{"overlap":"parallel"},"triggers":[{"kind":"webhook"}]}`)
	path := strings.TrimPrefix(r.Triggers[0].URL, s.cfg.BaseURL)
	for i := range 3 {
		if got := postHook(s, path, `{}`, nil); got.Code != http.StatusAccepted {
			t.Fatalf("call %d: %d", i, got.Code)
		}
	}
	got := postHook(s, path, `{}`, nil)
	if got.Code != http.StatusTooManyRequests || got.Header().Get("Retry-After") == "" {
		t.Fatalf("a burst of webhook calls was not limited: %d", got.Code)
	}
}

func TestUnauthenticatedEndpointsAreRateLimited(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()
	hit := func(path, ip, forwarded string) int {
		req := httptest.NewRequest("POST", path, strings.NewReader(`{"password":"guess","code":"x","name":"cli"}`))
		req.RemoteAddr = ip + ":5000"
		if forwarded != "" {
			req.Header.Set("X-Forwarded-For", forwarded)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	for _, path := range []string{"/api/v1/auth/login", "/api/v1/auth/device", "/api/v1/workers/register"} {
		limited := false
		for range 12 {
			if hit(path, "203.0.113.7", "") == http.StatusTooManyRequests {
				limited = true
				break
			}
		}
		if !limited {
			t.Fatalf("%s is not rate limited", path)
		}
		if code := hit(path, "203.0.113.8", ""); code == http.StatusTooManyRequests {
			t.Fatalf("%s limits a different client", path)
		}
		if code := hit(path, "203.0.113.9", "198.51.100.1"); code == http.StatusTooManyRequests {
			t.Fatalf("%s trusted a spoofed X-Forwarded-For from an untrusted peer", path)
		}
	}
}

func TestClientIPTrustsForwardedForOnlyFromProxies(t *testing.T) {
	s := newTestServer(t)
	s.trustedProxies, _ = parseTrustedProxies([]string{"10.0.0.0/8"})
	cases := []struct{ peer, xff, want string }{
		{"203.0.113.7:1", "198.51.100.1", "203.0.113.7"},
		{"127.0.0.1:1", "198.51.100.1", "198.51.100.1"},
		{"10.1.2.3:1", "198.51.100.1, 10.9.9.9", "198.51.100.1"},
		{"10.1.2.3:1", "6.6.6.6, 198.51.100.1", "198.51.100.1"},
		{"[::1]:1", "", "::1"},
		{"10.1.2.3:1", "garbage", "10.1.2.3"},
	}
	for _, c := range cases {
		req := httptest.NewRequest("GET", "/", nil)
		req.RemoteAddr = c.peer
		if c.xff != "" {
			req.Header.Set("X-Forwarded-For", c.xff)
		}
		if got := s.clientIP(req); got != c.want {
			t.Errorf("%s via %q: got %s, want %s", c.peer, c.xff, got, c.want)
		}
	}
}

func TestDeviceCodesAreBoundedAndTheirTokensAreNotStored(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	start := decode[api.DeviceCode](t, callBody(s, "POST", "/api/v1/auth/device", "", `{"name":"CLI on laptop"}`))
	if len(start.UserCode) != 14 || strings.Count(start.UserCode, "-") != 2 || strings.Contains(start.VerifyURL, start.UserCode) {
		t.Fatalf("user code %q, verify URL %q", start.UserCode, start.VerifyURL)
	}
	req := withUser(httptest.NewRequest("GET", "/api/v1/auth/device/info?code="+strings.ToLower(strings.ReplaceAll(start.UserCode, "-", "")), nil), alice)
	info := httptest.NewRecorder()
	s.handleDeviceInfo(info, req)
	if got := decode[api.DeviceInfo](t, info); got.Name != "CLI on laptop" || got.UserCode != start.UserCode {
		t.Fatalf("device info: %+v", got)
	}
	approve := httptest.NewRecorder()
	s.handleDeviceApprove(approve, withUser(httptest.NewRequest("POST", "/", strings.NewReader(`{"userCode":"`+start.UserCode+`"}`)), alice))
	if approve.Code != http.StatusOK {
		t.Fatalf("approve: %d", approve.Code)
	}
	if tokens, _ := s.store.ListAPITokens(t.Context(), alice.ID); len(tokens) != 0 {
		t.Fatalf("a token exists before the CLI polled for it: %+v", tokens)
	}
	poll := decode[api.DevicePoll](t, callBody(s, "POST", "/api/v1/auth/device/poll", "", `{"code":"`+start.Code+`"}`))
	if poll.Status != "approved" || !strings.HasPrefix(poll.Token, "ent_") {
		t.Fatalf("poll: %+v", poll)
	}
	if p, ok := s.tokenPrincipal(t.Context(), poll.Token); !ok || p.user.ID != alice.ID {
		t.Fatal("the polled token does not sign in as the approver")
	}
	if again := decode[api.DevicePoll](t, callBody(s, "POST", "/api/v1/auth/device/poll", "", `{"code":"`+start.Code+`"}`)); again.Status != "expired" || again.Token != "" {
		t.Fatalf("the token was handed out twice: %+v", again)
	}

	ctx := t.Context()
	for i := range store.MaxPendingDeviceCodes {
		if err := s.store.CreateDeviceCode(ctx, hashToken(randomHex(8)), userCode(), "x", time.Minute); err != nil {
			t.Fatalf("code %d: %v", i, err)
		}
	}
	if err := s.store.CreateDeviceCode(ctx, "one-more", userCode(), "x", time.Minute); err != store.ErrTooManyDeviceCodes {
		t.Fatalf("device codes are unbounded: %v", err)
	}
}

func TestUserCodesAreUniform(t *testing.T) {
	seen := map[byte]int{}
	for range 2000 {
		for _, c := range []byte(strings.ReplaceAll(userCode(), "-", "")) {
			seen[c]++
		}
	}
	if len(seen) != len(userCodeAlphabet) {
		t.Fatalf("user codes use %d of %d letters", len(seen), len(userCodeAlphabet))
	}
}

func TestCookieRequestsFromOtherSitesAreRefused(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	cookie := sessionFor(t, s, alice)
	cases := []struct {
		method, site, mode, dest string
		ok                       bool
	}{
		{"GET", "", "", "", true},
		{"GET", "same-origin", "cors", "empty", true},
		{"GET", "same-origin", "websocket", "websocket", true},
		{"GET", "none", "navigate", "document", true},
		{"GET", "cross-site", "navigate", "document", true},
		{"GET", "same-site", "cors", "empty", false},
		{"GET", "same-site", "websocket", "websocket", false},
		{"POST", "same-site", "navigate", "document", false},
		{"GET", "cross-site", "no-cors", "image", false},
		{"GET", "same-site", "navigate", "iframe", false},
	}
	for _, c := range cases {
		req := httptest.NewRequest(c.method, "/api/v1/me", nil)
		req.AddCookie(cookie)
		for k, v := range map[string]string{"Sec-Fetch-Site": c.site, "Sec-Fetch-Mode": c.mode, "Sec-Fetch-Dest": c.dest} {
			if v != "" {
				req.Header.Set(k, v)
			}
		}
		if _, ok := s.authenticate(req); ok != c.ok {
			t.Errorf("%+v: authenticated=%v", c, ok)
		}
	}
	bearer := httptest.NewRequest("POST", "/api/v1/me", nil)
	bearer.Header.Set("Sec-Fetch-Site", "cross-site")
	bearer.Header.Set("Authorization", "Bearer "+userToken(t, s, alice))
	if _, ok := s.authenticate(bearer); !ok {
		t.Error("an API token was refused for a cross-site request")
	}
}

func sourcedTemplate(t *testing.T, s *Server, userID, name, sourceID string) store.TemplateRecord {
	t.Helper()
	ctx := t.Context()
	id := "tp" + randomID(10)
	if err := s.store.CreateTemplate(ctx, store.TemplateRecord{Template: api.Template{ID: id, UserID: userID, Name: name, CreatedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	copyID := "sb" + randomID(10)
	if err := s.store.CreateSandbox(ctx, store.SandboxRecord{Sandbox: api.Sandbox{ID: copyID, Name: templateCopyName(id, 1), NodeID: "node", State: api.SandboxStopped, UserID: userID, CreatedAt: time.Now()}, BackingFor: id}); err != nil {
		t.Fatal(err)
	}
	if err := s.store.BeginTemplateSave(ctx, id, copyID, sourceID, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.CommitTemplateSave(ctx, id, copyID); err != nil {
		t.Fatal(err)
	}
	tpl, err := s.store.Template(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return tpl
}

func TestSandboxTokensOnlyUseTemplatesFromTheirOwnLineage(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	alice := addUser(t, s, "alice", false)
	worker := addSandbox(t, s, alice.ID, "sbworker", "")
	addSandbox(t, s, alice.ID, "sbchild", "sbworker")
	addSandbox(t, s, alice.ID, "sbsecrets", "")
	sourcedTemplate(t, s, alice.ID, "own", "sbworker")
	sourcedTemplate(t, s, alice.ID, "child", "sbchild")
	sourcedTemplate(t, s, alice.ID, "secrets", "sbsecrets")
	token, err := s.sandboxToken(ctx, worker)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]int{"own": http.StatusOK, "child": http.StatusOK, "secrets": http.StatusNotFound} {
		if got := callBody(s, "GET", "/api/v1/templates/"+name, token, ""); got.Code != want {
			t.Errorf("template %s: %d, want %d", name, got.Code, want)
		}
	}
	listed := decode[[]api.Template](t, callBody(s, "GET", "/api/v1/templates", token, ""))
	if len(listed) != 2 {
		t.Fatalf("a sandbox token lists templates outside its lineage: %+v", listed)
	}
	refused := callBody(s, "POST", "/api/v1/sandboxes", token, `{"from":"secrets"}`)
	if refused.Code != http.StatusNotFound {
		t.Fatalf("a sandbox token created a sandbox from another sandbox's template: %d %s", refused.Code, refused.Body)
	}
	if got := callBody(s, "GET", "/api/v1/templates/secrets", userToken(t, s, alice), ""); got.Code != http.StatusOK {
		t.Fatalf("the owner lost a template: %d", got.Code)
	}
}

func TestGitHubManifestStateIsSingleUseAndBoundToTheBrowser(t *testing.T) {
	s := newTestServer(t)
	start := send(s, "POST", "/api/v1/integrations/github/manifest", `{"token":"`+s.setupToken()+`"}`, nil)
	if start.Code != http.StatusOK {
		t.Fatalf("manifest: %d", start.Code)
	}
	var out struct{ Action string }
	json.Unmarshal(start.Body.Bytes(), &out)
	action, _ := url.Parse(out.Action)
	state := action.Query().Get("state")
	var cookie *http.Cookie
	for _, c := range start.Result().Cookies() {
		if c.Name == manifestCookie {
			cookie = c
		}
	}
	if state == "" || cookie == nil || cookie.Value != state || !cookie.HttpOnly {
		t.Fatalf("state %q, cookie %+v", state, cookie)
	}
	callback := func(c *http.Cookie) int {
		req := httptest.NewRequest("GET", "/api/v1/integrations/github/callback?state="+url.QueryEscape(state), nil)
		if c != nil {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	if code := callback(nil); code != http.StatusBadRequest {
		t.Fatalf("a callback without the browser's cookie got %d", code)
	}
	if code := callback(&http.Cookie{Name: manifestCookie, Value: "other"}); code != http.StatusBadRequest {
		t.Fatalf("a callback with another browser's cookie got %d", code)
	}
	if code := callback(cookie); code != http.StatusBadRequest {
		t.Fatalf("a callback without a code got %d", code)
	}
	if code := callback(cookie); code != http.StatusBadRequest {
		t.Fatalf("the state was accepted twice: %d", code)
	}
	if _, ok := s.takeManifestState(state, time.Now()); ok {
		t.Fatal("the state is still usable")
	}
}

func TestGitHubManifestCallbackNeedsTheAdminWhoStartedIt(t *testing.T) {
	s := newTestServer(t)
	withGitHubApp(t, s)
	admin := addUser(t, s, "admin", true)
	other := addUser(t, s, "other", true)
	state := s.issueManifestState(admin.ID, false, time.Now())
	req := httptest.NewRequest("GET", "/api/v1/integrations/github/callback?state="+state, nil)
	req.AddCookie(&http.Cookie{Name: manifestCookie, Value: state})
	req.AddCookie(sessionFor(t, s, other))
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("another admin finished the flow: %d %s", rec.Code, rec.Body)
	}
}

func TestMembersAndSandboxTokensDoNotSeeWorkerAddresses(t *testing.T) {
	s := newTestServer(t)
	ctx := t.Context()
	registerWorker(t, s, "nodea", "default", 8192)
	info := api.NodeInfo{Hostname: "secret-host", OS: "Ubuntu", Kernel: "6.8", CPUs: 8, MemoryMB: 8192, KVM: true}
	if err := s.store.UpdateNodeRuntime(ctx, "nodea", &info, nil, nil, "10.20.30.40"); err != nil {
		t.Fatal(err)
	}
	admin := addUser(t, s, "admin", true)
	member := addUser(t, s, "member", false)
	sandboxToken, err := s.sandboxToken(ctx, addSandbox(t, s, member.ID, "sbm", ""))
	if err != nil {
		t.Fatal(err)
	}
	for who, token := range map[string]string{"member": userToken(t, s, member), "sandbox": sandboxToken} {
		body := callBody(s, "GET", "/api/v1/nodes", token, "").Body.String()
		if strings.Contains(body, "10.20.30.40") || strings.Contains(body, "secret-host") || !strings.Contains(body, `"memoryMB":8192`) {
			t.Errorf("%s sees: %s", who, body)
		}
	}
	if body := callBody(s, "GET", "/api/v1/nodes", userToken(t, s, admin), "").Body.String(); !strings.Contains(body, "10.20.30.40") {
		t.Errorf("the admin lost the address: %s", body)
	}
	n, _ := s.nodeView(ctx, "nodea")
	if redacted := memberNodeView(n); redacted.Address != "" || redacted.Info.Hostname != "" || redacted.Info.MemoryMB != 8192 {
		t.Errorf("node events leak: %+v", redacted)
	}
}

func TestSandboxTokensOnlyReadRunsOfTheirLineage(t *testing.T) {
	s := newTestServer(t)
	ctx := t.Context()
	alice := addUser(t, s, "alice", false)
	worker := addSandbox(t, s, alice.ID, "sbworker", "")
	addSandbox(t, s, alice.ID, "sbother", "")
	token, err := s.sandboxToken(ctx, worker)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, c := range []struct{ routine, sandbox, created string }{{"rtown", "sbworker", ""}, {"rtmade", "", "sbworker"}, {"rtother", "sbother", ""}} {
		rec := store.RoutineRecord{ID: c.routine, UserID: alice.ID, Name: c.routine, Prompt: "x", Status: api.RoutineActive, Action: api.ActionStart, Place: api.Place{Kind: "sandbox", Sandbox: "sbother"}, Policy: defaultPolicy(api.ActionStart, nil), Timezone: "UTC", CreatedBy: "user", CreatedSandbox: c.created}
		if err := s.store.CreateRoutine(ctx, rec, nil); err != nil {
			t.Fatal(err)
		}
		run, _, err := s.store.AdmitRun(ctx, store.Admission{Run: store.RunRecord{ID: "run" + c.routine, RoutineID: c.routine, TriggerID: "manual", DedupKey: "k" + c.routine, Prompt: "x", ScheduledFor: &now}, Manual: true, Now: now})
		if err != nil {
			t.Fatal(err)
		}
		if c.sandbox != "" {
			run.SandboxID = c.sandbox
			if err := s.store.UpdateRun(ctx, run); err != nil {
				t.Fatal(err)
			}
		}
	}
	for id, want := range map[string]int{"runrtown": http.StatusOK, "runrtmade": http.StatusOK, "runrtother": http.StatusNotFound} {
		if got := callBody(s, "GET", "/api/v1/runs/"+id, token, ""); got.Code != want {
			t.Errorf("%s: %d, want %d", id, got.Code, want)
		}
	}
	if got := callBody(s, "GET", "/api/v1/runs/runrtother", userToken(t, s, alice), ""); got.Code != http.StatusOK {
		t.Errorf("the owner cannot read the run: %d %s", got.Code, got.Body)
	}
}

func TestTokensExpireAndSignOutEverywhere(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	bob := addUser(t, s, "bob", false)
	keep := userToken(t, s, alice)
	short := decode[api.APIToken](t, callBody(s, "POST", "/api/v1/tokens", keep, `{"name":"ci","expiresIn":"2h"}`))
	if short.ExpiresAt == nil || time.Until(*short.ExpiresAt) > 2*time.Hour || time.Until(*short.ExpiresAt) < time.Hour {
		t.Fatalf("expiry: %+v", short.ExpiresAt)
	}
	for _, bad := range []string{"5m", "soon", "99999d"} {
		if got := callBody(s, "POST", "/api/v1/tokens", keep, `{"name":"x","expiresIn":"`+bad+`"}`); got.Code != http.StatusBadRequest {
			t.Errorf("expiresIn %q: %d", bad, got.Code)
		}
	}
	past := time.Now().Add(-time.Minute)
	expired, err := s.newAPIToken(t.Context(), alice.ID, "old", &past)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.tokenPrincipal(t.Context(), expired.Token); ok {
		t.Fatal("an expired token still works")
	}
	listed := decode[[]api.APIToken](t, callBody(s, "GET", "/api/v1/tokens", keep, ""))
	if len(listed) != 3 || listed[0].LastUsedAt == nil && listed[1].LastUsedAt == nil && listed[2].LastUsedAt == nil {
		t.Fatalf("tokens: %+v", listed)
	}

	browser := sessionFor(t, s, alice)
	bobToken := userToken(t, s, bob)
	for _, sub := range []store.PushSubscription{
		{Endpoint: "https://push.example/lost-phone", UserID: alice.ID, P256dh: "k", Auth: "a"},
		{Endpoint: "https://push.example/bob", UserID: bob.ID, P256dh: "k", Auth: "a"},
	} {
		if err := s.store.SavePushSubscription(t.Context(), sub); err != nil {
			t.Fatal(err)
		}
	}
	result := decode[api.SignOutEverywhereResult](t, callBody(s, "POST", "/api/v1/auth/sign-out-everywhere", keep, `{"keepCurrent":true}`))
	if result.EndedSessions != 1 || result.RevokedTokens != 2 {
		t.Fatalf("result %+v", result)
	}
	if _, ok := s.tokenPrincipal(t.Context(), short.Token); ok {
		t.Fatal("another token survived")
	}
	if _, ok := s.tokenPrincipal(t.Context(), keep); !ok {
		t.Fatal("the current token was revoked although it was kept")
	}
	if _, ok := s.tokenPrincipal(t.Context(), bobToken); !ok {
		t.Fatal("another user's token was revoked")
	}
	subs, err := s.store.PushSubscriptions(t.Context())
	if err != nil || len(subs) != 1 || subs[0].UserID != bob.ID {
		t.Fatalf("push subscriptions after signing out everywhere: %+v %v", subs, err)
	}
	req := httptest.NewRequest("GET", "/api/v1/me", nil)
	req.AddCookie(browser)
	if s.authenticated(req) {
		t.Fatal("a browser session survived")
	}
	if got := callBody(s, "POST", "/api/v1/auth/sign-out-everywhere", keep, ""); got.Code != http.StatusOK {
		t.Fatalf("sign out everywhere: %d", got.Code)
	}
	if _, ok := s.tokenPrincipal(t.Context(), keep); ok {
		t.Fatal("the current token survived signing out everywhere")
	}
}

func TestGitHubManifestStateSurvivesARestartButNotTampering(t *testing.T) {
	s := newTestServer(t)
	now := time.Now()
	state := s.issueManifestState("u_admin", true, now)
	s.manifestStates = manifestStates{}
	st, ok := s.takeManifestState(state, now.Add(time.Minute))
	if !ok || st.userID != "u_admin" || !st.setup {
		t.Fatalf("state after a restart: %+v %v", st, ok)
	}
	if _, ok := s.takeManifestState(state, now.Add(time.Minute)); ok {
		t.Fatal("the state was accepted twice")
	}
	payload, mac, _ := strings.Cut(s.issueManifestState("u_admin", false, now), ".")
	forged := base64.RawURLEncoding.EncodeToString([]byte("u_other\nfalse\n9999999999\nx")) + "." + mac
	if _, ok := s.takeManifestState(forged, now); ok {
		t.Fatal("a forged state was accepted")
	}
	if _, ok := s.takeManifestState(payload+".00", now); ok {
		t.Fatal("a state with a bad signature was accepted")
	}
	if _, ok := s.takeManifestState(s.issueManifestState("u_admin", false, now), now.Add(manifestStateTTL+time.Second)); ok {
		t.Fatal("an expired state was accepted")
	}
}
