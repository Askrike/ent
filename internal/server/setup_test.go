package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/api"
)

func TestSetupNeedsTheLinkTheServerPrinted(t *testing.T) {
	s := newTestServer(t)
	for _, body := range []string{`{}`, `{"token":"guess"}`} {
		if rec := send(s, "POST", "/api/v1/integrations/github/manifest", body, nil); rec.Code != http.StatusForbidden {
			t.Fatalf("manifest with %s: %d", body, rec.Code)
		}
	}
	link, err := url.Parse(s.setupLink())
	if err != nil || link.Host != "ent.example.com" || link.Path != "/setup" {
		t.Fatalf("setup link: %s", s.setupLink())
	}
	if rec := send(s, "POST", "/api/v1/integrations/github/manifest", `{"token":"`+link.Query().Get("token")+`"}`, nil); rec.Code != http.StatusOK {
		t.Fatalf("manifest with the printed token: %d %s", rec.Code, rec.Body)
	}
}

func setupClaim(t *testing.T, s *Server) *http.Cookie {
	rec := httptest.NewRecorder()
	s.grantSetupClaim(rec)
	for _, c := range rec.Result().Cookies() {
		if c.Name == setupClaimCookie {
			return c
		}
	}
	t.Fatal("no setup claim cookie")
	return nil
}

func TestOrganizationAppAdminIsWhoeverFinishedSetup(t *testing.T) {
	s := newTestServer(t)
	newFakeGitHub(t, githubProfile{ID: 11, Login: "alice"}, githubProfile{ID: 33, Login: "mallory"})
	if err := s.store.SetSettingJSON(t.Context(), "github", githubApp{AppID: 1, Slug: "bat-test", ClientID: "cid", ClientSecret: "secret", Owner: "acme", OwnerID: 500, OwnerType: "Organization"}); err != nil {
		t.Fatal(err)
	}
	if cookie, next := signIn(t, s, "mallory"); cookie != nil || !strings.HasPrefix(next, "/login?error=") {
		t.Fatalf("a stranger claimed the admin role: %v %s", cookie, next)
	}
	alice, _ := signIn(t, s, "alice", setupClaim(t, s))
	if alice == nil || !statusWith(t, s, alice).User.Admin {
		t.Fatal("the person who set the server up did not become admin")
	}
}

func TestPersonalAppOwnerClaimsAdminWithoutTheCookie(t *testing.T) {
	s := newTestServer(t)
	newFakeGitHub(t, githubProfile{ID: 11, Login: "alice"}, githubProfile{ID: 33, Login: "mallory"})
	withGitHubApp(t, s)
	if cookie, _ := signIn(t, s, "mallory"); cookie != nil {
		t.Fatal("a stranger claimed the admin role")
	}
	if alice, _ := signIn(t, s, "alice"); alice == nil {
		t.Fatal("the app's owner could not claim the admin role")
	}
}

func TestReturnFromInstallingTheAppSignsTheSetterUpStraightIn(t *testing.T) {
	s := newTestServer(t)
	withGitHubApp(t, s)
	req := httptest.NewRequest("GET", "/api/v1/integrations/github/setup?installation_id=1&setup_action=install", nil)
	req.AddCookie(setupClaim(t, s))
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if loc := rec.Header().Get("Location"); loc != "https://ent.example.com/auth/github?next=%2Fsandboxes" {
		t.Fatalf("with the claim: %d %s", rec.Code, loc)
	}
	rec = send(s, "GET", "/api/v1/integrations/github/setup?installation_id=1&setup_action=install", "", nil)
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "/login?next=") {
		t.Fatalf("without the claim: %s", loc)
	}
}

func TestSetupLinkAndJoinCommandFromTheCommandLine(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{BaseURL: "https://ent.example.com/", DataDir: dir}
	link, err := SetupLink(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if link != s.setupLink() {
		t.Fatalf("offline link %s, server link %s", link, s.setupLink())
	}
	command, err := WorkerJoinCommand(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(command, "export BAT_JOIN_TOKEN=batjoin_") || !strings.HasSuffix(command, "; curl -fsSL https://ent.example.com/install.sh | sudo --preserve-env=BAT_JOIN_TOKEN sh -s --") {
		t.Fatalf("join command: %s", command)
	}
	if strings.Contains(command, "--token") {
		t.Fatalf("join command passes the token as an argument: %s", command)
	}
	token := strings.TrimPrefix(command[:strings.Index(command, ";")], "export BAT_JOIN_TOKEN=")
	if err := s.store.ConsumeJoinToken(t.Context(), hashToken(token), "node_test"); err != nil {
		t.Fatalf("join token from the command line does not register: %v", err)
	}
	withGitHubApp(t, s)
	if err := s.store.CreateUser(t.Context(), api.User{ID: "u1", Login: "alice", Admin: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := SetupLink(t.Context(), cfg); err == nil {
		t.Fatal("setup link offered for a server that is already set up")
	}
}
