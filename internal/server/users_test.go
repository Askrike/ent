package server

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

type fakeGitHub struct {
	profiles map[string]githubProfile
}

func newFakeGitHub(t *testing.T, profiles ...githubProfile) *fakeGitHub {
	f := &fakeGitHub{profiles: map[string]githubProfile{}}
	for _, p := range profiles {
		f.profiles[strings.ToLower(p.Login)] = p
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/login/oauth/access_token":
			r.ParseForm()
			json.NewEncoder(w).Encode(map[string]any{"access_token": "tok-" + r.Form.Get("code"), "expires_in": 28800, "refresh_token": "ref", "refresh_token_expires_in": 15811200})
		case r.URL.Path == "/user":
			login := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer tok-")
			p, ok := f.profiles[login]
			if !ok {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			json.NewEncoder(w).Encode(p)
		case strings.HasPrefix(r.URL.Path, "/users/"):
			p, ok := f.profiles[strings.ToLower(strings.TrimPrefix(r.URL.Path, "/users/"))]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			json.NewEncoder(w).Encode(p)
		case r.URL.Path == "/user/installations":
			json.NewEncoder(w).Encode(map[string]any{"installations": []any{}})
		case r.URL.Path == "/app/installations":
			json.NewEncoder(w).Encode([]githubInstallation{
				{ID: 7, Account: githubAccount{Login: "alice", ID: 11, Type: "User"}},
				{ID: 8, Account: githubAccount{Login: "acme", ID: 500, Type: "Organization"}},
				{ID: 9, Account: githubAccount{Login: "stranger", ID: 900, Type: "User"}},
			})
		case strings.HasPrefix(r.URL.Path, "/app/installations/") && strings.HasSuffix(r.URL.Path, "/access_tokens"):
			w.WriteHeader(http.StatusCreated)
			json.NewEncoder(w).Encode(map[string]any{"token": "inst-" + strings.Split(r.URL.Path, "/")[3], "expires_at": time.Now().Add(time.Hour)})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	oldAPI, oldLogin := githubAPI, githubLoginURL
	githubAPI, githubLoginURL = srv.URL, srv.URL
	t.Cleanup(func() { githubAPI, githubLoginURL = oldAPI, oldLogin })
	return f
}

func withGitHubApp(t *testing.T, s *Server) {
	if err := s.store.SetSettingJSON(t.Context(), "github", githubApp{AppID: 1, Slug: "ent-test", ClientID: "cid", ClientSecret: "secret", Owner: "alice", OwnerID: 11, OwnerType: "User"}); err != nil {
		t.Fatal(err)
	}
}

func signIn(t *testing.T, s *Server, login string, cookies ...*http.Cookie) (*http.Cookie, string) {
	t.Helper()
	h := s.Handler()
	start := httptest.NewRequest("GET", "/auth/github?next=/settings", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, start)
	if rec.Code != http.StatusFound {
		t.Fatalf("start sign-in: %d", rec.Code)
	}
	loc, _ := url.Parse(rec.Header().Get("Location"))
	if loc.Query().Get("client_id") != "cid" || loc.Query().Get("redirect_uri") != "https://ent.example.com/auth/github/callback" {
		t.Fatalf("authorize URL: %s", loc)
	}
	callback := httptest.NewRequest("GET", "/auth/github/callback?code="+login+"&state="+loc.Query().Get("state"), nil)
	for _, c := range append(rec.Result().Cookies(), cookies...) {
		callback.AddCookie(c)
	}
	done := httptest.NewRecorder()
	h.ServeHTTP(done, callback)
	for _, c := range done.Result().Cookies() {
		if c.Name == secureSessionCookie && c.Value != "" {
			return c, done.Header().Get("Location")
		}
	}
	return nil, done.Header().Get("Location")
}

func statusWith(t *testing.T, s *Server, cookie *http.Cookie) api.Status {
	req := httptest.NewRequest("GET", "/api/v1/status", nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	var st api.Status
	json.Unmarshal(rec.Body.Bytes(), &st)
	return st
}

func send(s *Server, method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = "ent.example.com"
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestFreshServerNeedsSetupUntilTheAppExists(t *testing.T) {
	s := newTestServer(t)
	if st := statusWith(t, s, nil); !st.SetupRequired || st.PasswordLogin || st.Authenticated {
		t.Fatalf("fresh status: %+v", st)
	}
	if rec := send(s, "POST", "/api/v1/integrations/github/manifest", `{"token":"`+s.setupToken()+`"}`, nil); rec.Code != http.StatusOK {
		t.Fatalf("manifest during setup: %d", rec.Code)
	}
	withGitHubApp(t, s)
	if st := statusWith(t, s, nil); st.SetupRequired {
		t.Fatal("setup still required after the app exists")
	}
	if rec := send(s, "POST", "/api/v1/integrations/github/manifest", "{}", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous manifest after setup: %d", rec.Code)
	}
}

func TestFirstSignInBecomesAdminAndOthersNeedAnInvite(t *testing.T) {
	s := newTestServer(t)
	newFakeGitHub(t, githubProfile{ID: 11, Login: "alice"}, githubProfile{ID: 22, Login: "bob", Name: "Bob"}, githubProfile{ID: 33, Login: "mallory"})
	withGitHubApp(t, s)

	alice, next := signIn(t, s, "alice")
	if alice == nil || next != "/settings" {
		t.Fatalf("alice sign-in: %v %s", alice, next)
	}
	st := statusWith(t, s, alice)
	if st.User == nil || !st.User.Admin || st.User.Login != "alice" || st.User.GitHubID != 11 {
		t.Fatalf("alice is not admin: %+v", st.User)
	}

	if cookie, next := signIn(t, s, "mallory"); cookie != nil || !strings.HasPrefix(next, "/login?error=") {
		t.Fatalf("uninvited user signed in: %v %s", cookie, next)
	}

	if rec := send(s, "POST", "/api/v1/users", `{"login":"@nobody"}`, alice); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown GitHub user: %d", rec.Code)
	}
	rec := send(s, "POST", "/api/v1/users", `{"login":"Bob","quota":{"cpus":4,"memoryMB":8192,"diskGB":50}}`, alice)
	if rec.Code != http.StatusCreated {
		t.Fatalf("add bob: %d %s", rec.Code, rec.Body)
	}
	var added api.User
	json.Unmarshal(rec.Body.Bytes(), &added)
	if added.Login != "bob" || added.GitHubID != 22 || added.Admin || added.LastLoginAt != nil {
		t.Fatalf("added: %+v", added)
	}
	if rec := send(s, "POST", "/api/v1/users", `{"login":"bob"}`, alice); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate add: %d", rec.Code)
	}

	bob, _ := signIn(t, s, "bob")
	if bob == nil {
		t.Fatal("invited bob could not sign in")
	}
	me := statusWith(t, s, bob).User
	if me == nil || me.Admin || me.Name != "Bob" || me.Quota.CPUs != 4 {
		t.Fatalf("bob: %+v", me)
	}
	for _, path := range []string{"/api/v1/users", "/api/v1/join-tokens"} {
		if rec := send(s, "GET", path, "", bob); rec.Code != http.StatusForbidden {
			t.Errorf("member GET %s: %d", path, rec.Code)
		}
	}
	if rec := send(s, "DELETE", "/api/v1/integrations/github", "", bob); rec.Code != http.StatusForbidden {
		t.Errorf("member removed the GitHub App: %d", rec.Code)
	}
	if rec := send(s, "POST", "/api/v1/integrations/github/manifest", "{}", bob); rec.Code != http.StatusForbidden {
		t.Errorf("member created a GitHub App: %d", rec.Code)
	}
	if rec := send(s, "DELETE", "/api/v1/users/"+me.ID, "", alice); rec.Code != http.StatusNoContent {
		t.Fatalf("remove bob: %d", rec.Code)
	}
	if rec := send(s, "GET", "/api/v1/sandboxes", "", bob); rec.Code != http.StatusUnauthorized {
		t.Fatalf("removed user kept a session: %d", rec.Code)
	}
	if rec := send(s, "DELETE", "/api/v1/users/"+st.User.ID, "", alice); rec.Code != http.StatusBadRequest {
		t.Fatalf("admin removed themselves: %d", rec.Code)
	}
}

func TestPinnedAdminCannotBeClaimedByAnotherAccount(t *testing.T) {
	s, err := New(Config{BaseURL: "https://ent.example.com", DataDir: t.TempDir(), AdminGitHub: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	newFakeGitHub(t, githubProfile{ID: 11, Login: "alice"}, githubProfile{ID: 33, Login: "mallory"})
	withGitHubApp(t, s)
	if cookie, _ := signIn(t, s, "mallory"); cookie != nil {
		t.Fatal("mallory claimed a pinned server")
	}
	alice, _ := signIn(t, s, "alice")
	if alice == nil || !statusWith(t, s, alice).User.Admin {
		t.Fatal("pinned admin could not sign in")
	}
}

func TestLegacyPasswordServerMigratesToAdmin(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct horse battery"), bcrypt.MinCost)
	st.SetSetting(ctx, "password", string(hash))
	st.SetSettingJSON(ctx, "claude", claudeSecret{Token: "sk-ant-oat-legacy"})
	st.CreateSandbox(ctx, store.SandboxRecord{Sandbox: api.Sandbox{ID: "sbold", Name: "old", NodeID: "node", State: api.SandboxStopped, CreatedAt: time.Now()}})
	st.Close()
	st, _ = store.Open(dir)
	st.Close()

	s, err := New(Config{BaseURL: "https://ent.example.com", DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	newFakeGitHub(t, githubProfile{ID: 11, Login: "alice"}, githubProfile{ID: 33, Login: "mallory"})

	if st := statusWith(t, s, nil); st.SetupRequired || !st.PasswordLogin {
		t.Fatalf("legacy status: %+v", st)
	}
	if rec := send(s, "POST", "/api/v1/auth/login", `{"password":"wrong password"}`, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password: %d", rec.Code)
	}
	rec := send(s, "POST", "/api/v1/auth/login", `{"password":"correct horse battery"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("password login: %d", rec.Code)
	}
	legacy := rec.Result().Cookies()[0]
	admin := statusWith(t, s, legacy).User
	if admin == nil || !admin.Admin || admin.GitHubID != 0 {
		t.Fatalf("legacy admin: %+v", admin)
	}
	sb, _ := s.store.Sandbox(ctx, "sbold")
	if sb.UserID != admin.ID {
		t.Fatalf("old sandbox not adopted: %q", sb.UserID)
	}
	var claude claudeSecret
	if !s.userSetting(ctx, admin.ID, "claude", &claude) || claude.Token != "sk-ant-oat-legacy" {
		t.Fatal("Claude credentials did not move to the admin")
	}

	withGitHubApp(t, s)
	if cookie, _ := signIn(t, s, "mallory"); cookie != nil {
		t.Fatal("a stranger linked the legacy admin")
	}
	linked, _ := signIn(t, s, "alice", legacy)
	if linked == nil {
		t.Fatal("admin could not link GitHub")
	}
	if st := statusWith(t, s, linked); st.PasswordLogin || st.User == nil || st.User.ID != admin.ID || st.User.Login != "alice" {
		t.Fatalf("after linking: %+v", st)
	}
	if rec := send(s, "POST", "/api/v1/auth/login", `{"password":"correct horse battery"}`, nil); rec.Code != http.StatusConflict {
		t.Fatalf("password still works after linking: %d", rec.Code)
	}
	if rec := send(s, "GET", "/api/v1/sandboxes", "", legacy); rec.Code != http.StatusUnauthorized {
		t.Fatalf("password session survived linking: %d", rec.Code)
	}
}

func TestMembersSeeOnlyTheirOwnSandboxes(t *testing.T) {
	s := newTestServer(t)
	admin := addUser(t, s, "alice", true)
	bob := addUser(t, s, "bob", false)
	carol := addUser(t, s, "carol", false)
	addSandbox(t, s, admin.ID, "sbalice", "")
	addSandbox(t, s, bob.ID, "sbbob", "")
	addSandbox(t, s, carol.ID, "sbcarol", "")

	list := func(token string) []string {
		var out []api.Sandbox
		json.Unmarshal(call(s, "GET", "/api/v1/sandboxes", token).Body.Bytes(), &out)
		var ids []string
		for _, sb := range out {
			ids = append(ids, sb.ID+":"+sb.Owner)
		}
		return ids
	}
	if got := strings.Join(list(userToken(t, s, bob)), ","); got != "sbbob:bob" {
		t.Fatalf("bob sees %s", got)
	}
	if got := len(list(userToken(t, s, admin))); got != 3 {
		t.Fatalf("admin sees %d sandboxes", got)
	}
	bobToken := userToken(t, s, bob)
	for _, method := range []string{"GET", "DELETE"} {
		if got := call(s, method, "/api/v1/sandboxes/sbcarol", bobToken).Code; got != http.StatusNotFound {
			t.Errorf("%s carol's sandbox as bob: %d", method, got)
		}
	}
	if got := call(s, "PATCH", "/api/v1/nodes/node", bobToken).Code; got != http.StatusForbidden {
		t.Errorf("member patched a worker: %d", got)
	}

	bobSandbox, _ := s.store.Sandbox(t.Context(), "sbbob")
	if err := s.store.SetSandboxAdmin(t.Context(), bobSandbox.ID, true); err != nil {
		t.Fatal(err)
	}
	adminSandboxToken, _ := s.sandboxToken(t.Context(), bobSandbox)
	if got := strings.Join(list(adminSandboxToken), ","); got != "sbbob:bob" {
		t.Fatalf("a member's admin sandbox sees %s", got)
	}
	if got := call(s, "GET", "/api/v1/users", adminSandboxToken).Code; got != http.StatusForbidden {
		t.Fatalf("a member's admin sandbox reached users: %d", got)
	}

	if rec := send(s, "DELETE", "/api/v1/users/"+carol.ID, "", sessionFor(t, s, admin)); rec.Code != http.StatusNoContent {
		t.Fatalf("remove carol: %d", rec.Code)
	}
	if _, err := s.store.Sandbox(t.Context(), "sbcarol"); err == nil {
		t.Fatal("removed user's sandbox survived")
	}
}

func TestQuotaLimitsCreatingAndStarting(t *testing.T) {
	s := newTestServer(t)
	ctx := t.Context()
	bob := addUser(t, s, "bob", false)
	if err := s.store.SetUserQuota(ctx, bob.ID, api.Quota{CPUs: 6, MemoryMB: 12288, DiskGB: 100}); err != nil {
		t.Fatal(err)
	}
	running := store.SandboxRecord{Sandbox: api.Sandbox{ID: "sbrun", Name: "run", NodeID: "node", State: api.SandboxRunning, CPUs: 4, MemoryMB: 8192, DiskGB: 50, CreatedAt: time.Now(), UserID: bob.ID}}
	stopped := store.SandboxRecord{Sandbox: api.Sandbox{ID: "sbstop", Name: "stop", NodeID: "node", State: api.SandboxStopped, CPUs: 4, MemoryMB: 8192, DiskGB: 40, CreatedAt: time.Now(), UserID: bob.ID}}
	s.store.CreateSandbox(ctx, running)
	s.store.SetSandboxState(ctx, running.ID, api.SandboxRunning, nil, "")
	s.store.CreateSandbox(ctx, stopped)

	if err := s.checkQuota(ctx, bob.ID, 2, 4096, 10); err != nil {
		t.Fatalf("within quota rejected: %v", err)
	}
	if err := s.checkQuota(ctx, bob.ID, 4, 8192, 0); err == nil || !strings.Contains(err.Error(), "vCPU") || !strings.Contains(err.Error(), "memory") {
		t.Fatalf("starting the stopped sandbox: %v", err)
	}
	if err := s.checkQuota(ctx, bob.ID, 1, 1024, 20); err == nil || !strings.Contains(err.Error(), "disk") {
		t.Fatalf("disk counts stopped sandboxes: %v", err)
	}

	token := userToken(t, s, bob)
	req := httptest.NewRequest("POST", "/api/v1/sandboxes", strings.NewReader(`{"size":"large"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	var apiErr api.Error
	json.Unmarshal(rec.Body.Bytes(), &apiErr)
	if rec.Code != http.StatusForbidden || apiErr.Code != "quota_exceeded" {
		t.Fatalf("over-quota create: %d %s", rec.Code, rec.Body)
	}

	var me api.User
	json.Unmarshal(call(s, "GET", "/api/v1/me", token).Body.Bytes(), &me)
	if me.Usage.CPUs != 4 || me.Usage.DiskGB != 90 || me.Usage.Sandboxes != 2 {
		t.Fatalf("usage: %+v", me.Usage)
	}
}

func TestUnlinkedAdminKeepsTheInstallationsTrustedBeforeUsers(t *testing.T) {
	s := newTestServer(t)
	newFakeGitHub(t)
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	pemKey := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	s.store.SetSettingJSON(t.Context(), "github", githubApp{AppID: 1, Slug: "ent-test", ClientID: "cid", PEM: string(pemKey), OwnerID: 11, LegacyInstallationID: 7, LegacyTrusted: []int64{8}})
	admin := addUser(t, s, "", true)
	admin.GitHubID = 0
	s.store.RebindUser(t.Context(), admin.ID, "")
	admin, _ = s.store.User(t.Context(), admin.ID)

	for owner, want := range map[string]string{"": "inst-7", "acme": "inst-8"} {
		token, _, _, err := s.githubToken(t.Context(), admin, owner, "")
		if err != nil || token != want {
			t.Errorf("owner %q: %q %v", owner, token, err)
		}
	}
	if _, _, _, err := s.githubToken(t.Context(), admin, "stranger", ""); err == nil {
		t.Error("an untrusted installation was used")
	}
	member := addUser(t, s, "bob", false)
	if _, _, _, err := s.githubToken(t.Context(), member, "acme", ""); err == nil {
		t.Error("a member without GitHub access got the admin's installation")
	}
}

func TestConcurrentReservationsCannotBothFitTheQuota(t *testing.T) {
	s := newTestServer(t)
	ctx := t.Context()
	bob := addUser(t, s, "bob", false)
	if err := s.store.SetUserQuota(ctx, bob.ID, api.Quota{CPUs: 4, MemoryMB: 8192, DiskGB: 100}); err != nil {
		t.Fatal(err)
	}
	release, err := s.reserveQuota(ctx, bob.ID, 4, 8192, 20)
	if err != nil {
		t.Fatal(err)
	}
	second := make(chan error, 1)
	go func() {
		release, err := s.reserveQuota(ctx, bob.ID, 4, 8192, 20)
		if err == nil {
			release()
		}
		second <- err
	}()
	select {
	case err := <-second:
		t.Fatalf("second reservation did not wait for the first: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	first := store.SandboxRecord{Sandbox: api.Sandbox{ID: "sbfirst", Name: "first", NodeID: "node", State: api.SandboxCreating, CPUs: 4, MemoryMB: 8192, DiskGB: 20, CreatedAt: time.Now(), UserID: bob.ID}}
	if err := s.store.CreateSandbox(ctx, first); err != nil {
		t.Fatal(err)
	}
	release()
	if err := <-second; err == nil || !strings.Contains(err.Error(), "over your limit") {
		t.Fatalf("second reservation fit next to the first: %v", err)
	}
}

func TestSafeNextKeepsRedirectsOnThisSite(t *testing.T) {
	for next, want := range map[string]string{
		"/settings?tab=tokens": "/settings?tab=tokens",
		"/device?code=AB-CD":   "/device?code=AB-CD",
		"https://evil.com":     "/",
		"//evil.com":           "/",
		"/\\evil.com":          "/",
		"/./\\evil.com":        "/",
		"/\t/evil.com":         "/",
		"/\n/evil.com":         "/",
		"":                     "/",
	} {
		if got := safeNext(next); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", next, got, want)
		}
	}
}

func TestPinnedAdminRenameDoesNotHandTheOldLoginToSomeoneElse(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{BaseURL: "https://ent.example.com", DataDir: dir, AdminGitHub: "alice"}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	gh := newFakeGitHub(t, githubProfile{ID: 11, Login: "alice"})
	withGitHubApp(t, s)
	if cookie, _ := signIn(t, s, "alice"); cookie == nil {
		t.Fatal("pinned admin could not sign in")
	}
	delete(gh.profiles, "alice")
	gh.profiles["alice-renamed"] = githubProfile{ID: 11, Login: "alice-renamed"}
	if cookie, _ := signIn(t, s, "alice-renamed"); cookie == nil {
		t.Fatal("renamed admin could not sign in")
	}
	s.Close()

	s, err = New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	gh.profiles["alice"] = githubProfile{ID: 99, Login: "alice"}
	if cookie, _ := signIn(t, s, "alice"); cookie != nil && statusWith(t, s, cookie).User.Admin {
		t.Fatal("whoever took the admin's old GitHub login became admin")
	}
	renamed, _ := signIn(t, s, "alice-renamed")
	if renamed == nil || !statusWith(t, s, renamed).User.Admin {
		t.Fatal("the renamed admin lost the admin role")
	}
}

func TestChangingTheAdminPinStillMovesTheRole(t *testing.T) {
	dir := t.TempDir()
	s, err := New(Config{BaseURL: "https://ent.example.com", DataDir: dir, AdminGitHub: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	newFakeGitHub(t, githubProfile{ID: 11, Login: "alice"}, githubProfile{ID: 22, Login: "bob"})
	withGitHubApp(t, s)
	if cookie, _ := signIn(t, s, "alice"); cookie == nil {
		t.Fatal("pinned admin could not sign in")
	}
	s.Close()

	s, err = New(Config{BaseURL: "https://ent.example.com", DataDir: dir, AdminGitHub: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	bob, _ := signIn(t, s, "bob")
	if bob == nil || !statusWith(t, s, bob).User.Admin {
		t.Fatal("changing the pin did not move the admin role to bob")
	}
}
