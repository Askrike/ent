package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/store"
)

func putClaudeToken(t *testing.T, s *Server, u api.User, body string) api.ClaudeIntegration {
	t.Helper()
	rec := httptest.NewRecorder()
	s.handleSetClaude(rec, withUser(httptest.NewRequest("PUT", "/api/v1/integrations/claude", strings.NewReader(body)), u))
	if rec.Code != http.StatusOK {
		t.Fatalf("set claude: %d %s", rec.Code, rec.Body.String())
	}
	var integ api.ClaudeIntegration
	json.Unmarshal(rec.Body.Bytes(), &integ)
	return integ
}

func listClaudeAccounts(t *testing.T, s *Server, u api.User) []api.ClaudeAccount {
	t.Helper()
	rec := httptest.NewRecorder()
	s.handleListClaudeAccounts(rec, withUser(httptest.NewRequest("GET", "/api/v1/integrations/claude/accounts?usage=0", nil), u))
	var out []api.ClaudeAccount
	json.Unmarshal(rec.Body.Bytes(), &out)
	return out
}

func TestClaudeAccountsAddSwitchRemove(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	u := addUser(t, s, "me", true)
	first := putClaudeToken(t, s, u, `{"token":"sk-ant-oat01-first-account-token","label":"Personal"}`)
	second := putClaudeToken(t, s, u, `{"token":"sk-ant-oat01-second-account-token","label":"Work"}`)
	if first.ID == "" || second.ID == "" || first.ID == second.ID {
		t.Fatalf("accounts need distinct ids: %q %q", first.ID, second.ID)
	}
	if active, _ := s.activeClaude(ctx, u.ID); active.ID != first.ID {
		t.Fatalf("the first account should stay active, got %q", active.Label)
	}
	again := putClaudeToken(t, s, u, `{"token":"sk-ant-oat01-second-account-token"}`)
	if again.ID != second.ID || again.Label != "Work" {
		t.Fatalf("re-adding a token should update its account, got %+v", again)
	}
	if n := len(listClaudeAccounts(t, s, u)); n != 2 {
		t.Fatalf("want 2 accounts, got %d", n)
	}

	req := withUser(httptest.NewRequest("POST", "/", nil), u)
	req.SetPathValue("id", second.ID)
	rec := httptest.NewRecorder()
	s.handleActivateClaudeAccount(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("activate: %d %s", rec.Code, rec.Body.String())
	}
	cfg, err := s.buildConfigure(ctx, store.SandboxRecord{Sandbox: api.Sandbox{ID: "sb", Name: "sb", UserID: u.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, pinned := cfg.Env["CLAUDE_CODE_OAUTH_TOKEN"]; pinned {
		t.Fatal("the token must not be pinned in the environment, or running sessions cannot switch")
	}
	var creds claudeCredentialFile
	var token string
	for _, f := range cfg.Files {
		switch f.Path {
		case sandboxClaudeCredentials:
			json.Unmarshal(f.Content, &creds)
		case sandboxClaudeToken:
			token = string(f.Content)
		}
	}
	if creds.ClaudeAiOauth.AccessToken != "sk-ant-oat01-second-account-token" || token != creds.ClaudeAiOauth.AccessToken || creds.ClaudeAiOauth.ExpiresAt <= time.Now().UnixMilli() {
		t.Fatalf("sandboxes should get the active account's credentials, got %+v and %q", creds, token)
	}

	req = withUser(httptest.NewRequest("PATCH", "/", strings.NewReader(`{"label":"Work Max"}`)), u)
	req.SetPathValue("id", second.ID)
	rec = httptest.NewRecorder()
	s.handleUpdateClaudeAccount(rec, req)
	if accounts := listClaudeAccounts(t, s, u); accounts[1].Label != "Work Max" || !accounts[1].Active {
		t.Fatalf("rename failed: %+v", accounts)
	}

	req = withUser(httptest.NewRequest("DELETE", "/", nil), u)
	req.SetPathValue("id", second.ID)
	rec = httptest.NewRecorder()
	s.handleDeleteClaudeAccount(rec, req)
	if active, _ := s.activeClaude(ctx, u.ID); active.ID != first.ID {
		t.Fatalf("removing the active account should fall back to the next one, got %+v", active)
	}

	req = withUser(httptest.NewRequest("POST", "/", nil), u)
	req.SetPathValue("id", "missing")
	rec = httptest.NewRecorder()
	s.handleActivateClaudeAccount(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown account should 404, got %d", rec.Code)
	}
}

func TestClaudeAccountsMigrateLegacySetting(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	u := addUser(t, s, "me", true)
	s.store.SetSettingJSON(ctx, store.UserSettingKey(u.ID, legacyClaudeSetting), map[string]any{"token": "sk-ant-oat01-legacy-token-value", "kind": "oauth", "account": "me@example.com"})
	active, ok := s.activeClaude(ctx, u.ID)
	if !ok || active.Account != "me@example.com" || active.ID == "" {
		t.Fatalf("legacy account not migrated: %+v", active)
	}
	if again, _ := s.activeClaude(ctx, u.ID); again.ID != active.ID {
		t.Fatalf("a migrated account needs the same id on every read, got %q then %q", active.ID, again.ID)
	}
	req := withUser(httptest.NewRequest("POST", "/", nil), u)
	req.SetPathValue("id", active.ID)
	rec := httptest.NewRecorder()
	s.handleActivateClaudeAccount(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("activating a migrated account by id: %d %s", rec.Code, rec.Body.String())
	}
	putClaudeToken(t, s, u, `{"token":"sk-ant-oat01-another-token-value"}`)
	if found, _ := s.store.SettingJSON(ctx, store.UserSettingKey(u.ID, legacyClaudeSetting), &map[string]any{}); found {
		t.Fatal("the legacy setting should be gone once accounts are saved")
	}
	if accounts := listClaudeAccounts(t, s, u); len(accounts) != 2 || accounts[0].Account != "me@example.com" || !accounts[0].Active {
		t.Fatalf("unexpected accounts after migration: %+v", accounts)
	}
}

func TestClaudeUsageFromEndpoint(t *testing.T) {
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/oauth/usage" || r.Header.Get("Authorization") != "Bearer tok" || r.Header.Get("anthropic-beta") != claudeOAuthBeta {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Write([]byte(`{"seven_day":{"utilization":85,"resets_at":"2026-12-10T08:00:00+00:00"},"five_hour":{"utilization":12.5,"resets_at":"2026-12-07T20:00:00.123+00:00"},"seven_day_opus":null,"extra_usage":{"is_enabled":false,"utilization":3}}`))
	}))
	defer fake.Close()
	t.Setenv("BAT_CLAUDE_API_URL", fake.URL)
	usage := fetchClaudeUsage(context.Background(), "tok")
	if usage.Error != "" || len(usage.Windows) != 2 {
		t.Fatalf("unexpected usage %+v", usage)
	}
	if usage.Windows[0].Name != "five_hour" || usage.Windows[0].Utilization != 12.5 || usage.Windows[0].ResetsAt == nil {
		t.Fatalf("session window wrong: %+v", usage.Windows[0])
	}
	if usage.Windows[1].Name != "seven_day" || usage.Status != "allowed_warning" {
		t.Fatalf("weekly window wrong: %+v status %q", usage.Windows[1], usage.Status)
	}
}

func TestClaudeUsageFallsBackToRateLimitHeaders(t *testing.T) {
	var probes int
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/oauth/usage" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		probes++
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if body["max_tokens"].(float64) != 1 {
			t.Errorf("probe should ask for one token, got %v", body["max_tokens"])
		}
		w.Header().Set("Anthropic-Ratelimit-Unified-Status", "rejected")
		w.Header().Set("Anthropic-Ratelimit-Unified-5h-Utilization", "1.0")
		w.Header().Set("Anthropic-Ratelimit-Unified-5h-Reset", "1765137600")
		w.Header().Set("Anthropic-Ratelimit-Unified-7d-Utilization", "0.42")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer fake.Close()
	t.Setenv("BAT_CLAUDE_API_URL", fake.URL)
	usage := fetchClaudeUsage(context.Background(), "tok")
	if probes != 1 || usage.Status != "rejected" || len(usage.Windows) != 2 {
		t.Fatalf("unexpected usage %+v after %d probes", usage, probes)
	}
	if usage.Windows[0].Name != "5h" || usage.Windows[0].Utilization != 100 || !usage.Windows[0].ResetsAt.Equal(time.Unix(1765137600, 0)) {
		t.Fatalf("session window wrong: %+v", usage.Windows[0])
	}
	if usage.Windows[1].Name != "7d" || usage.Windows[1].Utilization != 42 {
		t.Fatalf("weekly window wrong: %+v", usage.Windows[1])
	}
}

func TestClaudeUsageUnauthorized(t *testing.T) {
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer fake.Close()
	t.Setenv("BAT_CLAUDE_API_URL", fake.URL)
	usage := fetchClaudeUsage(context.Background(), "tok")
	if usage.Status != "unauthorized" || usage.Error == "" {
		t.Fatalf("unexpected usage %+v", usage)
	}
}

func TestClaudeUsageCache(t *testing.T) {
	calls := 0
	c := claudeUsageCache{fetch: func(ctx context.Context, token string) api.ClaudeUsage {
		calls++
		return api.ClaudeUsage{CheckedAt: time.Now()}
	}}
	acct := claudeSecret{ID: "a", Token: "sk-ant-oat01-token-number-one"}
	c.get(context.Background(), acct, false)
	c.get(context.Background(), acct, true)
	if calls != 1 {
		t.Fatalf("refresh within the minimum interval should be served from cache, got %d calls", calls)
	}
	acct.Token = "sk-ant-oat01-token-number-two"
	c.get(context.Background(), acct, false)
	if calls != 2 {
		t.Fatalf("a new token should be fetched again, got %d calls", calls)
	}
}

func TestClaudeCredentialSyncScript(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to hand the credentials file to another user")
	}
	owner := os.Getenv("BAT_TEST_SANDBOX_USER")
	if owner == "" {
		t.Skip("set BAT_TEST_SANDBOX_USER to an unprivileged user to run")
	}
	dir := t.TempDir()
	paths := claudeSyncPaths{
		Credentials: filepath.Join(dir, "etc", "credentials.json"),
		Token:       filepath.Join(dir, "etc", "token"),
		Applied:     filepath.Join(dir, "etc", "token.applied"),
		Home:        filepath.Join(dir, "home"),
		Owner:       owner,
	}
	os.MkdirAll(filepath.Join(dir, "etc"), 0o700)
	os.MkdirAll(paths.Home, 0o755)
	dst := filepath.Join(paths.Home, ".claude", ".credentials.json")
	activate := func(token string) {
		os.WriteFile(paths.Credentials, []byte(`{"claudeAiOauth":{"accessToken":"`+token+`"}}`), 0o600)
		os.WriteFile(paths.Token, []byte(token), 0o600)
	}
	sync := func() string {
		out, err := exec.Command("/bin/bash", "-c", paths.script()).CombinedOutput()
		if err != nil {
			t.Fatalf("sync failed: %v\n%s", err, out)
		}
		b, _ := os.ReadFile(dst)
		return string(b)
	}

	activate("tok-a")
	if got := sync(); !strings.Contains(got, "tok-a") {
		t.Fatalf("first sync should write the active account, got %q", got)
	}
	activate("tok-b")
	if got := sync(); !strings.Contains(got, "tok-b") {
		t.Fatalf("switching should rewrite the file, got %q", got)
	}
	os.WriteFile(dst, []byte(`{"claudeAiOauth":{"accessToken":"tok-b","subscriptionType":"max"}}`), 0o600)
	activate("tok-c")
	if got := sync(); !strings.Contains(got, "tok-c") {
		t.Fatalf("a file Claude Code rewrote around our token is still ours to switch, got %q", got)
	}
	own := `{"claudeAiOauth":{"accessToken":"own-login","refreshToken":"r"}}`
	os.WriteFile(dst, []byte(own), 0o600)
	activate("tok-d")
	if got := sync(); got != own {
		t.Fatalf("a /login made inside the sandbox must be kept, got %q", got)
	}
	os.Remove(dst)
	if got := sync(); !strings.Contains(got, "tok-d") {
		t.Fatalf("after that login is gone the active account applies again, got %q", got)
	}
	os.Remove(paths.Credentials)
	os.Remove(paths.Token)
	if got := sync(); got != "" {
		t.Fatalf("removing every account should sign the sandbox out, got %q", got)
	}
}

func TestSandboxSignedOutWithoutClaudeAccount(t *testing.T) {
	removed := map[string]bool{}
	for _, f := range claudeCredentialFiles(claudeSecret{}) {
		removed[f.Path] = f.Remove
	}
	if !removed[sandboxClaudeCredentials] || !removed[sandboxClaudeToken] {
		t.Fatalf("without an account the credentials should be removed, got %v", removed)
	}
}
