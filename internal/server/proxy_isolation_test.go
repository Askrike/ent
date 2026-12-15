package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func previewRequest(t *testing.T, s *Server, method, target string, header map[string]string, cookies ...*http.Cookie) int {
	t.Helper()
	u, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(method, u.RequestURI(), nil)
	req.Host = u.Host
	for k, v := range header {
		req.Header.Set(k, v)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec.Code
}

func TestPrivatePortsRefuseRequestsFromOtherSandboxes(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	sb := runningSandbox(t, s, alice, "node1")
	cookie := previewCookieFrom(t, openPreview(t, s, hostPrivatePort(t, s, token, sb.ID, 8000)))
	target := s.previewURL(sb.ID, 8000) + "/api/run"
	attacker := "https://sbattacker-80." + s.cfg.PreviewDomain
	sibling := s.previewURL(sb.ID, 5173)
	const allowed, blocked = http.StatusBadGateway, http.StatusForbidden
	cases := []struct {
		name   string
		method string
		header map[string]string
		want   int
	}{
		{"direct visit", "GET", map[string]string{"Sec-Fetch-Site": "none", "Sec-Fetch-Mode": "navigate"}, allowed},
		{"same origin fetch", "POST", map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": s.previewURL(sb.ID, 8000)}, allowed},
		{"link from another sandbox", "GET", map[string]string{"Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document", "Referer": attacker + "/"}, allowed},
		{"link from another site", "GET", map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}, allowed},
		{"iframe in another sandbox", "GET", map[string]string{"Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "iframe", "Referer": attacker + "/"}, blocked},
		{"iframe on another site", "GET", map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "iframe"}, blocked},
		{"embed in another sandbox", "GET", map[string]string{"Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "embed", "Referer": attacker + "/"}, blocked},
		{"iframe in a sibling port of the same sandbox", "GET", map[string]string{"Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "iframe", "Referer": sibling + "/"}, allowed},
		{"form post from another sandbox", "POST", map[string]string{"Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "navigate", "Origin": attacker}, blocked},
		{"fetch from another sandbox", "GET", map[string]string{"Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "cors", "Origin": attacker}, blocked},
		{"websocket from another sandbox", "GET", map[string]string{"Sec-Fetch-Site": "same-site", "Upgrade": "websocket", "Connection": "Upgrade", "Origin": attacker}, blocked},
		{"websocket from another sandbox, old browser", "GET", map[string]string{"Upgrade": "websocket", "Connection": "Upgrade", "Origin": attacker}, blocked},
		{"post from another sandbox, old browser", "POST", map[string]string{"Origin": attacker}, blocked},
		{"image from another sandbox", "GET", map[string]string{"Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "no-cors", "Referer": attacker + "/"}, blocked},
		{"fetch from a sibling port of the same sandbox", "POST", map[string]string{"Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "cors", "Origin": sibling}, allowed},
		{"script from a sibling port", "GET", map[string]string{"Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "no-cors", "Referer": sibling + "/"}, allowed},
	}
	for _, c := range cases {
		if got := previewRequest(t, s, c.method, target, c.header, cookie); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}

func TestPreviewsCannotSendHeadersThatReachBeyondTheirHost(t *testing.T) {
	h := http.Header{}
	h.Set("Clear-Site-Data", `"cookies", "storage"`)
	h.Set("Alt-Svc", `h3="evil.example:443"`)
	h.Set("Set-Cookie2", "a=b")
	h.Set("Public-Key-Pins", "pin-sha256=x")
	h.Set("Content-Type", "text/html")
	dropSiteWideHeaders(h)
	for _, name := range siteWideHeaders {
		if h.Get(name) != "" {
			t.Errorf("%s reached the browser", name)
		}
	}
	if h.Get("Content-Type") != "text/html" {
		t.Error("ordinary headers were dropped")
	}
}

func TestSignedLinkRedirectStaysOnThePreviewHost(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	sb := runningSandbox(t, s, alice, "node1")
	link, _ := url.Parse(hostPrivatePort(t, s, token, sb.ID, 8000))
	link.Path = "//evil.com/x"
	rec := openPreview(t, s, link.String())
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/evil.com/x" {
		t.Fatalf("redirect %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	if got := previewLinkAt("https://h/?_ent=x", "/%2E%2F/evil.com/x"); strings.Contains(got, "evil") {
		t.Fatalf("dot segments were let through: %s", got)
	}
}

func TestPreviewCookiesStayOnTheirOwnHost(t *testing.T) {
	h := http.Header{}
	h.Add("Set-Cookie", "theme=dark; Domain=ent.example.com; Path=/; Secure")
	h.Add("Set-Cookie", "__Host-ent_session=stolen; Path=/; Secure")
	h.Add("Set-Cookie", "ent_session=stolen; Domain=.ent.example.com; Path=/api/v1/env")
	keepCookiesOnThisHost(h)
	if got := h.Values("Set-Cookie"); len(got) != 1 || got[0] != "theme=dark; Path=/; Secure" {
		t.Fatalf("Set-Cookie after filtering: %q", got)
	}

	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Cookie", `__Host-ent_preview=tok; prefs={"theme":"dark"}; name=a b; uni=héllo; ent_session=s; cart=1,2`)
	stripReservedCookies(req)
	if got := req.Header.Get("Cookie"); got != `prefs={"theme":"dark"}; name=a b; uni=héllo; cart=1,2` {
		t.Fatalf("forwarded cookies %q", got)
	}
}

func TestCertificatesOnlyForSharedPorts(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	sb := runningSandbox(t, s, alice, "node1")
	host := func(port string) string { return sb.ID + "-" + port + "." + s.cfg.PreviewDomain }
	if s.allowedTLSHost(t.Context(), host("8000")) == nil {
		t.Fatal("a certificate would be issued for a port nobody shared")
	}
	hostPrivatePort(t, s, token, sb.ID, 8000)
	if err := s.allowedTLSHost(t.Context(), host("8000")); err != nil {
		t.Fatalf("shared port refused: %v", err)
	}
}

func TestUnsharedPortWithACertificateStillGetsTLS(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	sb := runningSandbox(t, s, alice, "node1")
	host := sb.ID + "-8000." + s.cfg.PreviewDomain
	if err := os.MkdirAll(s.certDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.certDir(), host), []byte("cert"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.allowedTLSHost(t.Context(), host); err != nil {
		t.Fatalf("a port shared before lost its certificate, so its old links show a TLS error instead of the not-shared page: %v", err)
	}
	if s.allowedTLSHost(t.Context(), sb.ID+"-8001."+s.cfg.PreviewDomain) == nil {
		t.Fatal("a certificate would be issued for a port nobody shared")
	}
}

func TestChangingVisibilityInvalidatesOldLinks(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	sb := runningSandbox(t, s, alice, "node1")
	link := hostPrivatePort(t, s, token, sb.ID, 8000)
	for _, public := range []string{"true", "false"} {
		req := httptest.NewRequest("POST", "/api/v1/sandboxes/"+sb.ID+"/ports", strings.NewReader(`{"port":8000,"public":`+public+`}`))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("set public=%s: %d %s", public, rec.Code, rec.Body)
		}
	}
	if got := openPreview(t, s, link).Code; got != http.StatusForbidden {
		t.Fatalf("a link from before the port went public still works: %d", got)
	}
}

func TestPrivateLinkKeepsOpeningAPortMadePublic(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	sb := runningSandbox(t, s, alice, "node1")
	private := hostPrivatePort(t, s, token, sb.ID, 8000)
	req := httptest.NewRequest("POST", "/api/v1/sandboxes/"+sb.ID+"/ports", strings.NewReader(`{"port":8000,"public":true}`))
	req.Header.Set("Authorization", "Bearer "+token)
	s.Handler().ServeHTTP(httptest.NewRecorder(), req)
	rec := openPreview(t, s, private)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/" {
		t.Fatalf("old private link on a public port: %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Fatal("a stale token must not be stored as a cookie")
	}
	req = httptest.NewRequest("POST", "/api/v1/sandboxes/"+sb.ID+"/ports", strings.NewReader(`{"port":8000}`))
	req.Header.Set("Authorization", "Bearer "+token)
	s.Handler().ServeHTTP(httptest.NewRecorder(), req)
	if rec := openPreview(t, s, private); rec.Code != http.StatusForbidden {
		t.Fatalf("old private link after switching back to private: %d", rec.Code)
	}
}
