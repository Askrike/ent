package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const (
	oauthCodeTTL           = 2 * time.Minute
	oauthAccessTTL         = time.Hour
	oauthGrantLifetime     = 90 * 24 * time.Hour
	oauthRefreshReuseSlack = 2 * time.Minute
	oauthMaxRedirectURIs   = 10
	oauthMaxURILength      = 2000
	oauthMaxClientName     = 80
	oauthScope             = "ent"
)

func (s *Server) mcpResource() string {
	return strings.TrimSuffix(s.cfg.BaseURL, "/") + "/mcp"
}

func (s *Server) oauthIssuer() string {
	return strings.TrimSuffix(s.cfg.BaseURL, "/")
}

func (s *Server) mcpResourceMetadataURL() string {
	return s.oauthIssuer() + "/.well-known/oauth-protected-resource/mcp"
}

func (s *Server) challengeMCPClient(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/mcp" {
		w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+s.mcpResourceMetadataURL()+`", scope="`+oauthScope+`"`)
	}
}

func (s *Server) handleProtectedResourceMetadata(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 s.mcpResource(),
		"authorization_servers":    []string{s.oauthIssuer()},
		"scopes_supported":         []string{oauthScope},
		"bearer_methods_supported": []string{"header"},
		"resource_name":            "ent",
	})
}

func (s *Server) handleAuthorizationServerMetadata(w http.ResponseWriter, r *http.Request) {
	issuer := s.oauthIssuer()
	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                         issuer,
		"authorization_endpoint":                         issuer + "/oauth/authorize",
		"token_endpoint":                                 issuer + "/oauth/token",
		"registration_endpoint":                          issuer + "/oauth/register",
		"revocation_endpoint":                            issuer + "/oauth/revoke",
		"response_types_supported":                       []string{"code"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"revocation_endpoint_auth_methods_supported":     []string{"none"},
		"scopes_supported":                               []string{oauthScope},
		"authorization_response_iss_parameter_supported": true,
	})
}

type oauthError struct {
	Error       string `json:"error"`
	Description string `json:"error_description,omitempty"`
}

func writeOAuthError(w http.ResponseWriter, status int, code, description string) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, status, oauthError{Error: code, Description: description})
}

type clientRegistration struct {
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	GrantTypes              []string `json:"grant_types,omitempty"`
	ResponseTypes           []string `json:"response_types,omitempty"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method,omitempty"`
	Scope                   string   `json:"scope,omitempty"`
}

type registeredClient struct {
	ClientID                string   `json:"client_id"`
	ClientIDIssuedAt        int64    `json:"client_id_issued_at"`
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	Scope                   string   `json:"scope"`
}

func (s *Server) handleRegisterOAuthClient(w http.ResponseWriter, r *http.Request) {
	var req clientRegistration
	if err := readJSON(r, &req); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata", err.Error())
		return
	}
	if len(req.RedirectURIs) == 0 || len(req.RedirectURIs) > oauthMaxRedirectURIs {
		writeOAuthError(w, http.StatusBadRequest, "invalid_redirect_uri", "give between 1 and 10 redirect_uris")
		return
	}
	for _, raw := range req.RedirectURIs {
		if !validRedirectURI(raw) {
			writeOAuthError(w, http.StatusBadRequest, "invalid_redirect_uri", "redirect URIs must be https, or http on a loopback address, without a fragment")
			return
		}
	}
	for _, g := range req.GrantTypes {
		if g != "authorization_code" && g != "refresh_token" {
			writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata", "only the authorization_code and refresh_token grants are supported")
			return
		}
	}
	for _, rt := range req.ResponseTypes {
		if rt != "code" {
			writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata", "only the code response type is supported")
			return
		}
	}
	c := store.OAuthClient{
		ID:           "mcp_" + randomHex(16),
		Name:         clientDisplayName(req.ClientName),
		RedirectURIs: req.RedirectURIs,
		CreatedAt:    time.Now().UTC(),
	}
	if err := s.store.CreateOAuthClient(r.Context(), c); err != nil {
		if errors.Is(err, store.ErrTooManyOAuthClients) {
			tooManyRequests(w, time.Hour)
			return
		}
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, registeredClient{
		ClientID:                c.ID,
		ClientIDIssuedAt:        c.CreatedAt.Unix(),
		ClientName:              c.Name,
		RedirectURIs:            c.RedirectURIs,
		GrantTypes:              []string{"authorization_code", "refresh_token"},
		ResponseTypes:           []string{"code"},
		TokenEndpointAuthMethod: "none",
		Scope:                   oauthScope,
	})
}

func clientDisplayName(raw string) string {
	name := strings.Join(strings.FieldsFunc(raw, func(r rune) bool { return r < ' ' || r == 0x7f }), " ")
	name = strings.TrimSpace(name)
	if utf8.RuneCountInString(name) > oauthMaxClientName {
		name = string([]rune(name)[:oauthMaxClientName])
	}
	if name == "" {
		return "An unnamed app"
	}
	return name
}

func validRedirectURI(raw string) bool {
	if len(raw) > oauthMaxURILength {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Fragment != "" || u.User != nil || u.Host == "" {
		return false
	}
	switch u.Scheme {
	case "https":
		return true
	case "http":
		return loopbackHost(u.Hostname())
	}
	return false
}

func loopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func redirectURIAllowed(registered []string, requested string) bool {
	for _, uri := range registered {
		if uri == requested {
			return true
		}
	}
	req, err := url.Parse(requested)
	if err != nil || req.Scheme != "http" || !loopbackHost(req.Hostname()) {
		return false
	}
	for _, uri := range registered {
		reg, err := url.Parse(uri)
		if err != nil || reg.Scheme != "http" || !loopbackHost(reg.Hostname()) {
			continue
		}
		if reg.Hostname() == req.Hostname() && reg.EscapedPath() == req.EscapedPath() && reg.RawQuery == req.RawQuery {
			return true
		}
	}
	return false
}

type authorizeRequest struct {
	ClientID    string
	RedirectURI string
	State       string
	Challenge   string
	Resource    string
}

func (s *Server) readAuthorizeRequest(w http.ResponseWriter, r *http.Request, form url.Values) (store.OAuthClient, authorizeRequest, bool) {
	req := authorizeRequest{
		ClientID:    form.Get("client_id"),
		RedirectURI: form.Get("redirect_uri"),
		State:       form.Get("state"),
		Challenge:   form.Get("code_challenge"),
		Resource:    form.Get("resource"),
	}
	client, err := s.store.OAuthClient(r.Context(), req.ClientID)
	if err != nil {
		previewError(w, http.StatusBadRequest, "Unknown app", "The app that sent you here is not registered with ent. Go back to it and connect again.")
		return client, req, false
	}
	if req.RedirectURI == "" && len(client.RedirectURIs) == 1 {
		req.RedirectURI = client.RedirectURIs[0]
	}
	if !redirectURIAllowed(client.RedirectURIs, req.RedirectURI) {
		previewError(w, http.StatusBadRequest, "Wrong return address", "The app asked ent to send you back to an address it did not register. Go back to it and connect again.")
		return client, req, false
	}
	if form.Get("response_type") != "code" {
		s.redirectOAuthError(w, r, req, "unsupported_response_type", "only response_type=code is supported")
		return client, req, false
	}
	if req.Challenge == "" || form.Get("code_challenge_method") != "S256" {
		s.redirectOAuthError(w, r, req, "invalid_request", "PKCE with code_challenge_method=S256 is required")
		return client, req, false
	}
	if req.Resource != "" && !s.ownResource(req.Resource) {
		s.redirectOAuthError(w, r, req, "invalid_target", "this server only issues tokens for "+s.mcpResource())
		return client, req, false
	}
	return client, req, true
}

func (s *Server) ownResource(raw string) bool {
	trimmed := strings.TrimSuffix(raw, "/")
	return trimmed == s.mcpResource() || trimmed == s.oauthIssuer()
}

func (s *Server) redirectOAuthError(w http.ResponseWriter, r *http.Request, req authorizeRequest, code, description string) {
	q := url.Values{"error": {code}, "iss": {s.oauthIssuer()}}
	if description != "" {
		q.Set("error_description", description)
	}
	if req.State != "" {
		q.Set("state", req.State)
	}
	http.Redirect(w, r, withQuery(req.RedirectURI, q), http.StatusFound)
}

func withQuery(base string, q url.Values) string {
	u, err := url.Parse(base)
	if err != nil {
		return base
	}
	merged := u.Query()
	for k, v := range q {
		merged[k] = v
	}
	u.RawQuery = merged.Encode()
	return u.String()
}

func (s *Server) consentSigner(sessionHash string, req authorizeRequest) string {
	return s.sign("oauth-consent", sessionHash, req.ClientID, req.RedirectURI, req.State, req.Challenge, req.Resource)
}

func (s *Server) handleOAuthAuthorize(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	client, req, ok := s.readAuthorizeRequest(w, r, r.URL.Query())
	if !ok {
		return
	}
	p, signedIn := s.authenticate(r)
	if !signedIn || p.sessionHash == "" {
		http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusFound)
		return
	}
	redirect, _ := url.Parse(req.RedirectURI)
	consentTemplate.Execute(htmlResponse(w), consentPage{
		Login:       p.user.Login,
		ClientName:  client.Name,
		ReturnHost:  redirect.Host,
		Loopback:    redirect.Scheme == "http",
		ClientID:    req.ClientID,
		RedirectURI: req.RedirectURI,
		State:       req.State,
		Challenge:   req.Challenge,
		Resource:    req.Resource,
		Check:       s.consentSigner(p.sessionHash, req),
	})
}

func htmlResponse(w http.ResponseWriter) http.ResponseWriter {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	return w
}

func (s *Server) handleOAuthConsent(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.sameOriginPost(r) {
		previewError(w, http.StatusForbidden, "Connection refused", "This approval did not come from ent's own page. Go back to the app and connect again.")
		return
	}
	if err := r.ParseForm(); err != nil {
		previewError(w, http.StatusBadRequest, "Connection refused", "The approval form could not be read.")
		return
	}
	form := r.PostForm
	form.Set("response_type", "code")
	form.Set("code_challenge_method", "S256")
	_, req, ok := s.readAuthorizeRequest(w, r, form)
	if !ok {
		return
	}
	p, signedIn := s.authenticate(r)
	if !signedIn || p.sessionHash == "" {
		previewError(w, http.StatusUnauthorized, "Signed out", "Sign in to ent, then go back to the app and connect again.")
		return
	}
	if subtle.ConstantTimeCompare([]byte(form.Get("check")), []byte(s.consentSigner(p.sessionHash, req))) != 1 {
		previewError(w, http.StatusForbidden, "Connection refused", "This approval page has expired. Go back to the app and connect again.")
		return
	}
	if form.Get("decision") != "allow" {
		s.redirectOAuthError(w, r, req, "access_denied", "the user declined")
		return
	}
	code := randomHex(32)
	err := s.store.CreateOAuthCode(r.Context(), hashToken(code), store.OAuthCode{
		ClientID:    req.ClientID,
		UserID:      p.user.ID,
		RedirectURI: req.RedirectURI,
		Challenge:   req.Challenge,
		Resource:    req.Resource,
	}, oauthCodeTTL)
	if err != nil {
		s.redirectOAuthError(w, r, req, "server_error", "")
		return
	}
	q := url.Values{"code": {code}, "iss": {s.oauthIssuer()}}
	if req.State != "" {
		q.Set("state", req.State)
	}
	http.Redirect(w, r, withQuery(req.RedirectURI, q), http.StatusSeeOther)
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
}

func (s *Server) handleOAuthToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "send the request as application/x-www-form-urlencoded")
		return
	}
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		s.exchangeOAuthCode(w, r)
	case "refresh_token":
		s.refreshOAuthGrant(w, r)
	default:
		writeOAuthError(w, http.StatusBadRequest, "unsupported_grant_type", "")
	}
}

func pkceMatches(verifier, challenge string) bool {
	if len(verifier) < 43 || len(verifier) > 128 {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	computed := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(computed), []byte(challenge)) == 1
}

func (s *Server) exchangeOAuthCode(w http.ResponseWriter, r *http.Request) {
	form := r.PostForm
	code, err := s.store.ConsumeOAuthCode(r.Context(), hashToken(form.Get("code")))
	if err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "the code is unknown, used or expired")
		return
	}
	if code.ClientID != form.Get("client_id") || code.RedirectURI != form.Get("redirect_uri") {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "the code was issued to another client or redirect_uri")
		return
	}
	if !pkceMatches(form.Get("code_verifier"), code.Challenge) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "code_verifier does not match the code_challenge")
		return
	}
	if resource := form.Get("resource"); resource != "" && !s.ownResource(resource) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_target", "")
		return
	}
	client, err := s.store.OAuthClient(r.Context(), code.ClientID)
	if err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_client", "")
		return
	}
	if u, err := s.store.User(r.Context(), code.UserID); err != nil || u.Suspended() {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "this account cannot sign in")
		return
	}
	access, accessHash := s.newGrantToken(client.Name)
	refresh := "entr_" + randomHex(32)
	grant := store.OAuthGrant{ID: randomID(12), ClientID: client.ID, UserID: code.UserID}
	if err := s.store.CreateOAuthGrant(r.Context(), grant, hashToken(refresh), oauthGrantLifetime, access, accessHash); err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "")
		return
	}
	s.recordSignIn(r, code.UserID, "connector")
	writeTokens(w, access.Token, refresh)
}

func (s *Server) refreshOAuthGrant(w http.ResponseWriter, r *http.Request) {
	form := r.PostForm
	client, err := s.store.OAuthClient(r.Context(), form.Get("client_id"))
	if err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "")
		return
	}
	access, accessHash := s.newGrantToken(client.Name)
	refresh := "entr_" + randomHex(32)
	grant, err := s.store.RotateOAuthGrant(r.Context(), hashToken(form.Get("refresh_token")), client.ID, hashToken(refresh), oauthGrantLifetime, oauthRefreshReuseSlack, access, accessHash)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrRefreshReused) {
			writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "the connection was removed or has expired; connect again")
			return
		}
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "")
		return
	}
	if u, err := s.store.User(r.Context(), grant.UserID); err != nil || u.Suspended() {
		s.store.RevokeOAuthRefresh(r.Context(), hashToken(refresh), client.ID)
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "this account cannot sign in")
		return
	}
	writeTokens(w, access.Token, refresh)
}

func (s *Server) newGrantToken(clientName string) (api.APIToken, string) {
	raw := "ent_" + randomHex(24)
	expires := time.Now().Add(oauthAccessTTL).UTC().Truncate(time.Second)
	return api.APIToken{
		ID:        randomID(10),
		Name:      clientName,
		Prefix:    raw[:10],
		Token:     raw,
		CreatedAt: time.Now().UTC(),
		ExpiresAt: &expires,
	}, hashToken(raw)
}

func writeTokens(w http.ResponseWriter, access, refresh string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, http.StatusOK, tokenResponse{
		AccessToken:  access,
		TokenType:    "Bearer",
		ExpiresIn:    int(oauthAccessTTL.Seconds()),
		RefreshToken: refresh,
		Scope:        oauthScope,
	})
}

func (s *Server) handleOAuthRevoke(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "")
		return
	}
	token := r.PostForm.Get("token")
	clientID := r.PostForm.Get("client_id")
	if err := s.store.RevokeOAuthRefresh(r.Context(), hashToken(token), clientID); err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "")
		return
	}
	if owner, err := s.store.APITokenByHash(r.Context(), hashToken(token)); err == nil && owner.GrantID != "" {
		s.store.DeleteAPIToken(r.Context(), owner.TokenID, owner.UserID)
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
}

type consentPage struct {
	Login       string
	ClientName  string
	ReturnHost  string
	Loopback    bool
	ClientID    string
	RedirectURI string
	State       string
	Challenge   string
	Resource    string
	Check       string
}

var consentTemplate = template.Must(template.New("consent").Parse(`<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="referrer" content="no-referrer"><link rel="icon" type="image/svg+xml" href="/favicon.svg"><title>Connect {{.ClientName}} to ent</title><style>:root{color-scheme:light dark}body{margin:0;min-height:100vh;display:grid;place-items:center;background:#fff;color:#171717;font:14px/1.5 ui-sans-serif,system-ui,-apple-system,'Segoe UI',Roboto,sans-serif;-webkit-font-smoothing:antialiased}main{max-width:440px;padding:32px 16px;box-sizing:border-box;width:100%}h1{font-size:18px;font-weight:600;letter-spacing:-.01em;margin:0 0 6px}p{color:#5f5f5f;margin:0 0 14px}ul{color:#5f5f5f;margin:0 0 20px;padding-left:18px}li{margin:2px 0}.k{display:inline-block;margin-bottom:20px;font-weight:600;color:#171717}.host{font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:13px;color:#171717}.warn{color:#b45309}.row{display:flex;gap:10px;flex-wrap:wrap}button{font:inherit;font-weight:500;padding:8px 14px;border-radius:8px;border:1px solid #d4d4d4;background:transparent;color:inherit;cursor:pointer}button.primary{border-color:#171717;background:#171717;color:#fff}@media (prefers-color-scheme:dark){body{background:#0a0a0a;color:#ededed}p,ul{color:#a1a1a1}.k,.host{color:#ededed}.warn{color:#fbbf24}button{border-color:#404040}button.primary{background:#ededed;color:#0a0a0a;border-color:#ededed}}</style></head><body><main><div class="k">ent</div><h1>Connect {{.ClientName}} to ent?</h1><p>{{.ClientName}} wants to use your ent account, <strong>@{{.Login}}</strong>. Once connected, it can do what you can do in ent, except admin tasks:</p><ul><li>see, create, start, stop and delete your sandboxes</li><li>run commands and read and write files in them</li><li>start Claude sessions and message them</li><li>see and use their desktops and share their ports</li><li>manage your routines and templates</li></ul><p>You will return to <span class="host">{{.ReturnHost}}</span>.{{if .Loopback}} <span class="warn">That is a program on your own computer; connect only if you started this yourself.</span>{{end}} You can disconnect it at any time under Settings, API tokens.</p><form method="post" action="/oauth/authorize"><input type="hidden" name="client_id" value="{{.ClientID}}"><input type="hidden" name="redirect_uri" value="{{.RedirectURI}}"><input type="hidden" name="state" value="{{.State}}"><input type="hidden" name="code_challenge" value="{{.Challenge}}"><input type="hidden" name="resource" value="{{.Resource}}"><input type="hidden" name="check" value="{{.Check}}"><div class="row"><button class="primary" type="submit" name="decision" value="allow">Connect</button><button type="submit" name="decision" value="deny">Cancel</button></div></form></main></body></html>`))
