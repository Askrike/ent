package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/store"
)

func putClaudeToken(t *testing.T, s *Server, body string) api.ClaudeIntegration {
	t.Helper()
	rec := httptest.NewRecorder()
	s.handleSetClaude(rec, httptest.NewRequest("PUT", "/api/v1/integrations/claude", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("set claude: %d %s", rec.Code, rec.Body.String())
	}
	var integ api.ClaudeIntegration
	json.Unmarshal(rec.Body.Bytes(), &integ)
	return integ
}

func listClaudeAccounts(t *testing.T, s *Server) []api.ClaudeAccount {
	t.Helper()
	rec := httptest.NewRecorder()
	s.handleListClaudeAccounts(rec, httptest.NewRequest("GET", "/api/v1/integrations/claude/accounts?usage=0", nil))
	var out []api.ClaudeAccount
	json.Unmarshal(rec.Body.Bytes(), &out)
	return out
}

func TestClaudeAccountsAddSwitchRemove(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	first := putClaudeToken(t, s, `{"token":"sk-ant-oat01-first-account-token","label":"Personal"}`)
	second := putClaudeToken(t, s, `{"token":"sk-ant-oat01-second-account-token","label":"Work"}`)
	if first.ID == "" || second.ID == "" || first.ID == second.ID {
		t.Fatalf("accounts need distinct ids: %q %q", first.ID, second.ID)
	}
	if active, _ := s.activeClaude(ctx); active.ID != first.ID {
		t.Fatalf("the first account should stay active, got %q", active.Label)
	}
	again := putClaudeToken(t, s, `{"token":"sk-ant-oat01-second-account-token"}`)
	if again.ID != second.ID || again.Label != "Work" {
		t.Fatalf("re-adding a token should update its account, got %+v", again)
	}
	if n := len(listClaudeAccounts(t, s)); n != 2 {
		t.Fatalf("want 2 accounts, got %d", n)
	}

	req := httptest.NewRequest("POST", "/", nil)
	req.SetPathValue("id", second.ID)
	rec := httptest.NewRecorder()
	s.handleActivateClaudeAccount(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("activate: %d %s", rec.Code, rec.Body.String())
	}
	cfg, err := s.buildConfigure(ctx, store.SandboxRecord{ID: "sb", Name: "sb"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Env["CLAUDE_CODE_OAUTH_TOKEN"] != "sk-ant-oat01-second-account-token" {
		t.Fatalf("sandboxes should get the active account's token, got %q", cfg.Env["CLAUDE_CODE_OAUTH_TOKEN"])
	}

	req = httptest.NewRequest("PATCH", "/", strings.NewReader(`{"label":"Work Max"}`))
	req.SetPathValue("id", second.ID)
	rec = httptest.NewRecorder()
	s.handleUpdateClaudeAccount(rec, req)
	if accounts := listClaudeAccounts(t, s); accounts[1].Label != "Work Max" || !accounts[1].Active {
		t.Fatalf("rename failed: %+v", accounts)
	}

	req = httptest.NewRequest("DELETE", "/", nil)
	req.SetPathValue("id", second.ID)
	rec = httptest.NewRecorder()
	s.handleDeleteClaudeAccount(rec, req)
	if active, _ := s.activeClaude(ctx); active.ID != first.ID {
		t.Fatalf("removing the active account should fall back to the next one, got %+v", active)
	}

	req = httptest.NewRequest("POST", "/", nil)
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
	s.store.SetSettingJSON(ctx, legacyClaudeSetting, map[string]any{"token": "sk-ant-oat01-legacy-token-value", "kind": "oauth", "account": "me@example.com"})
	active, ok := s.activeClaude(ctx)
	if !ok || active.Account != "me@example.com" || active.ID == "" {
		t.Fatalf("legacy account not migrated: %+v", active)
	}
	putClaudeToken(t, s, `{"token":"sk-ant-oat01-another-token-value"}`)
	if found, _ := s.store.SettingJSON(ctx, legacyClaudeSetting, &map[string]any{}); found {
		t.Fatal("the legacy setting should be gone once accounts are saved")
	}
	if accounts := listClaudeAccounts(t, s); len(accounts) != 2 || accounts[0].Account != "me@example.com" || !accounts[0].Active {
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
