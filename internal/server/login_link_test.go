package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
)

func TestLoginLinksAreSingleUseAndExpire(t *testing.T) {
	var l loginLinks
	now := time.Now()
	l.issue("a", "u1", "", now)
	if link, ok := l.consume("a", now.Add(time.Second)); !ok || link.userID != "u1" || link.next != "/" {
		t.Fatal("fresh link rejected")
	}
	if _, ok := l.consume("a", now.Add(time.Second)); ok {
		t.Fatal("link accepted twice")
	}
	l.issue("b", "u1", "/settings", now)
	if _, ok := l.consume("b", now.Add(loginLinkTTL+time.Second)); ok {
		t.Fatal("expired link accepted")
	}
	if _, ok := l.consume("never-issued", now); ok {
		t.Fatal("unknown link accepted")
	}
}

func TestLoginLinkFlow(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()

	anonymous := httptest.NewRecorder()
	h.ServeHTTP(anonymous, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login-link", nil))
	if anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous request got %d", anonymous.Code)
	}

	admin := addUser(t, s, "admin", true)
	tok, err := s.newAPIToken(t.Context(), admin.ID, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login-link", nil)
	req.Header.Set("Authorization", "Bearer "+tok.Token)
	created := httptest.NewRecorder()
	h.ServeHTTP(created, req)
	if created.Code != http.StatusCreated {
		t.Fatalf("create got %d: %s", created.Code, created.Body)
	}
	body := created.Body.String()
	i := strings.Index(body, "/auth/link?code=")
	if i < 0 {
		t.Fatalf("no link in %s", body)
	}
	path := body[i : strings.Index(body[i:], `"`)+i]

	use := httptest.NewRecorder()
	typed := httptest.NewRequest(http.MethodGet, path, nil)
	typed.Header.Set("Sec-Fetch-Site", "none")
	h.ServeHTTP(use, typed)
	if use.Code != http.StatusSeeOther {
		t.Fatalf("first use got %d", use.Code)
	}
	cookies := use.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Name != secureSessionCookie {
		t.Fatalf("expected a session cookie, got %v", cookies)
	}

	probe := httptest.NewRequest(http.MethodGet, "/api/v1/sizes", nil)
	probe.AddCookie(cookies[0])
	if !s.authenticated(probe) {
		t.Fatal("session from login link is not valid")
	}
	if u, err := s.store.User(t.Context(), admin.ID); err != nil || u.LastLoginAt == nil {
		t.Fatalf("sign-in through a link was not recorded as the last sign-in: %+v %v", u.LastLoginAt, err)
	}

	again := httptest.NewRecorder()
	h.ServeHTTP(again, httptest.NewRequest(http.MethodGet, path, nil))
	if again.Code != http.StatusSeeOther || again.Header().Get("Location") != "/login?error=link_expired" {
		t.Fatalf("reuse got %d to %q", again.Code, again.Header().Get("Location"))
	}
	signedIn := httptest.NewRequest(http.MethodGet, path, nil)
	signedIn.AddCookie(cookies[0])
	reused := httptest.NewRecorder()
	h.ServeHTTP(reused, signedIn)
	if reused.Code != http.StatusSeeOther || reused.Header().Get("Location") != "/" {
		t.Fatalf("reuse while signed in got %d to %q", reused.Code, reused.Header().Get("Location"))
	}
}

func TestLoginLinkOpensTheRequestedPage(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()
	member := addUser(t, s, "member", false)
	tok, err := s.newAPIToken(t.Context(), member.ID, "ent for iPhone", nil)
	if err != nil {
		t.Fatal(err)
	}
	create := func(next string) (string, string) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login-link", strings.NewReader(`{"next":`+strconv.Quote(next)+`}`))
		req.Header.Set("Authorization", "Bearer "+tok.Token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create got %d: %s", rec.Code, rec.Body)
		}
		var link api.LoginLink
		if err := json.Unmarshal(rec.Body.Bytes(), &link); err != nil {
			t.Fatal(err)
		}
		return link.URL[strings.Index(link.URL, "/auth/link"):], link.Next
	}
	for _, tc := range []struct{ next, want string }{
		{"/sandboxes/box?tab=terminal", "/sandboxes/box?tab=terminal"},
		{"/settings/x/billing/billing", "/settings/x/billing/billing"},
		{"https://evil.example/", "/"},
		{"//evil.example/", "/"},
		{"/\\evil.example", "/"},
		{"", "/"},
	} {
		path, echoed := create(tc.next)
		if echoed != tc.want {
			t.Fatalf("next %q echoed as %q, want %q", tc.next, echoed, tc.want)
		}
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Sec-Fetch-Site", "none")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != tc.want {
			t.Fatalf("next %q went to %d %q, want %q", tc.next, rec.Code, rec.Header().Get("Location"), tc.want)
		}
	}
	path, _ := create("/routines")
	signedIn := httptest.NewRequest(http.MethodGet, path, nil)
	signedIn.AddCookie(sessionFor(t, s, member))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, signedIn)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/routines" {
		t.Fatalf("already signed in went to %d %q", rec.Code, rec.Header().Get("Location"))
	}
	bad := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login-link", strings.NewReader(`{"next":`))
	bad.Header.Set("Authorization", "Bearer "+tok.Token)
	badRec := httptest.NewRecorder()
	h.ServeHTTP(badRec, bad)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("broken body got %d", badRec.Code)
	}
}

func TestLoginLinkDoesNotSwapAnotherUsersSession(t *testing.T) {
	s := newTestServer(t)
	victim := addUser(t, s, "victim", false)
	attacker := addUser(t, s, "attacker", false)
	code := "attackercode"
	s.loginLinks.issue(hashToken(code), attacker.ID, "", time.Now())
	req := httptest.NewRequest(http.MethodGet, "/auth/link?code="+code, nil)
	req.AddCookie(sessionFor(t, s, victim))
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("a login link replaced a signed-in user's session: %d %v", rec.Code, rec.Result().Cookies())
	}
}

func TestLoginLinkFromAnotherSiteAsksFirst(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()
	attacker := addUser(t, s, "attacker", false)
	code := "attackercode"
	s.loginLinks.issue(hashToken(code), attacker.ID, "", time.Now())

	for _, site := range []string{"cross-site", "same-site", ""} {
		req := httptest.NewRequest(http.MethodGet, "/auth/link?code="+code, nil)
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || len(rec.Result().Cookies()) != 0 || !strings.Contains(rec.Body.String(), "Sign in as @attacker") || !strings.Contains(rec.Body.String(), `method="post"`) {
			t.Fatalf("%q navigation signed in without asking: %d %v", site, rec.Code, rec.Result().Cookies())
		}
	}

	for _, forged := range []map[string]string{
		{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"},
		{"Sec-Fetch-Site": "same-site", "Origin": "https://sbx-3000.ent.example.com"},
		{"Origin": "https://evil.example"},
		{},
	} {
		req := httptest.NewRequest(http.MethodPost, "/auth/link", strings.NewReader("code="+code))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for k, v := range forged {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden || len(rec.Result().Cookies()) != 0 {
			t.Fatalf("a forged confirmation %v signed in: %d", forged, rec.Code)
		}
	}

	confirm := httptest.NewRequest(http.MethodPost, "/auth/link", strings.NewReader("code="+code))
	confirm.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	confirm.Header.Set("Sec-Fetch-Site", "same-origin")
	confirm.Header.Set("Origin", "https://ent.example.com")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, confirm)
	cookies := rec.Result().Cookies()
	if rec.Code != http.StatusSeeOther || len(cookies) == 0 || cookies[0].Name != secureSessionCookie {
		t.Fatalf("confirmed sign-in failed: %d %v", rec.Code, cookies)
	}
	if _, ok := s.loginLinks.peek(hashToken(code), time.Now()); ok {
		t.Fatal("the link still works after the confirmed sign-in")
	}
}
