package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Askrike/ent/extend"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/client"
	entmcp "github.com/Askrike/ent/internal/mcp"
)

const (
	connectorMaxWaitSeconds = 200
	mcpTokenLifetime        = 24 * time.Hour
	mcpTokenRenewBefore     = time.Hour
	mcpTokenName            = "Remote MCP for an extension"
	externalUserSetting     = "external_user:"
	maxExternalRefLength    = 200
)

var externalProviderName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

type remoteMCP struct {
	once    sync.Once
	handler http.Handler
	mu      sync.Mutex
	tokens  map[string]remoteToken
}

type remoteToken struct {
	raw     string
	expires time.Time
}

func (s *Server) inProcessHandler() http.Handler {
	s.toolMCP.once.Do(func() { s.toolMCP.handler = s.Handler() })
	return s.toolMCP.handler
}

func (s *Server) inProcessClient(token string) *client.Client {
	return &client.Client{URL: strings.TrimSuffix(s.cfg.BaseURL, "/"), Token: token, HTTP: &http.Client{Transport: handlerTransport{s.inProcessHandler()}}}
}

func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || strings.TrimSpace(token) == "" {
		writeError(w, http.StatusUnauthorized, "the remote MCP server takes an ent API token as Authorization: Bearer <token>")
		return
	}
	c := s.inProcessClient(strings.TrimSpace(token))
	opts := entmcp.Options{}
	if principalFrom(r.Context()).grantID != "" {
		opts.MaxWaitSeconds = connectorMaxWaitSeconds
	}
	sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server {
		srv := entmcp.NewServer()
		entmcp.RegisterWith(srv, c, opts)
		return srv
	}, &sdk.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
		// ent usually listens on 127.0.0.1 behind a reverse proxy, so the SDK's
		// DNS-rebinding guard would refuse every request carrying the public
		// Host. That guard is for unauthenticated servers on a user's own
		// computer; this endpoint already requires a bearer token.
		DisableLocalhostProtection: true,
	}).ServeHTTP(w, r)
}

func (s *Server) userToolToken(ctx context.Context, userID string) (string, error) {
	s.toolMCP.mu.Lock()
	defer s.toolMCP.mu.Unlock()
	if s.toolMCP.tokens == nil {
		s.toolMCP.tokens = map[string]remoteToken{}
	}
	now := time.Now()
	if t, ok := s.toolMCP.tokens[userID]; ok && now.Before(t.expires.Add(-mcpTokenRenewBefore)) {
		if _, ok := s.tokenPrincipal(ctx, t.raw); ok {
			return t.raw, nil
		}
	}
	expires := now.Add(mcpTokenLifetime)
	t, err := s.newAPIToken(ctx, userID, mcpTokenName, &expires)
	if err != nil {
		return "", err
	}
	s.toolMCP.tokens[userID] = remoteToken{raw: t.Token, expires: expires}
	return t.Token, nil
}

func (h extensionHost) RegisterTools(ctx context.Context, srv *sdk.Server, userID string) error {
	if _, err := h.s.store.User(ctx, userID); err != nil {
		return fmt.Errorf("no user %s: %w", userID, err)
	}
	token, err := h.s.userToolToken(ctx, userID)
	if err != nil {
		return err
	}
	entmcp.Register(srv, h.s.inProcessClient(token))
	return nil
}

func (h extensionHost) EnsureExternalUser(ctx context.Context, ext extend.ExternalUser) (extend.User, error) {
	provider, ref := strings.TrimSpace(ext.Provider), strings.TrimSpace(ext.Ref)
	if !externalProviderName.MatchString(provider) {
		return extend.User{}, fmt.Errorf("provider %q must be lowercase letters, digits and dashes", provider)
	}
	if ref == "" || len(ref) > maxExternalRefLength || strings.ContainsAny(ref, "/\n") {
		return extend.User{}, errors.New("an external user needs a reference of at most 200 characters without slashes")
	}
	key := externalUserSetting + provider + ":" + ref
	h.s.externalMu.Lock()
	defer h.s.externalMu.Unlock()
	if id, err := h.s.store.Setting(ctx, key); err != nil {
		return extend.User{}, err
	} else if id != "" {
		u, err := h.s.store.User(ctx, id)
		if err == nil {
			return extensionUser(u), nil
		}
	}
	u := api.User{ID: "u" + randomID(10), Login: externalLogin(provider, ref), Name: strings.TrimSpace(ext.Name), CreatedAt: time.Now().UTC()}
	if err := h.s.store.CreateUser(ctx, u); err != nil {
		return extend.User{}, err
	}
	if err := h.s.store.SetSetting(ctx, key, u.ID); err != nil {
		return extend.User{}, err
	}
	h.s.log.Info("an extension added a user for an outside identity", "provider", provider, "user", u.ID)
	return extensionUser(u), nil
}

func externalLogin(provider, ref string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(ref) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	short := b.String()
	if len(short) > 24 {
		short = short[len(short)-24:]
	}
	return provider + "-" + short
}

type handlerTransport struct{ h http.Handler }

func (t handlerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	pr, pw := io.Pipe()
	w := &pipeResponse{header: http.Header{}, pw: pw, ready: make(chan struct{})}
	req := r.Clone(r.Context())
	req.RemoteAddr = "127.0.0.1:0"
	req.RequestURI = r.URL.RequestURI()
	if req.Body == nil {
		req.Body = http.NoBody
	}
	go func() {
		defer func() {
			w.WriteHeader(http.StatusOK)
			pw.Close()
		}()
		t.h.ServeHTTP(w, req)
	}()
	select {
	case <-w.ready:
	case <-r.Context().Done():
		pr.Close()
		return nil, r.Context().Err()
	}
	return &http.Response{StatusCode: w.status, Status: http.StatusText(w.status), Header: w.sent, Body: pr, Request: r, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, ContentLength: -1}, nil
}

type pipeResponse struct {
	header http.Header
	sent   http.Header
	pw     *io.PipeWriter
	status int
	ready  chan struct{}
	once   sync.Once
}

func (w *pipeResponse) Header() http.Header { return w.header }

func (w *pipeResponse) WriteHeader(code int) {
	w.once.Do(func() {
		w.status = code
		w.sent = w.header.Clone()
		close(w.ready)
	})
}

func (w *pipeResponse) Write(b []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	return w.pw.Write(b)
}

func (w *pipeResponse) Flush() {}

var _ extend.ToolHost = extensionHost{}

var _ extend.ReasonedStopHost = extensionHost{}
