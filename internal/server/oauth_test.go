package server

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const claudeCallback = "https://claude.ai/api/mcp/auth_callback"

func oauthCall(t *testing.T, s *Server, r *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, r)
	return rec
}

func registerClient(t *testing.T, s *Server, redirects ...string) string {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"client_name": "Claude", "redirect_uris": redirects, "token_endpoint_auth_method": "none", "grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"}})
	r := httptest.NewRequest(http.MethodPost, "https://ent.example.com/oauth/register", strings.NewReader(string(body)))
	r.Header.Set("Content-Type", "application/json")
	rec := oauthCall(t, s, r)
	if rec.Code != http.StatusCreated {
		t.Fatalf("register: %d %s", rec.Code, rec.Body)
	}
	var out registeredClient
	json.Unmarshal(rec.Body.Bytes(), &out)
	if out.ClientID == "" || out.TokenEndpointAuthMethod != "none" {
		t.Fatalf("register returned %+v", out)
	}
	return out.ClientID
}

func pkcePair() (string, string) {
	verifier := randomHex(32)
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:])
}

func authorizeQuery(clientID, redirect, challenge string) url.Values {
	return url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {redirect},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"state":                 {"st-123"},
		"scope":                 {"ent"},
		"resource":              {"https://ent.example.com/mcp"},
	}
}

var hiddenField = regexp.MustCompile(`name="([a-z_]+)" value="([^"]*)"`)

func approve(t *testing.T, s *Server, cookie *http.Cookie, q url.Values, decision string) *url.URL {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "https://ent.example.com/oauth/authorize?"+q.Encode(), nil)
	r.AddCookie(cookie)
	rec := oauthCall(t, s, r)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Connect Claude to ent?") {
		t.Fatalf("consent page: %d %s", rec.Code, rec.Body)
	}
	form := url.Values{"decision": {decision}}
	for _, m := range hiddenField.FindAllStringSubmatch(rec.Body.String(), -1) {
		if m[1] == "decision" {
			continue
		}
		value := strings.NewReplacer("&amp;", "&", "&#43;", "+", "&#34;", `"`, "&#39;", "'", "&lt;", "<", "&gt;", ">").Replace(m[2])
		form.Set(m[1], value)
	}
	post := httptest.NewRequest(http.MethodPost, "https://ent.example.com/oauth/authorize", strings.NewReader(form.Encode()))
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	post.Header.Set("Sec-Fetch-Site", "same-origin")
	post.Header.Set("Origin", consentOrigin(rec))
	post.AddCookie(cookie)
	res := oauthCall(t, s, post)
	if res.Code != http.StatusSeeOther && res.Code != http.StatusFound {
		t.Fatalf("approve: %d %s", res.Code, res.Body)
	}
	loc, err := url.Parse(res.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func connectorRows(t *testing.T, s *Server, u api.User) []api.APIToken {
	t.Helper()
	tokens, err := s.store.ListAPITokens(t.Context(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	var out []api.APIToken
	for _, tok := range tokens {
		if tok.Connector {
			out = append(out, tok)
		}
	}
	return out
}

func consentOrigin(page *httptest.ResponseRecorder) string {
	if strings.Contains(page.Header().Get("Referrer-Policy"), "no-referrer") || strings.Contains(page.Body.String(), `content="no-referrer"`) {
		return "null"
	}
	return "https://ent.example.com"
}

func tokenRequest(t *testing.T, s *Server, form url.Values) (*httptest.ResponseRecorder, tokenResponse) {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "https://ent.example.com/oauth/token", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := oauthCall(t, s, r)
	var out tokenResponse
	json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out
}

func bearerStatus(t *testing.T, s *Server, token, path string) int {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "https://ent.example.com"+path, nil)
	r.Header.Set("Authorization", "Bearer "+token)
	return oauthCall(t, s, r).Code
}

func connect(t *testing.T, s *Server, u api.User) (string, tokenResponse) {
	t.Helper()
	clientID := registerClient(t, s, claudeCallback)
	verifier, challenge := pkcePair()
	loc := approve(t, s, sessionFor(t, s, u), authorizeQuery(clientID, claudeCallback, challenge), "allow")
	rec, tok := tokenRequest(t, s, url.Values{"grant_type": {"authorization_code"}, "code": {loc.Query().Get("code")}, "client_id": {clientID}, "redirect_uri": {claudeCallback}, "code_verifier": {verifier}})
	if rec.Code != http.StatusOK {
		t.Fatalf("exchange: %d %s after %s", rec.Code, rec.Body, loc)
	}
	return clientID, tok
}

func TestMCPAnswersStrangersWithWhereToSignIn(t *testing.T) {
	s := newTestServer(t)
	rec := oauthCall(t, s, httptest.NewRequest(http.MethodPost, "https://ent.example.com/mcp", strings.NewReader("{}")))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status %d", rec.Code)
	}
	if got := rec.Header().Get("WWW-Authenticate"); !strings.Contains(got, `resource_metadata="https://ent.example.com/.well-known/oauth-protected-resource/mcp"`) {
		t.Fatalf("WWW-Authenticate %q", got)
	}
	api := oauthCall(t, s, httptest.NewRequest(http.MethodGet, "https://ent.example.com/api/v1/me", nil))
	if api.Header().Get("WWW-Authenticate") != "" {
		t.Fatal("dashboard API 401s should not point at the MCP resource")
	}
	for _, path := range []string{"/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-protected-resource"} {
		var meta map[string]any
		json.Unmarshal(oauthCall(t, s, httptest.NewRequest(http.MethodGet, "https://ent.example.com"+path, nil)).Body.Bytes(), &meta)
		if meta["resource"] != "https://ent.example.com/mcp" {
			t.Fatalf("%s: %v", path, meta)
		}
	}
	var as map[string]any
	json.Unmarshal(oauthCall(t, s, httptest.NewRequest(http.MethodGet, "https://ent.example.com/.well-known/oauth-authorization-server", nil)).Body.Bytes(), &as)
	if as["issuer"] != "https://ent.example.com" || as["registration_endpoint"] != "https://ent.example.com/oauth/register" {
		t.Fatalf("authorization server metadata %v", as)
	}
}

func TestConnectorSignInEndToEnd(t *testing.T) {
	s := newTestServer(t)
	u := addUser(t, s, "alice", false)
	clientID := registerClient(t, s, claudeCallback)
	verifier, challenge := pkcePair()
	q := authorizeQuery(clientID, claudeCallback, challenge)

	signedOut := oauthCall(t, s, httptest.NewRequest(http.MethodGet, "https://ent.example.com/oauth/authorize?"+q.Encode(), nil))
	if signedOut.Code != http.StatusFound || !strings.HasPrefix(signedOut.Header().Get("Location"), "/login?next=%2Foauth%2Fauthorize") {
		t.Fatalf("signed out: %d %q", signedOut.Code, signedOut.Header().Get("Location"))
	}

	loc := approve(t, s, sessionFor(t, s, u), q, "allow")
	if loc.Host != "claude.ai" || loc.Query().Get("state") != "st-123" || loc.Query().Get("iss") != "https://ent.example.com" {
		t.Fatalf("redirect %s", loc)
	}
	code := loc.Query().Get("code")

	if rec, _ := tokenRequest(t, s, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {clientID}, "redirect_uri": {claudeCallback}, "code_verifier": {strings.Repeat("x", 64)}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("wrong verifier: %d", rec.Code)
	}
	if rec, _ := tokenRequest(t, s, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {clientID}, "redirect_uri": {claudeCallback}, "code_verifier": {verifier}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("a code must not work after a failed exchange: %d", rec.Code)
	}

	_, first := connect(t, s, u)
	if first.AccessToken == "" || first.RefreshToken == "" || first.ExpiresIn != 3600 || first.TokenType != "Bearer" {
		t.Fatalf("tokens %+v", first)
	}
	if got := bearerStatus(t, s, first.AccessToken, "/api/v1/me"); got != http.StatusOK {
		t.Fatalf("access token on the API: %d", got)
	}

	tokens, _ := s.store.ListAPITokens(t.Context(), u.ID)
	var connectors []api.APIToken
	for _, tok := range tokens {
		if tok.Connector {
			connectors = append(connectors, tok)
		}
	}
	if len(connectors) != 1 || connectors[0].Name != "Claude" || connectors[0].ExpiresAt != nil {
		t.Fatalf("Settings should show the connection once, named after the app: %+v", connectors)
	}
}

func TestConnectorRefreshRotatesAndDisconnects(t *testing.T) {
	s := newTestServer(t)
	u := addUser(t, s, "alice", false)
	clientID, first := connect(t, s, u)
	listedBeforeRefresh := connectorRows(t, s, u)

	rec, second := tokenRequest(t, s, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {first.RefreshToken}, "client_id": {clientID}})
	if rec.Code != http.StatusOK || second.RefreshToken == first.RefreshToken || second.AccessToken == first.AccessToken {
		t.Fatalf("refresh: %d %+v", rec.Code, second)
	}
	if rows := connectorRows(t, s, u); len(rows) != 1 || rows[0].LastUsedAt == nil {
		t.Fatalf("a refresh is a use, so Settings must not say never: %+v", rows)
	}
	if got := bearerStatus(t, s, first.AccessToken, "/api/v1/me"); got != http.StatusUnauthorized {
		t.Fatalf("the replaced access token still works: %d", got)
	}
	if got := bearerStatus(t, s, second.AccessToken, "/api/v1/me"); got != http.StatusOK {
		t.Fatalf("new access token: %d", got)
	}

	if rec, _ := tokenRequest(t, s, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {first.RefreshToken}, "client_id": {clientID}}); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_grant") {
		t.Fatalf("an old refresh token: %d %s", rec.Code, rec.Body)
	}
	if got := bearerStatus(t, s, second.AccessToken, "/api/v1/me"); got != http.StatusOK {
		t.Fatalf("a retried refresh within the grace period must not disconnect: %d", got)
	}

	if len(listedBeforeRefresh) != 1 {
		t.Fatalf("connector rows %+v", listedBeforeRefresh)
	}
	r := httptest.NewRequest(http.MethodDelete, "https://ent.example.com/api/v1/tokens/"+listedBeforeRefresh[0].ID, nil)
	r.AddCookie(sessionFor(t, s, u))
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	if rec := oauthCall(t, s, r); rec.Code/100 != 2 {
		t.Fatalf("Disconnect from a Settings page loaded before the refresh: %d %s", rec.Code, rec.Body)
	}
	if got := bearerStatus(t, s, second.AccessToken, "/api/v1/me"); got != http.StatusUnauthorized {
		t.Fatalf("removed in Settings but the token works: %d", got)
	}
	if rec, _ := tokenRequest(t, s, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {second.RefreshToken}, "client_id": {clientID}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("removed in Settings but refresh works: %d", rec.Code)
	}
}

func TestReusedRefreshTokenAfterGraceRevokes(t *testing.T) {
	s := newTestServer(t)
	u := addUser(t, s, "alice", false)
	clientID, first := connect(t, s, u)
	access, accessHash := s.newGrantToken("Claude")
	next := "entr_" + randomHex(32)
	if _, err := s.store.RotateOAuthGrant(t.Context(), hashToken(first.RefreshToken), clientID, hashToken(next), time.Hour, 0, access, accessHash); err != nil {
		t.Fatal(err)
	}
	other, otherHash := s.newGrantToken("Claude")
	if _, err := s.store.RotateOAuthGrant(t.Context(), hashToken(first.RefreshToken), clientID, hashToken("entr_x"), time.Hour, 0, other, otherHash); err != store.ErrRefreshReused {
		t.Fatalf("reuse: %v", err)
	}
	if got := bearerStatus(t, s, access.Token, "/api/v1/me"); got != http.StatusUnauthorized {
		t.Fatalf("reuse should revoke the whole connection: %d", got)
	}
}

func TestConnectorTokensNeverActAsAdmin(t *testing.T) {
	s := newTestServer(t)
	admin := addUser(t, s, "root", true)
	_, tok := connect(t, s, admin)
	if got := bearerStatus(t, s, tok.AccessToken, "/api/v1/users"); got != http.StatusForbidden {
		t.Fatalf("admin route with a connector token: %d", got)
	}
	if got := bearerStatus(t, s, userToken(t, s, admin), "/api/v1/users"); got != http.StatusOK {
		t.Fatalf("admin route with the admin's own token: %d", got)
	}
}

func TestConnectorSuspendedUserCannotRefresh(t *testing.T) {
	s := newTestServer(t)
	u := addUser(t, s, "mallory", false)
	clientID, tok := connect(t, s, u)
	if err := s.store.SuspendUser(t.Context(), u.ID, "abuse", time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := bearerStatus(t, s, tok.AccessToken, "/api/v1/me"); got != http.StatusUnauthorized {
		t.Fatalf("suspended access token: %d", got)
	}
	if rec, _ := tokenRequest(t, s, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tok.RefreshToken}, "client_id": {clientID}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("suspended refresh: %d", rec.Code)
	}
}

func TestAuthorizeNeverRedirectsToUnregisteredAddresses(t *testing.T) {
	s := newTestServer(t)
	u := addUser(t, s, "alice", false)
	clientID := registerClient(t, s, claudeCallback, "http://localhost/callback")
	_, challenge := pkcePair()
	cookie := sessionFor(t, s, u)

	bad := authorizeQuery(clientID, "https://evil.example/cb", challenge)
	r := httptest.NewRequest(http.MethodGet, "https://ent.example.com/oauth/authorize?"+bad.Encode(), nil)
	r.AddCookie(cookie)
	if rec := oauthCall(t, s, r); rec.Code != http.StatusBadRequest || rec.Header().Get("Location") != "" {
		t.Fatalf("unregistered redirect: %d %q", rec.Code, rec.Header().Get("Location"))
	}

	loopback := authorizeQuery(clientID, "http://localhost:51234/callback", challenge)
	if loc := approve(t, s, cookie, loopback, "deny"); loc.Host != "localhost:51234" || loc.Query().Get("error") != "access_denied" {
		t.Fatalf("loopback deny: %s", loc)
	}

	noPKCE := authorizeQuery(clientID, claudeCallback, "")
	r = httptest.NewRequest(http.MethodGet, "https://ent.example.com/oauth/authorize?"+noPKCE.Encode(), nil)
	r.AddCookie(cookie)
	rec := oauthCall(t, s, r)
	if loc, _ := url.Parse(rec.Header().Get("Location")); rec.Code != http.StatusFound || loc.Query().Get("error") != "invalid_request" {
		t.Fatalf("missing PKCE: %d %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestConsentRefusesForgedApprovals(t *testing.T) {
	s := newTestServer(t)
	u := addUser(t, s, "alice", false)
	clientID := registerClient(t, s, claudeCallback)
	_, challenge := pkcePair()
	form := authorizeQuery(clientID, claudeCallback, challenge)
	form.Set("decision", "allow")
	form.Set("check", "forged")
	for name, site := range map[string]string{"cross-site": "cross-site", "bad signature": "same-origin"} {
		post := httptest.NewRequest(http.MethodPost, "https://ent.example.com/oauth/authorize", strings.NewReader(form.Encode()))
		post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		post.Header.Set("Sec-Fetch-Site", site)
		post.AddCookie(sessionFor(t, s, u))
		if rec := oauthCall(t, s, post); rec.Code != http.StatusForbidden {
			t.Fatalf("%s: %d", name, rec.Code)
		}
	}
}

func TestClientRegistrationRejectsUnsafeRedirects(t *testing.T) {
	s := newTestServer(t)
	for _, uri := range []string{"http://example.com/cb", "javascript:alert(1)", "https://claude.ai/cb#frag", "ftp://x/y", ""} {
		body, _ := json.Marshal(map[string]any{"client_name": "x", "redirect_uris": []string{uri}})
		r := httptest.NewRequest(http.MethodPost, "https://ent.example.com/oauth/register", strings.NewReader(string(body)))
		r.Header.Set("Content-Type", "application/json")
		if rec := oauthCall(t, s, r); rec.Code != http.StatusBadRequest {
			t.Errorf("%q accepted: %d", uri, rec.Code)
		}
	}
}

func TestTokenExpiryRefusalNamesTheValueNotTheAPIField(t *testing.T) {
	_, err := tokenExpiry("3x", time.Now())
	if err == nil || err.Error() != `a token expiry looks like 12h, 30d or 365d, not "3x"` {
		t.Fatalf("got %v", err)
	}
}
