package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/anforsm/bat.dev/internal/api"
)

func TestInviteSignsInOnceAndScriptCarriesIt(t *testing.T) {
	s := newTestServer(t)
	admin := addUser(t, s, "root", true)
	alice := addUser(t, s, "alice", false)
	adminToken := userToken(t, s, admin)

	if rec := callBody(s, "POST", "/api/v1/users/"+alice.ID+"/invite", userToken(t, s, alice), ""); rec.Code != http.StatusForbidden {
		t.Fatalf("a member made an invite: %d %s", rec.Code, rec.Body)
	}
	rec := callBody(s, "POST", "/api/v1/users/"+alice.ID+"/invite", adminToken, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create invite: %d %s", rec.Code, rec.Body)
	}
	invite := decode[api.Invite](t, rec)
	code := strings.TrimPrefix(invite.URL, "https://bat.example.com/join/")
	if invite.Command != "curl -fsSL "+invite.URL+" | sh" || code == "" || invite.Login != "alice" {
		t.Fatalf("invite %+v", invite)
	}

	script := callBody(s, "GET", "/join/"+code, "", "").Body.String()
	if !strings.Contains(script, `BAT_INVITE="`+code+`"`) || !strings.Contains(script, `BAT_URL="https://bat.example.com"`) || !strings.Contains(script, "bat\" setup") {
		t.Fatalf("join script does not carry the invite:\n%s", script)
	}
	if plain := callBody(s, "GET", "/install-cli.sh", "", "").Body.String(); !strings.Contains(plain, `BAT_INVITE=""`) {
		t.Fatalf("the plain install script leaked a placeholder:\n%s", plain)
	}

	rec = callBody(s, "POST", "/api/v1/auth/invite", "", `{"code":"`+code+`","name":"CLI on laptop"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("redeem: %d %s", rec.Code, rec.Body)
	}
	redeemed := decode[api.RedeemedInvite](t, rec)
	if redeemed.Login != "alice" || !strings.HasPrefix(redeemed.Token, "bat_") {
		t.Fatalf("redeemed %+v", redeemed)
	}
	if me := decode[api.User](t, callBody(s, "GET", "/api/v1/me", redeemed.Token, "")); me.ID != alice.ID || me.LastLoginAt == nil {
		t.Fatalf("the invite token belongs to %+v, or redeeming it did not count as signing in", me)
	}

	if rec := callBody(s, "POST", "/api/v1/auth/invite", "", `{"code":"`+code+`"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("an invite worked twice: %d", rec.Code)
	}
	if again := callBody(s, "GET", "/join/"+code, "", "").Body.String(); !strings.Contains(again, "already used or has expired") || strings.Contains(again, code) {
		t.Fatalf("a used invite still serves the installer:\n%s", again)
	}
}

func TestNewInviteReplacesTheOldOne(t *testing.T) {
	s := newTestServer(t)
	admin := addUser(t, s, "root", true)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, admin)
	first := decode[api.Invite](t, callBody(s, "POST", "/api/v1/users/"+alice.ID+"/invite", token, ""))
	second := decode[api.Invite](t, callBody(s, "POST", "/api/v1/users/"+alice.ID+"/invite", token, ""))
	oldCode := strings.TrimPrefix(first.URL, "https://bat.example.com/join/")
	newCode := strings.TrimPrefix(second.URL, "https://bat.example.com/join/")
	if rec := callBody(s, "POST", "/api/v1/auth/invite", "", `{"code":"`+oldCode+`"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("the replaced invite still works: %d", rec.Code)
	}
	if rec := callBody(s, "DELETE", "/api/v1/users/"+alice.ID, token, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete user: %d %s", rec.Code, rec.Body)
	}
	if rec := callBody(s, "POST", "/api/v1/auth/invite", "", `{"code":"`+newCode+`"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("an invite outlived its user: %d", rec.Code)
	}
}

func TestClaudeShortLinkRedirectsToTheAuthorizePage(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	start := decode[api.ClaudeLoginStart](t, callBody(s, "POST", "/api/v1/integrations/claude/login", userToken(t, s, alice), ""))
	if start.ShortURL != "https://bat.example.com/auth/claude/"+start.State {
		t.Fatalf("short url %q", start.ShortURL)
	}
	rec := callBody(s, "GET", "/auth/claude/"+start.State, "", "")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != start.URL {
		t.Fatalf("redirect %d to %q, want %q", rec.Code, rec.Header().Get("Location"), start.URL)
	}
	if rec := callBody(s, "GET", "/auth/claude/nope", "", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("an unknown state redirected: %d", rec.Code)
	}
}
