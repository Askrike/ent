package server

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
)

func hostPrivatePort(t *testing.T, s *Server, token, id string, port int) string {
	t.Helper()
	req := httptest.NewRequest("POST", "/api/v1/sandboxes/"+id+"/ports", strings.NewReader(`{"port":`+strconv.Itoa(port)+`}`))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("host port: %d %s", rec.Code, rec.Body)
	}
	var p api.Port
	json.NewDecoder(rec.Body).Decode(&p)
	return p.URL
}

func portURL(t *testing.T, s *Server, token, id string, port int) string {
	t.Helper()
	rec := call(s, "POST", "/api/v1/sandboxes/"+id+"/ports/"+strconv.Itoa(port)+"/url", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("port url: %d %s", rec.Code, rec.Body)
	}
	var au api.AccessURL
	json.NewDecoder(rec.Body).Decode(&au)
	return au.URL
}

func openPreview(t *testing.T, s *Server, link string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", u.RequestURI(), nil)
	req.Host = u.Host
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func previewCookieFrom(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == securePreviewCookie {
			return c
		}
	}
	t.Fatal("no preview cookie was set")
	return nil
}

func TestUnhostingAPortRevokesItsSignedLinks(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	sb := runningSandbox(t, s, alice, "node1")

	link := hostPrivatePort(t, s, token, sb.ID, 8000)
	first := openPreview(t, s, link)
	if first.Code != http.StatusFound {
		t.Fatalf("fresh signed link: got %d", first.Code)
	}
	cookie := previewCookieFrom(t, first)

	if rec := call(s, "DELETE", "/api/v1/sandboxes/"+sb.ID+"/ports/8000", token); rec.Code != http.StatusNoContent {
		t.Fatalf("unhost: %d", rec.Code)
	}
	if got := openPreview(t, s, link).Code; got != http.StatusNotFound {
		t.Fatalf("signed link after unhost: got %d, want 404", got)
	}
	if got := openPreview(t, s, s.previewURL(sb.ID, 8000)+"/", cookie).Code; got != http.StatusNotFound {
		t.Fatalf("preview cookie after unhost: got %d, want 404", got)
	}

	hostPrivatePort(t, s, token, sb.ID, 8000)
	replaced := openPreview(t, s, link)
	if replaced.Code != http.StatusForbidden {
		t.Fatalf("old signed link after hosting again: got %d, want 403", replaced.Code)
	}
	if body := replaced.Body.String(); !strings.Contains(body, "Link no longer works") || strings.Contains(body, "expired") {
		t.Fatalf("old signed link after hosting again should say it was replaced, not that it expired: %s", body)
	}
	if got := openPreview(t, s, s.previewURL(sb.ID, 8000)+"/", cookie).Code; got != http.StatusUnauthorized {
		t.Fatalf("old preview cookie after hosting again: got %d, want 401", got)
	}
}

func TestOpeningAPortSharesItPrivatelyUntilUnhosted(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	sb := runningSandbox(t, s, alice, "node1")

	if got := openPreview(t, s, s.previewURL(sb.ID, 9000)+"/").Code; got != http.StatusNotFound {
		t.Fatalf("unshared port: got %d, want 404", got)
	}
	link := portURL(t, s, token, sb.ID, 9000)
	if got := openPreview(t, s, link).Code; got != http.StatusFound {
		t.Fatalf("link from port-url: got %d", got)
	}
	rec, err := s.store.Sandbox(t.Context(), sb.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.Ports) != 1 || rec.Ports[0].Port != 9000 || rec.Ports[0].Public {
		t.Fatalf("opened port should be listed as private, got %+v", rec.Ports)
	}
	if got := openPreview(t, s, s.previewURL(sb.ID, 9000)+"/").Code; got != http.StatusUnauthorized {
		t.Fatalf("private port without a link: got %d, want 401", got)
	}
	call(s, "DELETE", "/api/v1/sandboxes/"+sb.ID+"/ports/9000", token)
	if got := openPreview(t, s, link).Code; got != http.StatusNotFound {
		t.Fatalf("port-url link after unhost: got %d, want 404", got)
	}
}

func TestPreviewPresentsSameOriginRequestsAsLocal(t *testing.T) {
	s := newTestServer(t)
	owner := addUser(t, s, "owner", false)
	addSandbox(t, s, owner.ID, "sbdev", "")
	if err := s.store.SetPort(context.Background(), "sbdev", 3000, true, ""); err != nil {
		t.Fatal(err)
	}
	var seen http.Header
	var seenHost string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen, seenHost = r.Header.Clone(), r.Host
	}))
	defer backend.Close()
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return net.Dial("tcp", backend.Listener.Addr().String())
	}}
	preview := "sbdev-3000.ent.example.com"
	send := func(method, upgrade, origin string) {
		req := httptest.NewRequest(method, "https://"+preview+"/_next/hmr", nil)
		if upgrade != "" {
			req.Header.Set("Connection", "Upgrade")
			req.Header.Set("Upgrade", upgrade)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		s.servePreview(httptest.NewRecorder(), req, transport, "sbdev", 3000)
	}

	send("GET", "websocket", "https://"+preview)
	if seenHost != "localhost:3000" || seen.Get("Origin") != "http://localhost:3000" || seen.Get("X-Forwarded-Host") != preview {
		t.Fatalf("same-origin websocket: host %q origin %q forwarded %q", seenHost, seen.Get("Origin"), seen.Get("X-Forwarded-Host"))
	}

	send("GET", "websocket", "https://evil.example")
	if seenHost != preview || seen.Get("Origin") != "https://evil.example" {
		t.Fatalf("cross-origin websocket was rewritten: host %q origin %q", seenHost, seen.Get("Origin"))
	}

	send("GET", "", "https://"+preview)
	if seenHost != preview || seen.Get("Origin") != "http://localhost:3000" {
		t.Fatalf("same-origin GET: host %q origin %q", seenHost, seen.Get("Origin"))
	}

	send("POST", "", "https://"+preview)
	if seenHost != preview || seen.Get("Origin") != "https://"+preview {
		t.Fatalf("POST must keep its origin for CSRF checks: host %q origin %q", seenHost, seen.Get("Origin"))
	}
}

func TestDevServerHostEnv(t *testing.T) {
	env := devServerHostEnv("ent.example.com")
	if env["__VITE_ADDITIONAL_SERVER_ALLOWED_HOSTS"] != ".ent.example.com" || env["RAILS_DEVELOPMENT_HOSTS"] != ".ent.example.com" {
		t.Fatal(env)
	}
	if devServerHostEnv("") != nil {
		t.Fatal("no preview domain should add nothing")
	}
}

func TestSignedPreviewLinksOpen(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	sb := runningSandbox(t, s, alice, "node1")

	link := hostPrivatePort(t, s, token, sb.ID, 8000)
	if !strings.Contains(link, "?_ent=") {
		t.Fatalf("new links should carry _ent: %s", link)
	}
	rec := openPreview(t, s, link)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/" {
		t.Fatalf("signed link: got %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	previewCookieFrom(t, rec)
}

func TestAPreviewWithNothingListeningOpensTheAppOnceItAnswers(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	sb := runningSandbox(t, s, alice, "node1")

	cookie := previewCookieFrom(t, openPreview(t, s, hostPrivatePort(t, s, token, sb.ID, 8000)))
	u, _ := url.Parse(hostPrivatePort(t, s, token, sb.ID, 8000))
	open := func(method, accept string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/", nil)
		req.Host = u.Host
		req.Header.Set("Accept", accept)
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}

	page := open("GET", "text/html,application/xhtml+xml")
	if page.Code != http.StatusBadGateway || page.Header().Get(previewWaitingHeader) == "" {
		t.Fatalf("got %d, waiting header %q", page.Code, page.Header().Get(previewWaitingHeader))
	}
	body := page.Body.String()
	if !strings.Contains(body, "Start your app on port 8000") || !strings.Contains(body, "location.reload()") {
		t.Fatalf("page should say what to do and reload by itself: %s", body)
	}
	if strings.Contains(body, "nothing listening on port") || strings.Contains(body, "dial") {
		t.Fatalf("page leaks the raw error: %s", body)
	}

	poll := open("HEAD", "*/*")
	if poll.Header().Get(previewWaitingHeader) == "" || strings.Contains(poll.Body.String(), "<script>") {
		t.Fatalf("the page's own check should see the waiting header without a script: %d %q", poll.Code, poll.Body.String())
	}

	if err := s.store.SetSandboxState(t.Context(), sb.ID, api.SandboxStopped, nil, ""); err != nil {
		t.Fatal(err)
	}
	stopped := open("GET", "text/html").Body.String()
	if !strings.Contains(stopped, "is not running") || !strings.Contains(stopped, "ent start "+sb.Name) {
		t.Fatalf("a stopped sandbox should say so: %s", stopped)
	}
}

func TestARefusedPreviewLinkSaysWhetherItExpiredOrWasReplaced(t *testing.T) {
	past := strconv.FormatInt(time.Now().Add(-time.Minute).Unix(), 10) + ".sig"
	future := strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10) + ".sig"
	if title, detail := refusedPreviewLink(past, "'ent host box 8000'"); title != "Link expired" || !strings.Contains(detail, "'ent host box 8000'") {
		t.Fatalf("expired link: %q %q", title, detail)
	}
	if title, _ := refusedPreviewLink(future, "'ent host box 8000'"); title != "Link no longer works" {
		t.Fatalf("replaced link: %q", title)
	}
}

func TestSandboxStopsSharingItsOwnPortThroughMetadata(t *testing.T) {
	s := newTestServer(t)
	addMetaNode(t, s)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	sb := runningSandbox(t, s, alice, "node")
	other := runningSandbox(t, s, alice, "node")

	link := hostPrivatePort(t, s, token, sb.ID, 8000)
	otherLink := hostPrivatePort(t, s, token, other.ID, 8000)

	req := httptest.NewRequest("DELETE", "/api/v1/meta/ports/8000", nil)
	req.Header.Set("Authorization", "Bearer nodetoken")
	req.Header.Set(api.HeaderSandbox, sb.ID)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("stop sharing from the sandbox: %d %s", rec.Code, rec.Body)
	}
	if got := openPreview(t, s, link).Code; got != http.StatusNotFound {
		t.Fatalf("signed link after the sandbox stopped sharing: got %d, want 404", got)
	}
	if got := openPreview(t, s, otherLink).Code; got != http.StatusFound {
		t.Fatalf("another sandbox's link must keep working: got %d", got)
	}
}

func TestStopSharingRefusesAPortOutOfRange(t *testing.T) {
	s := newTestServer(t)
	addMetaNode(t, s)
	alice := addUser(t, s, "alice", false)
	sb := runningSandbox(t, s, alice, "node")

	for _, port := range []string{"0", "70000", "abc"} {
		req := httptest.NewRequest("DELETE", "/api/v1/meta/ports/"+port, nil)
		req.Header.Set("Authorization", "Bearer nodetoken")
		req.Header.Set(api.HeaderSandbox, sb.ID)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("stop sharing port %s: got %d %s, want 400", port, rec.Code, rec.Body)
		}
	}
}
