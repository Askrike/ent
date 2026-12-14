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
	Scopes                []string `json:"scopes,omitempty"`
	AuthMethods           []string `json:"authMethods,omitempty"`
}

type Client struct {
	ID         string `json:"id"`
	Secret     string `json:"secret,omitempty"`
	AuthMethod string `json:"authMethod,omitempty"`
}

var ErrNoRegistration = errors.New("this app's sign-in server does not let ent register itself; an admin must enter an OAuth client ID for it")

func Discover(ctx context.Context, c *http.Client, mcpURL string) (Discovery, error) {
	resourceMeta := probeResourceMetadata(ctx, c, mcpURL)
	var prm *oauthex.ProtectedResourceMetadata
	for _, u := range resourceMeta {
		if m, err := getJSON[oauthex.ProtectedResourceMetadata](ctx, c, u); err == nil && len(m.AuthorizationServers) > 0 {
			prm = m
			break
		}
	}
	d := Discovery{Resource: mcpURL}
	issuers := []string{origin(mcpURL)}
	if prm != nil {
		issuers = prm.AuthorizationServers
		if prm.Resource != "" {
			d.Resource = prm.Resource
		}
		d.Scopes = prm.ScopesSupported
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
			if len(d.Scopes) == 0 {
				d.Scopes = asm.ScopesSupported
			}
			return d, nil
		}
	}
	if lastErr == nil {
		lastErr = errors.New("no OAuth metadata found")
	}
	return d, fmt.Errorf("could not find how to sign in to %s: %v", mcpURL, lastErr)
}

func probeResourceMetadata(ctx context.Context, c *http.Client, mcpURL string) []string {
	var urls []string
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
				}
			}
		}
	}
	u, err := url.Parse(mcpURL)
	if err != nil {
		return urls
	}
	base := u.Scheme + "://" + u.Host + "/.well-known/oauth-protected-resource"
	if p := strings.TrimSuffix(u.Path, "/"); p != "" {
		urls = append(urls, base+p)
	}
	return append(urls, base)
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

func Register(ctx context.Context, c *http.Client, d Discovery, redirectURI, clientName, clientURI string) (Client, error) {
	if d.RegistrationEndpoint == "" {
		return Client{}, ErrNoRegistration
	}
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
	}, c)
	if err != nil {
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

func Refresh(ctx context.Context, c *http.Client, cfg *oauth2.Config, tok *oauth2.Token) (*oauth2.Token, error) {
	ctx = context.WithValue(ctx, oauth2.HTTPClient, c)
	expired := *tok
	expired.AccessToken = ""
	return cfg.TokenSource(ctx, &expired).Token()
}
