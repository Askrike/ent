package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
)

func usageAt(percent float64) api.ClaudeUsage {
	return api.ClaudeUsage{CheckedAt: time.Now(), Status: claudeStatusFromWindows([]api.ClaudeUsageWindow{{Utilization: percent}}), Windows: []api.ClaudeUsageWindow{
		{Name: "five_hour", Label: "Current session (5h)", Utilization: percent},
		{Name: "seven_day", Label: "Weekly, all models", Utilization: percent / 2},
	}}
}

func TestChooseClaudeAccount(t *testing.T) {
	set := claudeAccountSet{Active: "a", Accounts: []claudeSecret{{ID: "a"}, {ID: "b"}, {ID: "c"}}}
	signedOut := api.ClaudeUsage{Status: "unauthorized"}
	unknown := api.ClaudeUsage{Error: "could not reach Claude"}
	cases := []struct {
		name  string
		loads map[string]api.ClaudeUsage
		want  string
	}{
		{"active has room", map[string]api.ClaudeUsage{"a": usageAt(60), "b": usageAt(0), "c": usageAt(0)}, ""},
		{"active near its limit goes to the next in the list", map[string]api.ClaudeUsage{"a": usageAt(92), "b": usageAt(40), "c": usageAt(10)}, "b"},
		{"the next one past the threshold is skipped", map[string]api.ClaudeUsage{"a": usageAt(92), "b": usageAt(90), "c": usageAt(60)}, "c"},
		{"active at its limit takes the next still under it", map[string]api.ClaudeUsage{"a": usageAt(100), "b": usageAt(97), "c": usageAt(95)}, "b"},
		{"others barely better stay put", map[string]api.ClaudeUsage{"a": usageAt(93), "b": usageAt(91), "c": usageAt(95)}, ""},
		{"active signed out takes any usable account", map[string]api.ClaudeUsage{"a": signedOut, "b": usageAt(99), "c": signedOut}, "b"},
		{"unknown usage of the active account changes nothing", map[string]api.ClaudeUsage{"a": unknown, "b": usageAt(0), "c": usageAt(0)}, ""},
		{"accounts without usage are never chosen", map[string]api.ClaudeUsage{"a": usageAt(95), "b": unknown, "c": signedOut}, ""},
		{"rejected without windows counts as full", map[string]api.ClaudeUsage{"a": {Status: "rejected"}, "b": usageAt(50)}, "b"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			loads := map[string]claudeLoad{}
			for id, usage := range tc.loads {
				loads[id] = claudeLoadOf(usage)
			}
			choice, ok := chooseClaudeAccount(set, loads)
			if got := map[bool]string{true: choice.to}[ok]; got != tc.want {
				t.Fatalf("switch to %q, want %q (reason %q)", got, tc.want, choice.reason)
			}
		})
	}
}

func TestChooseClaudeAccountWrapsRound(t *testing.T) {
	set := claudeAccountSet{Active: "c", Accounts: []claudeSecret{{ID: "a"}, {ID: "b"}, {ID: "c"}}}
	loads := map[string]claudeLoad{"a": claudeLoadOf(usageAt(50)), "b": claudeLoadOf(usageAt(0)), "c": claudeLoadOf(usageAt(95))}
	if choice, ok := chooseClaudeAccount(set, loads); !ok || choice.to != "a" {
		t.Fatalf("the last account should hand over to the first, got %q", choice.to)
	}
	set.Active = "b"
	loads["b"], loads["c"] = claudeLoadOf(usageAt(95)), claudeLoadOf(usageAt(0))
	if choice, ok := chooseClaudeAccount(set, loads); !ok || choice.to != "c" {
		t.Fatalf("the account below the active one comes first, got %q", choice.to)
	}
}

func TestMoveClaudeAccount(t *testing.T) {
	s := newTestServer(t)
	u := addUser(t, s, "me", true)
	putClaudeToken(t, s, u, `{"token":"sk-ant-oat01-first-account-token","label":"One"}`)
	putClaudeToken(t, s, u, `{"token":"sk-ant-oat01-second-account-token","label":"Two"}`)
	third := putClaudeToken(t, s, u, `{"token":"sk-ant-oat01-third-account-token","label":"Three"}`)
	order := func() string {
		var labels []string
		for _, a := range listClaudeAccounts(t, s, u) {
			labels = append(labels, a.Label)
		}
		return strings.Join(labels, ",")
	}
	move := func(id string, position int) {
		req := withUser(httptest.NewRequest(http.MethodPatch, "/", strings.NewReader(fmt.Sprintf(`{"position":%d}`, position))), u)
		req.SetPathValue("id", id)
		rec := httptest.NewRecorder()
		s.handleUpdateClaudeAccount(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("move: %d %s", rec.Code, rec.Body.String())
		}
	}
	move(third.ID, 1)
	if got := order(); got != "Three,One,Two" {
		t.Fatalf("order %s", got)
	}
	move(third.ID, 9)
	if got := order(); got != "One,Two,Three" {
		t.Fatalf("a position past the end should move it last, order %s", got)
	}
	move(third.ID, 2)
	if got := order(); got != "One,Three,Two" {
		t.Fatalf("order %s", got)
	}
	if a, _ := s.activeClaude(context.Background(), u.ID); a.Label != "One" {
		t.Fatalf("moving must not change the account in use, got %q", a.Label)
	}
}

func TestClaudeAutoSwitchMovesOffAnAccountNearItsLimit(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	u := addUser(t, s, "me", true)
	var mu sync.Mutex
	usage := map[string]float64{"sk-ant-oat01-first-account-token": 95, "sk-ant-oat01-second-account-token": 20}
	s.claudeUsage = claudeUsageCache{fetch: func(ctx context.Context, token string) api.ClaudeUsage {
		mu.Lock()
		defer mu.Unlock()
		return usageAt(usage[token])
	}}
	first := putClaudeToken(t, s, u, `{"token":"sk-ant-oat01-first-account-token","label":"Personal"}`)
	second := putClaudeToken(t, s, u, `{"token":"sk-ant-oat01-second-account-token","label":"Work"}`)

	s.balanceUserClaude(ctx, u.ID)
	if active, _ := s.activeClaude(ctx, u.ID); active.ID != first.ID {
		t.Fatalf("auto-switch is off by default, yet the active account became %q", active.Label)
	}

	rec := httptest.NewRecorder()
	s.handleSetClaudeAutoSwitch(rec, withUser(httptest.NewRequest(http.MethodPut, "/api/v1/integrations/claude/auto-switch", strings.NewReader(`{"enabled":true}`)), u))
	if rec.Code != http.StatusOK {
		t.Fatalf("enable auto-switch: %d %s", rec.Code, rec.Body.String())
	}
	s.balanceUserClaude(ctx, u.ID)
	set, _ := s.claudeAccounts(ctx, u.ID)
	if set.Active != second.ID {
		t.Fatalf("want a switch to Work, active is %q", set.Active)
	}
	last := set.autoSwitchSettings().LastSwitch
	if last == nil || last.From != first.ID || last.To != second.ID || !strings.Contains(last.Reason, "95%") {
		t.Fatalf("the switch should be recorded with its reason, got %+v", last)
	}

	mu.Lock()
	usage["sk-ant-oat01-second-account-token"] = 60
	mu.Unlock()
	s.claudeUsage.forget(second.ID)
	s.balanceUserClaude(ctx, u.ID)
	if active, _ := s.activeClaude(ctx, u.ID); active.ID != second.ID {
		t.Fatalf("an account with room left must not be switched away from, active is %q", active.Label)
	}

	s.changeClaudeAccounts(ctx, u.ID, func(set *claudeAccountSet) error { return nil })
	if !s.mustClaudeAccounts(t, u.ID).AutoSwitch {
		t.Fatal("saving the accounts must keep auto-switch on")
	}
	del := withUser(httptest.NewRequest(http.MethodDelete, "/", nil), u)
	del.SetPathValue("id", first.ID)
	s.handleDeleteClaudeAccount(httptest.NewRecorder(), del)
	if s.mustClaudeAccounts(t, u.ID).autoSwitchSettings().LastSwitch != nil {
		t.Fatal("a switch from a removed account should no longer be shown")
	}
}

func (s *Server) mustClaudeAccounts(t *testing.T, userID string) claudeAccountSet {
	t.Helper()
	set, err := s.claudeAccounts(context.Background(), userID)
	if err != nil {
		t.Fatal(err)
	}
	return set
}
