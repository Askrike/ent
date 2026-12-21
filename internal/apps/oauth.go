package apps

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/oauth2"
)

type Discovery struct {
	Resource              string   `json:"resource"`
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorizationEndpoint"`
	TokenEndpoint         string   `json:"tokenEndpoint"`
	RegistrationEndpoint  string   `json:"registrationEndpoint,omitempty"`
	ChallengeScopes       []string `json:"challengeScopes,omitempty"`
	ResourceScopes        []string `json:"resourceScopes,omitempty"`
	ServerScopes          []string `json:"serverScopes,omitempty"`
	AuthMethods           []string `json:"authMethods,omitempty"`
}

type Client struct {
	ID         string `json:"id"`
	Secret     string `json:"secret,omitempty"`
	AuthMethod string `json:"authMethod,omitempty"`
}

var ErrNoRegistration = errors.New("this app's sign-in server does not let new apps register automatically; an admin must enter an OAuth client ID for it")

const offlineAccess = "offline_access"

func SelectScopes(def Def, d Discovery, granted []string) []string {
	var base []string
	switch {
	case len(def.Auth.Scopes) > 0:
		base = def.Auth.Scopes
	case len(d.ChallengeScopes) > 0:
		base = d.ChallengeScopes
	default:
		base = d.ResourceScopes
	}
	out := UnionScopes(base, granted)
	if slices.Contains(d.ServerScopes, offlineAccess) && !slices.Contains(out, offlineAccess) {
		out = append(out, offlineAccess)
	}
	return out
}

func UnionScopes(lists ...[]string) []string {
	var out []string
	for _, list := range lists {
		for _, s := range list {
			if s != "" && !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	return out
}

type ScopeChallenge struct {
	Error  string
	Scopes []string
}

func ParseScopeChallenge(headers []string) ScopeChallenge {
	challenges, err := oauthex.ParseWWWAuthenticate(headers)
	if err != nil {
		return ScopeChallenge{}
	}
	for _, ch := range challenges {
		if ch.Scheme != "bearer" {
			continue
		}
		return ScopeChallenge{Error: ch.Params["error"], Scopes: strings.Fields(ch.Params["scope"])}
	}
	return ScopeChallenge{}
}

func Discover(ctx context.Context, c *http.Client, mcpURL string) (Discovery, error) {
	resourceMeta, challengeScopes := probeResourceMetadata(ctx, c, mcpURL)
	var prm *oauthex.ProtectedResourceMetadata
	for _, u := range resourceMeta {
		if m, err := getJSON[oauthex.ProtectedResourceMetadata](ctx, c, u); err == nil && len(m.AuthorizationServers) > 0 {
			prm = m
			break
		}
	}
	d := Discovery{Resource: mcpURL, ChallengeScopes: challengeScopes}
	issuers := []string{origin(mcpURL)}
	if prm != nil {
		issuers = prm.AuthorizationServers
		if prm.Resource != "" {
			d.Resource = prm.Resource
		}
		d.ResourceScopes = prm.ScopesSupported
	}
	var lastErr error
	for _, issuer := range issuers {
		for _, metaURL := range authServerMetadataURLs(issuer) {
			asm, err := oauthex.GetAuthServerMeta(ctx, metaURL, issuer, c)
			if err != nil {
				lastErr = err
				continue
			}
			if asm == nil || asm.AuthorizationEndpoint == "" || asm.TokenEndpoint == "" {
				continue
			}
			d.Issuer = asm.Issuer
			d.AuthorizationEndpoint = asm.AuthorizationEndpoint
			d.TokenEndpoint = asm.TokenEndpoint
			d.RegistrationEndpoint = asm.RegistrationEndpoint
			d.AuthMethods = asm.TokenEndpointAuthMethodsSupported
			d.ServerScopes = asm.ScopesSupported
			return d, nil
		}
	}
	if lastErr == nil {
		lastErr = errors.New("no OAuth metadata found")
	}
	return d, fmt.Errorf("could not find how to sign in to %s: %v", mcpURL, lastErr)
}

func probeResourceMetadata(ctx context.Context, c *http.Client, mcpURL string) ([]string, []string) {
	var urls, scopes []string
	body := []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"ent","version":"1"}}}`)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, mcpURL, bytes.NewReader(body))
	if err == nil {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if resp, err := c.Do(req); err == nil {
			io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
			resp.Body.Close()
			if challenges, err := oauthex.ParseWWWAuthenticate(resp.Header.Values("WWW-Authenticate")); err == nil {
				for _, ch := range challenges {
					if u := ch.Params["resource_metadata"]; u != "" {
						urls = append(urls, u)
					}
					if len(scopes) == 0 && resp.StatusCode == http.StatusUnauthorized {
						scopes = strings.Fields(ch.Params["scope"])
					}
				}
			}
		}
	}
	u, err := url.Parse(mcpURL)
	if err != nil {
		return urls, scopes
	}
	base := u.Scheme + "://" + u.Host + "/.well-known/oauth-protected-resource"
	if p := strings.TrimSuffix(u.Path, "/"); p != "" {
		urls = append(urls, base+p)
	}
	return append(urls, base), scopes
}

func authServerMetadataURLs(issuer string) []string {
	u, err := url.Parse(issuer)
	if err != nil {
		return nil
	}
	host := u.Scheme + "://" + u.Host
	p := strings.TrimSuffix(u.Path, "/")
	if p == "" {
		return []string{host + "/.well-known/oauth-authorization-server", host + "/.well-known/openid-configuration"}
	}
	return []string{
		host + "/.well-known/oauth-authorization-server" + p,
		host + "/.well-known/openid-configuration" + p,
		host + p + "/.well-known/openid-configuration",
		host + p + "/.well-known/oauth-authorization-server",
	}
}

func origin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return u.Scheme + "://" + u.Host
}

func getJSON[T any](ctx context.Context, c *http.Client, u string) (*T, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", u, resp.Status)
	}
	var out T
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return nil, err
	}
	return &out, nil
}

var ErrRegistrationRefused = errors.New("the app's sign-in server refused to register ent")

type statusRecorder struct {
	base   http.RoundTripper
	status int
}

func (r *statusRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := r.base.RoundTrip(req)
	if err == nil {
		r.status = resp.StatusCode
	}
	return resp, err
}

func Register(ctx context.Context, c *http.Client, d Discovery, redirectURI, clientName, clientURI, logoURI string, scopes []string) (Client, error) {
	if d.RegistrationEndpoint == "" {
		return Client{}, ErrNoRegistration
	}
	base := c.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	recorder := &statusRecorder{base: base}
	recorded := *c
	recorded.Transport = recorder
	method := "none"
	if len(d.AuthMethods) > 0 && !slices.Contains(d.AuthMethods, "none") {
		method = d.AuthMethods[0]
	}
	resp, err := oauthex.RegisterClient(ctx, d.RegistrationEndpoint, &oauthex.ClientRegistrationMetadata{
		RedirectURIs:            []string{redirectURI},
		TokenEndpointAuthMethod: method,
		GrantTypes:              []string{"authorization_code", "refresh_token"},
		ResponseTypes:           []string{"code"},
		ClientName:              clientName,
		ClientURI:               clientURI,
		LogoURI:                 logoURI,
		Scope:                   strings.Join(scopes, " "),
	}, &recorded)
	if err != nil {
		if recorder.status == http.StatusUnauthorized || recorder.status == http.StatusForbidden {
			return Client{}, fmt.Errorf("%w: %v", ErrRegistrationRefused, err)
		}
		return Client{}, fmt.Errorf("registering ent with the app's sign-in server failed: %v", err)
	}
	if resp.TokenEndpointAuthMethod != "" {
		method = resp.TokenEndpointAuthMethod
	}
	return Client{ID: resp.ClientID, Secret: resp.ClientSecret, AuthMethod: method}, nil
}

func Config(d Discovery, c Client, redirectURI string, scopes []string) *oauth2.Config {
	style := oauth2.AuthStyleAutoDetect
	switch c.AuthMethod {
	case "client_secret_post", "none":
		style = oauth2.AuthStyleInParams
	case "client_secret_basic":
		style = oauth2.AuthStyleInHeader
	}
	return &oauth2.Config{
		ClientID:     c.ID,
		ClientSecret: c.Secret,
		RedirectURL:  redirectURI,
		Scopes:       scopes,
		Endpoint:     oauth2.Endpoint{AuthURL: d.AuthorizationEndpoint, TokenURL: d.TokenEndpoint, AuthStyle: style},
	}
}

func StaticDiscovery(d Def) (Discovery, bool) {
	if d.Auth.AuthURL == "" || d.Auth.TokenURL == "" {
		return Discovery{}, false
	}
	return Discovery{AuthorizationEndpoint: d.Auth.AuthURL, TokenEndpoint: d.Auth.TokenURL}, true
}

func resourceOption(d Discovery) []oauth2.AuthCodeOption {
	if d.Resource == "" {
		return nil
	}
	return []oauth2.AuthCodeOption{oauth2.SetAuthURLParam("resource", d.Resource)}
}

func AuthCodeURL(cfg *oauth2.Config, d Discovery, state, verifier string, params map[string]string) string {
	opts := append([]oauth2.AuthCodeOption{oauth2.S256ChallengeOption(verifier)}, resourceOption(d)...)
	for k, v := range params {
		opts = append(opts, oauth2.SetAuthURLParam(k, v))
	}
	return cfg.AuthCodeURL(state, opts...)
}

func Exchange(ctx context.Context, c *http.Client, cfg *oauth2.Config, d Discovery, code, verifier string) (*oauth2.Token, error) {
	ctx = context.WithValue(ctx, oauth2.HTTPClient, c)
	return cfg.Exchange(ctx, code, append([]oauth2.AuthCodeOption{oauth2.VerifierOption(verifier)}, resourceOption(d)...)...)
}

func RefreshRefused(err error) bool {
	var re *oauth2.RetrieveError
	if !errors.As(err, &re) {
		return false
	}
	if re.Response != nil && (re.Response.StatusCode >= http.StatusInternalServerError || re.Response.StatusCode == http.StatusTooManyRequests) {
		return false
	}
	if re.ErrorCode == "temporarily_unavailable" || re.ErrorCode == "server_error" {
		return false
	}
	if re.ErrorCode != "" {
		return true
	}
	return re.Response != nil && (re.Response.StatusCode == http.StatusBadRequest || re.Response.StatusCode == http.StatusUnauthorized)
}

func Refresh(ctx context.Context, c *http.Client, cfg *oauth2.Config, tok *oauth2.Token) (*oauth2.Token, error) {
	ctx = context.WithValue(ctx, oauth2.HTTPClient, c)
	expired := *tok
	expired.AccessToken = ""
	return cfg.TokenSource(ctx, &expired).Token()
}
