package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
)

func doJSON(t *testing.T, s *Server, method, path string, headers map[string]string, body, out any) int {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if out != nil && rec.Code < 300 {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatalf("%s %s: %v: %s", method, path, err, rec.Body)
		}
	}
	return rec.Code
}

func metaHeaders(sandbox string) map[string]string {
	return map[string]string{"Authorization": "Bearer nodetoken", api.HeaderSandbox: sandbox}
}

func TestLoginRequestFlowsFromSandboxToUserAndBack(t *testing.T) {
	s := newTestServer(t)
	addMetaNode(t, s)
	alice := addUser(t, s, "alice", false)
	bob := addUser(t, s, "bob", false)
	addSandbox(t, s, alice.ID, "sbalice", "")
	user := map[string]string{"Authorization": "Bearer " + userToken(t, s, alice)}

	var created api.SiteLoginRequest
	if code := doJSON(t, s, "POST", "/api/v1/meta/login-requests", metaHeaders("sbalice"), api.SiteLoginCreate{Site: "https://www.YouTube.com/watch?v=1", Reason: "bot check", ToolUseID: "toolu_1"}, &created); code != 200 {
		t.Fatalf("create: %d", code)
	}
	if created.Site != "youtube.com" || created.State != api.LoginAsking || !strings.Contains(created.URL, "accounts.google.com") || len(created.Domains) < 2 {
		t.Fatalf("created %+v", created)
	}

	if code := doJSON(t, s, "GET", "/api/v1/login-requests/"+created.ID, map[string]string{"Authorization": "Bearer " + userToken(t, s, bob)}, nil, nil); code != http.StatusNotFound {
		t.Fatalf("another user could see the request: %d", code)
	}

	var answered api.SiteLoginRequest
	doJSON(t, s, "POST", "/api/v1/sandboxes/sbalice/login-requests/"+created.ID+"/answer", user, api.SiteLoginAnswer{Action: "import", Browser: "Firefox"}, &answered)
	if answered.State != api.LoginImporting || answered.Browser != "Firefox" {
		t.Fatalf("answered %+v", answered)
	}

	waited := make(chan api.SiteLoginWait, 1)
	go func() {
		var w api.SiteLoginWait
		doJSON(t, s, "GET", "/api/v1/meta/login-requests/"+created.ID+"?since=importing", metaHeaders("sbalice"), nil, &w)
		waited <- w
	}()
	time.Sleep(50 * time.Millisecond)
	cookies := api.CookieImport{Browser: "Firefox", Cookies: []api.BrowserCookie{{Name: "SID", Value: "v", Domain: ".google.com", Path: "/"}}}
	doJSON(t, s, "POST", "/api/v1/sandboxes/sbalice/login-requests/"+created.ID+"/cookies", user, cookies, nil)
	select {
	case w := <-waited:
		if w.Import == nil || len(w.Import.Cookies) != 1 || w.Request.State != api.LoginVerifying {
			t.Fatalf("wait got %+v", w)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the sandbox was not woken by the import")
	}

	var again api.SiteLoginWait
	doJSON(t, s, "GET", "/api/v1/meta/login-requests/"+created.ID, metaHeaders("sbalice"), nil, &again)
	if again.Import != nil {
		t.Fatal("cookies were handed out twice")
	}

	var done api.SiteLoginRequest
	doJSON(t, s, "POST", "/api/v1/meta/login-requests/"+created.ID, metaHeaders("sbalice"), api.SiteLoginProgress{State: api.LoginSignedIn, Detail: "Copied 1 cookie"}, &done)
	if done.State != api.LoginSignedIn {
		t.Fatalf("done %+v", done)
	}
	if code := doJSON(t, s, "POST", "/api/v1/meta/login-requests/"+created.ID, metaHeaders("sbalice"), api.SiteLoginProgress{State: api.LoginDeclined}, nil); code != http.StatusConflict {
		t.Fatalf("a settled request changed: %d", code)
	}
}

func TestSavedLoginSecretsAreSealedAndScopedToSandboxes(t *testing.T) {
	s := newTestServer(t)
	addMetaNode(t, s)
	alice := addUser(t, s, "alice", false)
	addSandbox(t, s, alice.ID, "sba", "")
	addSandbox(t, s, alice.ID, "sbb", "")
	user := map[string]string{"Authorization": "Bearer " + userToken(t, s, alice)}

	var created api.SiteLoginRequest
	doJSON(t, s, "POST", "/api/v1/meta/login-requests", metaHeaders("sba"), api.SiteLoginCreate{Site: "example.test"}, &created)
	var answered api.SiteLoginRequest
	code := doJSON(t, s, "POST", "/api/v1/sandboxes/sba/login-requests/"+created.ID+"/answer", user, api.SiteLoginAnswer{Action: "password", Username: "probe@example.test", Password: "not-a-real-password", TOTP: "JBSWY3DPEHPK3PXP", Save: true}, &answered)
	if code != 200 || answered.State != api.LoginCredentials || answered.LoginID == "" {
		t.Fatalf("answer: %d %+v", code, answered)
	}

	for _, l := range s.storedLogins(t.Context(), alice.ID) {
		if bytes.Contains(l.Sealed, []byte("not-a-real-password")) {
			t.Fatal("the password is stored in the clear")
		}
	}

	var secret api.SavedLoginSecret
	if code := doJSON(t, s, "GET", "/api/v1/meta/logins/"+answered.LoginID+"/password", metaHeaders("sba"), nil, &secret); code != 200 || secret.Value != "not-a-real-password" {
		t.Fatalf("password for the sandbox it was given to: %d", code)
	}
	var code2fa api.SavedLoginSecret
	doJSON(t, s, "GET", "/api/v1/meta/logins/"+answered.LoginID+"/totp", metaHeaders("sba"), nil, &code2fa)
	if len(code2fa.Value) != 6 {
		t.Fatalf("totp code %q", code2fa.Value)
	}
	if code := doJSON(t, s, "GET", "/api/v1/meta/logins/"+answered.LoginID+"/password", metaHeaders("sbb"), nil, nil); code != http.StatusNotFound {
		t.Fatalf("another sandbox read the password: %d", code)
	}

	var listed []api.SavedLogin
	doJSON(t, s, "GET", "/api/v1/logins", user, nil, &listed)
	if len(listed) != 1 || listed[0].Username != "probe@example.test" || len(listed[0].Sandboxes) != 1 {
		t.Fatalf("listed %+v", listed)
	}
	doJSON(t, s, "DELETE", "/api/v1/logins/"+answered.LoginID+"/sandboxes/sba", user, nil, nil)
	if code := doJSON(t, s, "GET", "/api/v1/meta/logins/"+answered.LoginID+"/password", metaHeaders("sba"), nil, nil); code != http.StatusNotFound {
		t.Fatalf("a revoked sandbox still reads the password: %d", code)
	}
}

func TestTOTPMatchesRFC6238(t *testing.T) {
	code, err := totpCode("GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ", time.Unix(59, 0))
	if err != nil || code != "287082" {
		t.Fatalf("got %q %v", code, err)
	}
}

func TestGivingUpAfterAFailedImportKeepsTheReason(t *testing.T) {
	s := newTestServer(t)
	addMetaNode(t, s)
	alice := addUser(t, s, "alice", false)
	addSandbox(t, s, alice.ID, "sbalice", "")
	user := map[string]string{"Authorization": "Bearer " + userToken(t, s, alice)}
	var presence []api.SiteLoginRequest
	doJSON(t, s, "POST", "/api/v1/sandboxes/sbalice/terminals", user, map[string]any{"terminal": "t_1", "browsers": []string{"Safari", "Chrome", "Firefox"}, "needsAccess": []string{"Safari"}}, &presence)

	var created api.SiteLoginRequest
	doJSON(t, s, "POST", "/api/v1/meta/login-requests", metaHeaders("sbalice"), api.SiteLoginCreate{Site: "youtube.com", Reason: "test"}, &created)
	if strings.Join(created.Terminals, ",") != "Firefox,Chrome,Safari" || strings.Join(created.NeedsAccess, ",") != "Safari" {
		t.Fatalf("terminals %v needs access %v", created.Terminals, created.NeedsAccess)
	}
	base := "/api/v1/sandboxes/sbalice/login-requests/" + created.ID
	doJSON(t, s, "POST", base+"/answer", user, api.SiteLoginAnswer{Action: "import", Browser: "Safari"}, nil)
	var failed api.SiteLoginRequest
	doJSON(t, s, "POST", base+"/cookies", user, api.CookieImport{Browser: "Safari", Cookies: []api.BrowserCookie{}, Error: "Safari needs Full Disk Access", Problem: api.ProblemFullDiskAccess, App: "Ghostty", Alternatives: []string{"Chrome"}}, &failed)
	if failed.State != api.LoginFailed || failed.Problem != api.ProblemFullDiskAccess || failed.App != "Ghostty" || strings.Join(failed.Alternatives, ",") != "Chrome" {
		t.Fatalf("failed %+v", failed)
	}

	var here api.SiteLoginRequest
	if code := doJSON(t, s, "POST", base+"/answer", user, api.SiteLoginAnswer{Action: "here"}, &here); code != 200 || here.State != api.LoginSigningIn || here.Problem != "" {
		t.Fatalf("sign in here after a failure: %d %+v", code, here)
	}
	doJSON(t, s, "POST", base+"/cookies", user, api.CookieImport{Browser: "Safari", Cookies: []api.BrowserCookie{}, Error: "Safari needs Full Disk Access", Problem: api.ProblemFullDiskAccess}, nil)

	var stopped api.SiteLoginRequest
	doJSON(t, s, "POST", base+"/answer", user, api.SiteLoginAnswer{Action: "decline"}, &stopped)
	if stopped.State != api.LoginDeclined || stopped.Failure != "Safari needs Full Disk Access" || stopped.Browser != "Safari" || stopped.Problem != api.ProblemFullDiskAccess {
		t.Fatalf("stopped %+v", stopped)
	}

	var fresh api.SiteLoginRequest
	doJSON(t, s, "POST", "/api/v1/meta/login-requests", metaHeaders("sbalice"), api.SiteLoginCreate{Site: "youtube.com"}, &fresh)
	var declined api.SiteLoginRequest
	doJSON(t, s, "POST", "/api/v1/sandboxes/sbalice/login-requests/"+fresh.ID+"/answer", user, api.SiteLoginAnswer{Action: "decline"}, &declined)
	if declined.State != api.LoginDeclined || declined.Failure != "" {
		t.Fatalf("plain decline %+v", declined)
	}
}

func TestASignInClaudeStoppedWaitingForNoLongerNeedsTheUser(t *testing.T) {
	s := newTestServer(t)
	addMetaNode(t, s)
	alice := addUser(t, s, "alice", false)
	addSandbox(t, s, alice.ID, "sbalice", "")
	for _, before := range []string{api.LoginAsking, api.LoginFailed} {
		var created api.SiteLoginRequest
		doJSON(t, s, "POST", "/api/v1/meta/login-requests", metaHeaders("sbalice"), api.SiteLoginCreate{Site: "github.com"}, &created)
		if before == api.LoginFailed {
			doJSON(t, s, "POST", "/api/v1/meta/login-requests/"+created.ID, metaHeaders("sbalice"), api.SiteLoginProgress{State: api.LoginFailed, Detail: "wrong password"}, nil)
		}
		var ended api.SiteLoginRequest
		if code := doJSON(t, s, "POST", "/api/v1/meta/login-requests/"+created.ID, metaHeaders("sbalice"), api.SiteLoginProgress{State: api.LoginDeclined, Detail: "Claude stopped waiting after 20 minutes"}, &ended); code != 200 {
			t.Fatalf("from %s: %d", before, code)
		}
		if ended.State != api.LoginDeclined || ended.Failure != "Claude stopped waiting after 20 minutes" {
			t.Fatalf("from %s: %+v", before, ended)
		}
	}
}

func TestImportAfterAFailureIsAccepted(t *testing.T) {
	s := newTestServer(t)
	addMetaNode(t, s)
	alice := addUser(t, s, "alice", false)
	addSandbox(t, s, alice.ID, "sbalice", "")
	user := map[string]string{"Authorization": "Bearer " + userToken(t, s, alice)}
	var created api.SiteLoginRequest
	doJSON(t, s, "POST", "/api/v1/meta/login-requests", metaHeaders("sbalice"), api.SiteLoginCreate{Site: "httpbin.org"}, &created)
	base := "/api/v1/sandboxes/sbalice/login-requests/" + created.ID
	doJSON(t, s, "POST", base+"/cookies", user, api.CookieImport{Browser: "Safari", Cookies: []api.BrowserCookie{}, Problem: api.ProblemFullDiskAccess, Error: "blocked"}, nil)
	var out api.SiteLoginRequest
	code := doJSON(t, s, "POST", base+"/cookies", user, api.CookieImport{Browser: "Safari", Cookies: []api.BrowserCookie{{Name: "a", Value: "b", Domain: "httpbin.org", Path: "/"}}}, &out)
	if code != 200 || out.State != api.LoginVerifying || out.Problem != "" {
		t.Fatalf("rerun after granting access: %d %+v", code, out)
	}
}

func TestLoginRequestSurvivesARestart(t *testing.T) {
	s := newTestServer(t)
	addMetaNode(t, s)
	alice := addUser(t, s, "alice", false)
	addSandbox(t, s, alice.ID, "sbalice", "")
	user := map[string]string{"Authorization": "Bearer " + userToken(t, s, alice)}

	var created api.SiteLoginRequest
	if code := doJSON(t, s, "POST", "/api/v1/meta/login-requests", metaHeaders("sbalice"), api.SiteLoginCreate{Site: "github.com", Reason: "push"}, &created); code != 200 {
		t.Fatalf("create: %d", code)
	}
	doJSON(t, s, "POST", "/api/v1/sandboxes/sbalice/login-requests/"+created.ID+"/answer", user, api.SiteLoginAnswer{Action: "here"}, nil)

	s.logins = loginRequests{}
	if err := s.loadLoginRequests(t.Context()); err != nil {
		t.Fatal(err)
	}

	var after api.SiteLoginRequest
	if code := doJSON(t, s, "GET", "/api/v1/sandboxes/sbalice/login-requests/"+created.ID, user, nil, &after); code != 200 {
		t.Fatalf("after restart: %d", code)
	}
	if after.State != api.LoginSigningIn || after.Site != "github.com" || after.Reason != "push" {
		t.Fatalf("after restart %+v", after)
	}
	var waited api.SiteLoginWait
	if code := doJSON(t, s, "GET", "/api/v1/meta/login-requests/"+created.ID+"?since=asking", metaHeaders("sbalice"), nil, &waited); code != 200 || waited.Request.State != api.LoginSigningIn {
		t.Fatalf("wait after restart: %d %+v", code, waited.Request)
	}
}

func TestStoppingASandboxEndsItsOpenSignInRequests(t *testing.T) {
	s := newTestServer(t)
	addMetaNode(t, s)
	alice := addUser(t, s, "alice", false)
	addSandbox(t, s, alice.ID, "sbalice", "")
	addSandbox(t, s, alice.ID, "sbother", "")
	for _, id := range []string{"sbalice", "sbother"} {
		s.store.SetSandboxState(t.Context(), id, api.SandboxRunning, nil, "")
	}
	user := map[string]string{"Authorization": "Bearer " + userToken(t, s, alice)}

	var open, other, done api.SiteLoginRequest
	doJSON(t, s, "POST", "/api/v1/meta/login-requests", metaHeaders("sbalice"), api.SiteLoginCreate{Site: "example.com", ClaudeID: "c1aude"}, &open)
	if open.ClaudeID != "c1aude" {
		t.Fatalf("request lost its session: %+v", open)
	}
	doJSON(t, s, "POST", "/api/v1/meta/login-requests", metaHeaders("sbother"), api.SiteLoginCreate{Site: "example.org"}, &other)
	doJSON(t, s, "POST", "/api/v1/meta/login-requests", metaHeaders("sbalice"), api.SiteLoginCreate{Site: "example.net"}, &done)
	doJSON(t, s, "POST", "/api/v1/sandboxes/sbalice/login-requests/"+done.ID+"/answer", user, api.SiteLoginAnswer{Action: "decline"}, nil)

	s.applyWorkerSandbox("node", api.WorkerSandbox{ID: "sbalice", State: api.SandboxStopped})

	ended, _, _ := s.loginRequest(open.ID)
	if ended.State != api.LoginDeclined || !strings.Contains(ended.Failure, "sandbox stopped") {
		t.Fatalf("open request after stop: %+v", ended)
	}
	if code := doJSON(t, s, "POST", "/api/v1/sandboxes/sbalice/login-requests/"+open.ID+"/answer", user, api.SiteLoginAnswer{Action: "here"}, nil); code != http.StatusConflict {
		t.Fatalf("answering an ended request: %d", code)
	}
	if declined, _, _ := s.loginRequest(done.ID); declined.State != api.LoginDeclined || declined.Failure != "" {
		t.Fatalf("settled request changed: %+v", declined)
	}
	if untouched, _, _ := s.loginRequest(other.ID); untouched.State != api.LoginAsking {
		t.Fatalf("another sandbox's request changed: %+v", untouched)
	}
}

func TestASessionWaitingOnASignInSaysSo(t *testing.T) {
	s := newTestServer(t)
	addMetaNode(t, s)
	alice := addUser(t, s, "alice", false)
	addSandbox(t, s, alice.ID, "sbalice", "")
	user := map[string]string{"Authorization": "Bearer " + userToken(t, s, alice)}
	var req api.SiteLoginRequest
	doJSON(t, s, "POST", "/api/v1/meta/login-requests", metaHeaders("sbalice"), api.SiteLoginCreate{Site: "example.com", ClaudeID: "c1aude"}, &req)

	sessions := []api.ClaudeSession{{ID: "c1aude", SandboxID: "sbalice", Running: true}, {ID: "other", SandboxID: "sbalice", Running: true}}
	s.annotateSessions(t.Context(), sessions)
	if sessions[0].SignIn != "example.com" || sessions[1].SignIn != "" {
		t.Fatalf("sessions %+v", sessions)
	}

	doJSON(t, s, "POST", "/api/v1/sandboxes/sbalice/login-requests/"+req.ID+"/answer", user, api.SiteLoginAnswer{Action: "decline"}, nil)
	answered := []api.ClaudeSession{{ID: "c1aude", SandboxID: "sbalice", Running: true}}
	s.annotateSessions(t.Context(), answered)
	if answered[0].SignIn != "" {
		t.Fatalf("after the answer %+v", answered[0])
	}
}

func TestClaudeDefinesTheFieldsALoginNeeds(t *testing.T) {
	s := newTestServer(t)
	addMetaNode(t, s)
	alice := addUser(t, s, "alice", false)
	addSandbox(t, s, alice.ID, "sba", "")
	user := map[string]string{"Authorization": "Bearer " + userToken(t, s, alice)}

	fields := []api.LoginField{{Name: "Customer number", Hint: "On your card"}, {Name: "pin"}}
	var created api.SiteLoginRequest
	if code := doJSON(t, s, "POST", "/api/v1/meta/login-requests", metaHeaders("sba"), api.SiteLoginCreate{Site: "bank.test", Fields: fields}, &created); code != 200 {
		t.Fatalf("create: %d", code)
	}
	if len(created.Fields) != 2 || created.Fields[0].Name != "customer_number" || created.Fields[0].Kind != api.FieldText || created.Fields[0].Label != "Customer number" || created.Fields[1].Kind != api.FieldSecret {
		t.Fatalf("fields %+v", created.Fields)
	}

	answer := api.SiteLoginAnswer{Action: "password", Values: map[string]string{"customer_number": "12345678"}, Save: true}
	if code := doJSON(t, s, "POST", "/api/v1/sandboxes/sba/login-requests/"+created.ID+"/answer", user, answer, nil); code != http.StatusBadRequest {
		t.Fatalf("a login without its pin was accepted: %d", code)
	}
	answer.Values["pin"] = "4711"
	var answered api.SiteLoginRequest
	if code := doJSON(t, s, "POST", "/api/v1/sandboxes/sba/login-requests/"+created.ID+"/answer", user, answer, &answered); code != 200 || len(answered.LoginFields) != 2 {
		t.Fatalf("answer: %d %+v", code, answered)
	}

	var pin api.SavedLoginSecret
	if code := doJSON(t, s, "GET", "/api/v1/meta/logins/"+answered.LoginID+"/pin", metaHeaders("sba"), nil, &pin); code != 200 || pin.Value != "4711" || pin.Kind != api.FieldSecret {
		t.Fatalf("pin: %d %+v", code, pin)
	}
	if code := doJSON(t, s, "GET", "/api/v1/meta/logins/"+answered.LoginID+"/password", metaHeaders("sba"), nil, nil); code != http.StatusBadRequest {
		t.Fatalf("a field the login lacks: %d", code)
	}

	var listed []api.SavedLogin
	doJSON(t, s, "GET", "/api/v1/logins", user, nil, &listed)
	if len(listed) != 1 || listed[0].Username != "12345678" || len(listed[0].Fields) != 2 || len(listed[0].Filled) != 2 {
		t.Fatalf("listed %+v", listed)
	}
	var updated api.SavedLogin
	if code := doJSON(t, s, "PATCH", "/api/v1/logins/"+answered.LoginID, user, api.SavedLoginUpdate{Values: map[string]string{"pin": "0000"}}, &updated); code != 200 {
		t.Fatalf("update: %d", code)
	}
	doJSON(t, s, "GET", "/api/v1/meta/logins/"+answered.LoginID+"/pin", metaHeaders("sba"), nil, &pin)
	if pin.Value != "0000" {
		t.Fatalf("pin after update %q", pin.Value)
	}
	if code := doJSON(t, s, "PATCH", "/api/v1/logins/"+answered.LoginID, user, api.SavedLoginUpdate{Values: map[string]string{"pin": ""}}, nil); code != http.StatusBadRequest {
		t.Fatalf("a required field was emptied: %d", code)
	}
}

func TestAPasswordOnlyLoginCanBeSavedFromSettings(t *testing.T) {
	s := newTestServer(t)
	addMetaNode(t, s)
	alice := addUser(t, s, "alice", false)
	addSandbox(t, s, alice.ID, "sba", "")
	user := map[string]string{"Authorization": "Bearer " + userToken(t, s, alice)}

	var created api.SavedLogin
	body := api.SavedLoginCreate{Site: "router.test", Fields: []api.LoginField{{Name: "password"}}, Values: map[string]string{"password": "hunter2"}, Sandboxes: []string{"sba"}}
	if code := doJSON(t, s, "POST", "/api/v1/logins", user, body, &created); code != http.StatusCreated || created.Username != "" || len(created.Fields) != 1 {
		t.Fatalf("create: %d %+v", code, created)
	}
	var secret api.SavedLoginSecret
	if code := doJSON(t, s, "GET", "/api/v1/meta/logins/"+created.ID+"/password", metaHeaders("sba"), nil, &secret); code != 200 || secret.Value != "hunter2" {
		t.Fatalf("password: %d", code)
	}
}

func TestLoginsSavedBeforeFieldsKeepWorking(t *testing.T) {
	s := newTestServer(t)
	addMetaNode(t, s)
	alice := addUser(t, s, "alice", false)
	addSandbox(t, s, alice.ID, "sba", "")
	user := map[string]string{"Authorization": "Bearer " + userToken(t, s, alice)}

	legacy := storedLogin{ID: "lg_old", Site: "old.test", Username: "me@old.test", Sandboxes: []string{"sba"}, CreatedAt: time.Now()}
	sealed, err := s.sealLogin(legacy.ID, loginSecrets{Password: "old-password"})
	if err != nil {
		t.Fatal(err)
	}
	legacy.Sealed = sealed
	if err := s.setUserSetting(t.Context(), alice.ID, loginsSetting, []storedLogin{legacy}); err != nil {
		t.Fatal(err)
	}

	for field, want := range map[string]string{"username": "me@old.test", "password": "old-password"} {
		var secret api.SavedLoginSecret
		if code := doJSON(t, s, "GET", "/api/v1/meta/logins/lg_old/"+field, metaHeaders("sba"), nil, &secret); code != 200 || secret.Value != want {
			t.Fatalf("%s: %d %q", field, code, secret.Value)
		}
	}
	if code := doJSON(t, s, "PATCH", "/api/v1/logins/lg_old", user, api.SavedLoginUpdate{Values: map[string]string{"totp": "JBSWY3DPEHPK3PXP"}}, nil); code != 200 {
		t.Fatalf("add 2FA: %d", code)
	}
	var code2fa, password api.SavedLoginSecret
	doJSON(t, s, "GET", "/api/v1/meta/logins/lg_old/totp", metaHeaders("sba"), nil, &code2fa)
	doJSON(t, s, "GET", "/api/v1/meta/logins/lg_old/password", metaHeaders("sba"), nil, &password)
	if len(code2fa.Value) != 6 || password.Value != "old-password" {
		t.Fatalf("after adding 2FA: %q %q", code2fa.Value, password.Value)
	}
}

func TestALoginSignsInOnItsOtherSites(t *testing.T) {
	s := newTestServer(t)
	addMetaNode(t, s)
	alice := addUser(t, s, "alice", false)
	addSandbox(t, s, alice.ID, "sba", "")
	user := map[string]string{"Authorization": "Bearer " + userToken(t, s, alice)}

	var created api.SavedLogin
	body := api.SavedLoginCreate{Site: "intranet.test", Values: map[string]string{"username": "u", "password": "p"}, Sandboxes: []string{"sba"}, OtherSites: []string{"https://www.SSO.example.test/login", "intranet.test", "sso.example.test"}}
	if code := doJSON(t, s, "POST", "/api/v1/logins", user, body, &created); code != http.StatusCreated || !slices.Equal(created.OtherSites, []string{"sso.example.test"}) {
		t.Fatalf("create: %d %+v", code, created.OtherSites)
	}
	if !slices.Contains(created.Domains, "sso.example.test") || !slices.Contains(created.Domains, "intranet.test") {
		t.Fatalf("domains: %v", created.Domains)
	}
	var secret api.SavedLoginSecret
	doJSON(t, s, "GET", "/api/v1/meta/logins/"+created.ID+"/password", metaHeaders("sba"), nil, &secret)
	if !slices.Contains(secret.Domains, "sso.example.test") {
		t.Fatalf("fill_secret would not find the sso page: %v", secret.Domains)
	}
	if code := doJSON(t, s, "PATCH", "/api/v1/logins/"+created.ID, user, map[string]any{"otherSites": []string{"not a site"}}, nil); code != http.StatusBadRequest {
		t.Fatalf("bad site accepted: %d", code)
	}
	var updated api.SavedLogin
	if code := doJSON(t, s, "PATCH", "/api/v1/logins/"+created.ID, user, map[string]any{"otherSites": []string{}}, &updated); code != 200 || len(updated.OtherSites) != 0 {
		t.Fatalf("clear: %d %+v", code, updated.OtherSites)
	}

	var request api.SiteLoginRequest
	doJSON(t, s, "POST", "/api/v1/meta/login-requests", metaHeaders("sba"), api.SiteLoginCreate{Site: "portal.elsewhere.test"}, &request)
	if code := doJSON(t, s, "POST", "/api/v1/sandboxes/sba/login-requests/"+request.ID+"/answer", user, api.SiteLoginAnswer{Action: "password", LoginID: created.ID}, nil); code != 200 {
		t.Fatalf("answer: %d", code)
	}
	var logins []api.SavedLogin
	doJSON(t, s, "GET", "/api/v1/logins", user, nil, &logins)
	if len(logins) != 1 || !slices.Equal(logins[0].OtherSites, []string{"portal.elsewhere.test"}) {
		t.Fatalf("picking the login for another site should remember that site: %+v", logins)
	}
}
