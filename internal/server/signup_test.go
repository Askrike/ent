package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

func newServerWith(t *testing.T, cfg Config) *Server {
	t.Helper()
	cfg.BaseURL, cfg.DataDir, cfg.Addr = "https://ent.example.com", t.TempDir(), ":0"
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func serve(s *Server, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func ownedSandbox(t *testing.T, s *Server, owner api.User, state api.SandboxState) store.SandboxRecord {
	t.Helper()
	rec := store.SandboxRecord{Sandbox: api.Sandbox{
		ID: "sb" + randomID(10), Name: "sb-" + randomID(6), NodeID: "node1", State: state,
		Size: "custom", CPUs: 1, MemoryMB: 1024, DiskGB: 30, UserID: owner.ID, CreatedAt: time.Now().UTC(),
	}}
	if err := s.store.CreateSandbox(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

func TestABadSignupModeStopsTheServer(t *testing.T) {
	cfg := Config{BaseURL: "https://ent.example.com", DataDir: t.TempDir(), Signup: "everyone"}
	if s, err := New(cfg); err == nil {
		s.Close()
		t.Fatal("the server started")
	}
}

func TestOpenSignupCreatesAMemberWithTheDefaultQuota(t *testing.T) {
	newFakeGitHub(t, githubProfile{ID: 11, Login: "alice"}, githubProfile{ID: 22, Login: "bob", Name: "Bob"})
	s := newServerWith(t, Config{Signup: "open", DefaultQuota: api.Quota{CPUs: 4, MemoryMB: 8192, DiskGB: 100}})
	withGitHubApp(t, s)
	if c, _ := signIn(t, s, "alice"); c == nil {
		t.Fatal("the first sign-in did not create the admin")
	}
	cookie, _ := signIn(t, s, "bob")
	if cookie == nil {
		t.Fatal("open signup refused a stranger")
	}
	st := statusWith(t, s, cookie)
	if st.User == nil || st.User.Login != "bob" || st.User.Admin || st.User.Name != "Bob" {
		t.Fatalf("signed up as %+v", st.User)
	}
	if st.User.Quota != (api.Quota{CPUs: 4, MemoryMB: 8192, DiskGB: 100}) {
		t.Fatalf("quota %+v", st.User.Quota)
	}
	again, _ := signIn(t, s, "bob")
	if again == nil {
		t.Fatal("signing in again failed")
	}
	users, _ := s.store.Users(t.Context())
	if len(users) != 2 {
		t.Fatalf("%d users after signing in twice", len(users))
	}
}

func TestInviteSignupStillRefusesStrangers(t *testing.T) {
	newFakeGitHub(t, githubProfile{ID: 11, Login: "alice"}, githubProfile{ID: 22, Login: "bob"})
	s := newTestServer(t)
	withGitHubApp(t, s)
	signIn(t, s, "alice")
	if c, _ := signIn(t, s, "bob"); c != nil {
		t.Fatal("invite mode let a stranger in")
	}
	if _, err := s.store.UserByGitHubID(t.Context(), 22); err == nil {
		t.Fatal("invite mode created an account")
	}
}

func TestParseQuota(t *testing.T) {
	q, err := ParseQuota("cpus=4, memory=8,disk=100")
	if err != nil || q != (api.Quota{CPUs: 4, MemoryMB: 8192, DiskGB: 100}) {
		t.Fatalf("%+v %v", q, err)
	}
	if q, err := ParseQuota(""); err != nil || q != (api.Quota{}) {
		t.Fatalf("empty: %+v %v", q, err)
	}
	for _, bad := range []string{"cpus", "cpus=-1", "gpus=1", "memory=lots"} {
		if _, err := ParseQuota(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestInvitesGetTheServersDefaultQuotaUnlessTheAdminSetsOne(t *testing.T) {
	newFakeGitHub(t, githubProfile{ID: 11, Login: "alice"}, githubProfile{ID: 22, Login: "bob"}, githubProfile{ID: 33, Login: "carol"}, githubProfile{ID: 44, Login: "dave"})
	defaults := api.Quota{CPUs: 32, MemoryMB: 131072, DiskGB: 500}
	s := newServerWith(t, Config{DefaultQuota: defaults})
	withGitHubApp(t, s)
	alice, _ := signIn(t, s, "alice")
	page := decode[api.AdminUserPage](t, send(s, "GET", "/api/v1/admin/users", "", alice))
	if page.InviteQuota != defaults {
		t.Fatalf("invite quota offered %+v", page.InviteQuota)
	}
	added := decode[api.User](t, send(s, "POST", "/api/v1/users", `{"login":"bob"}`, alice))
	if added.Quota != defaults {
		t.Fatalf("bob got %+v", added.Quota)
	}
	added = decode[api.User](t, send(s, "POST", "/api/v1/users", `{"login":"carol","quota":{"cpus":2}}`, alice))
	if added.Quota != (api.Quota{CPUs: 2}) {
		t.Fatalf("carol got %+v", added.Quota)
	}
	s.cfg.DefaultQuota = api.Quota{}
	added = decode[api.User](t, send(s, "POST", "/api/v1/users", `{"login":"dave"}`, alice))
	if added.Quota != api.InviteQuota {
		t.Fatalf("without a server default dave got %+v", added.Quota)
	}
}

func TestOpenSignupStopsAtTheAccountLimitWithoutNamingIt(t *testing.T) {
	newFakeGitHub(t, githubProfile{ID: 11, Login: "alice"}, githubProfile{ID: 22, Login: "bob"}, githubProfile{ID: 33, Login: "carol"})
	s := newServerWith(t, Config{Signup: "open"})
	withGitHubApp(t, s)
	signIn(t, s, "alice")
	if err := s.store.SetSettingJSON(t.Context(), signupSettingKey, signupPolicy{Mode: "open", Limit: 2}); err != nil {
		t.Fatal(err)
	}
	if st := statusWith(t, s, nil); st.Signup != "open" {
		t.Fatalf("signup %q with room for one more", st.Signup)
	}
	if c, _ := signIn(t, s, "bob"); c == nil {
		t.Fatal("bob was refused while there was room")
	}
	if st := statusWith(t, s, nil); st.Signup != "invite" {
		t.Fatalf("signup %q once the limit is reached", st.Signup)
	}
	if c, _ := signIn(t, s, "carol"); c != nil {
		t.Fatal("carol got past the limit")
	}
	_, err := s.resolveSignIn(httptest.NewRequest("GET", "/auth/github/callback", nil), githubProfile{ID: 33, Login: "carol"})
	if !errors.Is(err, errSignupFull) || strings.ContainsAny(err.Error(), "0123456789") {
		t.Fatalf("refusal %v", err)
	}
	if n, _ := s.store.CountUsers(t.Context()); n != 2 {
		t.Fatalf("%d accounts", n)
	}
	if c, _ := signIn(t, s, "bob"); c == nil {
		t.Fatal("an existing member was refused at the limit")
	}
	addUser(t, s, "dave", false)
	if n, _ := s.store.CountUsers(t.Context()); n != 3 {
		t.Fatal("the limit stopped the admin from adding someone")
	}
}

func TestTheSignupSettingOverridesTheServerFlag(t *testing.T) {
	newFakeGitHub(t, githubProfile{ID: 11, Login: "alice"}, githubProfile{ID: 22, Login: "bob"})
	s := newTestServer(t)
	withGitHubApp(t, s)
	signIn(t, s, "alice")
	if st := statusWith(t, s, nil); st.Signup != "invite" {
		t.Fatalf("unset setting gave %q", st.Signup)
	}
	if err := s.store.SetSettingJSON(t.Context(), signupSettingKey, signupPolicy{Mode: "open"}); err != nil {
		t.Fatal(err)
	}
	if st := statusWith(t, s, nil); st.Signup != "open" {
		t.Fatalf("open setting gave %q", st.Signup)
	}
	if c, _ := signIn(t, s, "bob"); c == nil {
		t.Fatal("open setting without a limit refused a stranger")
	}

	flagOpen := newServerWith(t, Config{Signup: "open"})
	if err := flagOpen.store.SetSettingJSON(t.Context(), signupSettingKey, signupPolicy{Mode: "invite"}); err != nil {
		t.Fatal(err)
	}
	if st := statusWith(t, flagOpen, nil); st.Signup != "invite" {
		t.Fatalf("invite setting on an open server gave %q", st.Signup)
	}
}

func TestAdminsSetTheSignupModeAndLimit(t *testing.T) {
	s := newServerWith(t, Config{Signup: "invite"})
	admin := addUser(t, s, "admin", true)
	member := addUser(t, s, "alice", false)
	adminToken, memberToken := userToken(t, s, admin), userToken(t, s, member)

	overview := decode[api.AdminOverview](t, callBody(s, "GET", "/api/v1/admin/overview", adminToken, ""))
	if overview.Signup != (api.Signup{Mode: "invite", Accounts: 2}) {
		t.Fatalf("overview signup %+v", overview.Signup)
	}
	if got := callBody(s, "PUT", "/api/v1/admin/signup", memberToken, `{"mode":"open","limit":20}`); got.Code != http.StatusForbidden {
		t.Fatalf("member set signup: %d", got.Code)
	}
	for _, bad := range []string{`{"mode":"everyone"}`, `{"mode":"open","limit":-1}`, `not json`} {
		if got := callBody(s, "PUT", "/api/v1/admin/signup", adminToken, bad); got.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d", bad, got.Code)
		}
	}
	saved := decode[api.Signup](t, callBody(s, "PUT", "/api/v1/admin/signup", adminToken, `{"mode":"open","limit":20}`))
	if saved != (api.Signup{Mode: "open", Limit: 20, Accounts: 2}) {
		t.Fatalf("saved %+v", saved)
	}
	if st := statusWith(t, s, nil); st.Signup != "open" {
		t.Fatalf("status %q after opening", st.Signup)
	}
	overview = decode[api.AdminOverview](t, callBody(s, "GET", "/api/v1/admin/overview", adminToken, ""))
	if overview.Signup != saved {
		t.Fatalf("overview signup %+v", overview.Signup)
	}
	entries, err := s.store.Audit(t.Context(), store.AuditQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Action != "settings.signup" || entries[0].Details["mode"] != "open" || entries[0].Details["limit"] != float64(20) {
		t.Fatalf("audit %+v", entries)
	}
}
