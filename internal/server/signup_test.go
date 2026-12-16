package server

import (
	"net/http"
	"net/http/httptest"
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
