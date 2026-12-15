package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/api"
)

func restartTestServer(t *testing.T, s *Server) *Server {
	t.Helper()
	cfg := s.cfg
	s.Close()
	next, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { next.Close() })
	return next
}

func TestAppSignInSurvivesAServerRestart(t *testing.T) {
	s := newTestServer(t)
	f := newFakeApp(t)
	admin := addUser(t, s, "admin", true)
	addFakeApp(t, s, admin, f)
	q := authorizeFakeURL(t, s, admin, "")
	s = restartTestServer(t, s)
	target := "/api/v1/apps/callback?code=good-code&state=" + url.QueryEscape(q.Get("state"))
	rec := httptest.NewRecorder()
	s.handleAppCallback(rec, httptest.NewRequest(http.MethodGet, target, nil))
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "expired") {
		t.Fatalf("callback after restart: %d %s", rec.Code, rec.Body)
	}
	s = restartTestServer(t, s)
	again := httptest.NewRecorder()
	s.handleAppCallback(again, httptest.NewRequest(http.MethodGet, target, nil))
	if again.Code != http.StatusOK || !strings.Contains(again.Body.String(), "is connected") {
		t.Fatalf("repeated callback after restart: %d %s", again.Code, again.Body)
	}
}

func TestSlackInstallSurvivesARestartAndARepeatedCallback(t *testing.T) {
	newFakeSlack(t)
	s := newTestServer(t)
	admin := addUser(t, s, "admin", true)
	setupSlack(t, s, admin)
	start := httptest.NewRecorder()
	s.handleSlackInstall(start, withUser(httptest.NewRequest(http.MethodGet, "/api/v1/slack/install", nil), admin))
	loc, err := url.Parse(start.Header().Get("Location"))
	if start.Code != http.StatusFound || err != nil {
		t.Fatalf("install: %d %s", start.Code, start.Body)
	}
	state := loc.Query().Get("state")
	s = restartTestServer(t, s)
	target := "/api/v1/slack/callback?code=c&state=" + url.QueryEscape(state)
	rec := httptest.NewRecorder()
	s.handleSlackCallback(rec, httptest.NewRequest(http.MethodGet, target, nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "is in Beta") {
		t.Fatalf("callback after restart: %d %s", rec.Code, rec.Body)
	}
	again := httptest.NewRecorder()
	s.handleSlackCallback(again, httptest.NewRequest(http.MethodGet, target, nil))
	if again.Code != http.StatusOK || !strings.Contains(again.Body.String(), "is in Beta") {
		t.Fatalf("repeated callback: %d %s", again.Code, again.Body)
	}
	unknown := httptest.NewRecorder()
	s.handleSlackCallback(unknown, httptest.NewRequest(http.MethodGet, "/api/v1/slack/callback?code=c&state=nope", nil))
	if unknown.Code != http.StatusBadRequest || !strings.Contains(unknown.Body.String(), "expired") {
		t.Fatalf("unknown state: %d %s", unknown.Code, unknown.Body)
	}
}

func TestSlackInstallStartedFromSlackRestartsFromEnt(t *testing.T) {
	newFakeSlack(t)
	s := newTestServer(t)
	admin := addUser(t, s, "admin", true)
	member := addUser(t, s, "member", false)
	setupSlack(t, s, admin)
	target := "/api/v1/slack/oauth/callback?code=from-slack"
	rec := httptest.NewRecorder()
	s.handleSlackCallback(rec, withUserSession(t, s, httptest.NewRequest(http.MethodGet, target, nil), admin))
	if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), "/api/v1/slack/install?") {
		t.Fatalf("admin: %d %q %s", rec.Code, rec.Header().Get("Location"), rec.Body)
	}
	rec = httptest.NewRecorder()
	s.handleSlackCallback(rec, withUserSession(t, s, httptest.NewRequest(http.MethodGet, target, nil), member))
	if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), "/api/v1/slack/install?") {
		t.Fatalf("member: %d %q %s", rec.Code, rec.Header().Get("Location"), rec.Body)
	}
	rec = httptest.NewRecorder()
	s.handleSlackCallback(rec, httptest.NewRequest(http.MethodGet, target, nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("signed out: %d %s", rec.Code, rec.Body)
	}
}

func withUserSession(t *testing.T, s *Server, r *http.Request, u api.User) *http.Request {
	t.Helper()
	r.AddCookie(sessionFor(t, s, u))
	return r
}
