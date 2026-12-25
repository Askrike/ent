package client

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/resume"
	"github.com/Askrike/ent/internal/tunnel"
)

type Config struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

func ConfigPath() string {
	if p := os.Getenv("ENT_CONFIG"); p != "" {
		return p
	}
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "ent", "config.json")
}

func LoadConfig() (Config, error) {
	var cfg Config
	b, err := os.ReadFile(ConfigPath())
	if err == nil {
		json.Unmarshal(b, &cfg)
	} else if !errors.Is(err, os.ErrNotExist) {
		return cfg, err
	}
	if v := os.Getenv("ENT_URL"); v != "" && os.Getenv("ENT_SANDBOX_ID") == "" {
		cfg.URL = v
	}
	if v := os.Getenv("ENT_TOKEN"); v != "" {
		cfg.Token = v
	}
	if v := os.Getenv("ENT_SANDBOX_TOKEN"); v != "" && cfg.Token == "" {
		cfg.Token = v
		if cfg.URL == "" {
			cfg.URL = os.Getenv("ENT_URL")
		}
	}
	cfg.URL = strings.TrimRight(cfg.URL, "/")
	return cfg, nil
}

func SaveConfig(cfg Config) error {
	p := ConfigPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	return os.WriteFile(p, b, 0o600)
}

type Client struct {
	URL          string
	Token        string
	HTTP         *http.Client
	Source       string
	StillWaiting func()
}

var ErrNotLoggedIn = errors.New("not signed in: run ent login with the address of your ent dashboard, such as ent login ent.example.com")

func signedOutOf(url string) error {
	return fmt.Errorf("you are not signed in to %s: run ent login to sign in", url)
}

func New(cfg Config) (*Client, error) {
	if cfg.URL == "" {
		return nil, ErrNotLoggedIn
	}
	if cfg.Token == "" {
		return nil, signedOutOf(cfg.URL)
	}
	return &Client{URL: cfg.URL, Token: cfg.Token, HTTP: &http.Client{Transport: transport}}, nil
}

const connectTimeout = 10 * time.Second

var transport = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = (&net.Dialer{Timeout: connectTimeout, KeepAlive: 30 * time.Second}).DialContext
	t.TLSHandshakeTimeout = connectTimeout
	return t
}()

func FromEnv() (*Client, error) {
	cfg, err := LoadConfig()
	if err != nil {
		return nil, err
	}
	return New(cfg)
}

type APIError struct {
	Status  int
	Message string
	Sandbox string
	Code    string
	Fits    *api.Size
}

func (e *APIError) Error() string {
	return e.Message
}

const sandboxesPath = "/api/v1/sandboxes"

func sandboxPath(id string) string {
	return sandboxesPath + "/" + url.PathEscape(id)
}

func apiError(status int, message, path string) *APIError {
	e := &APIError{Status: status, Message: message}
	if rest, ok := strings.CutPrefix(path, sandboxesPath+"/"); ok {
		rest, _, _ = strings.Cut(rest, "?")
		escaped, _, _ := strings.Cut(rest, "/")
		if id, err := url.PathUnescape(escaped); err == nil {
			e.Sandbox = id
		}
	}
	if status == http.StatusNotFound && message == "sandbox not found" && e.Sandbox != "" {
		e.Message = fmt.Sprintf("sandbox %q not found", e.Sandbox)
	}
	return e
}

func IsNotFound(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusNotFound
}

func IsConflict(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusConflict
}

var (
	readRetryDelays   = []time.Duration{500 * time.Millisecond, 2 * time.Second}
	readTimeout       = time.Minute
	stillWaitingAfter = 8 * time.Second
)

func (c *Client) Do(ctx context.Context, method, path string, body, out any) error {
	if method != http.MethodGet {
		return c.do(ctx, method, path, body, out)
	}
	for _, delay := range readRetryDelays {
		err := c.read(ctx, path, out)
		if !droppedMidway(ctx, err) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(delay):
		}
	}
	return c.read(ctx, path, out)
}

func (c *Client) read(ctx context.Context, path string, out any) error {
	attempt, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	if c.StillWaiting != nil {
		waiting := time.AfterFunc(stillWaitingAfter, c.StillWaiting)
		defer waiting.Stop()
	}
	err := c.do(attempt, http.MethodGet, path, nil, out)
	if err != nil && ctx.Err() == nil && attempt.Err() != nil {
		return &UnreachableError{URL: c.URL, Err: context.DeadlineExceeded}
	}
	return err
}

func droppedMidway(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var unreachable *UnreachableError
	var dns *net.DNSError
	if errors.As(err, &dns) && dns.IsNotFound {
		return false
	}
	return errors.As(err, &unreachable) || errors.Is(err, io.ErrUnexpectedEOF)
}

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.URL+path, rdr)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if c.Source != "" {
		req.Header.Set(api.SourceHeader, c.Source)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		failure := Unreachable(ctx, c.URL, err)
		if lost, ok := failure.(*UnreachableError); ok {
			lost.MaybeDone = requestMayHaveArrived(method, err)
		}
		return failure
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var e api.Error
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		if proxyCouldNotReachServer(resp.StatusCode, resp.Header.Get("Content-Type"), raw) {
			return &UnreachableError{URL: c.URL, Err: &gatewayError{Status: resp.Status}, MaybeDone: gatewayMayHaveDoneIt(resp.StatusCode, method)}
		}
		if json.Unmarshal(raw, &e) != nil || e.Error == "" {
			e.Error = strings.TrimSpace(string(raw))
			if e.Error == "" || strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
				e.Error = resp.Status
			}
		}
		if e.Link != nil {
			e.Error += " " + e.Link.Label + ": " + e.Link.Href
		}
		if resp.StatusCode == http.StatusUnauthorized {
			e.Error = fmt.Sprintf("you are signed out of %s: your sign-in was revoked or ran out, or your account was suspended. Run ent login to sign in again", c.URL)
		}
		failure := apiError(resp.StatusCode, e.Error, path)
		failure.Fits = e.Fits
		failure.Code = e.Code
		return failure
	}
	if out == nil || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func Public(ctx context.Context, baseURL, method, path string, body, out any) error {
	c := &Client{URL: strings.TrimRight(baseURL, "/"), HTTP: &http.Client{Transport: transport, Timeout: 30 * time.Second}}
	return c.Do(ctx, method, path, body, out)
}

func (c *Client) Status(ctx context.Context) (api.Status, error) {
	var s api.Status
	return s, c.Do(ctx, http.MethodGet, "/api/v1/status", nil, &s)
}

func (c *Client) ListSandboxes(ctx context.Context) ([]api.Sandbox, error) {
	var mine, shared []api.Sandbox
	if err := c.Do(ctx, http.MethodGet, sandboxesPath+"?scope=mine", nil, &mine); err != nil {
		return nil, err
	}
	if err := c.Do(ctx, http.MethodGet, sandboxesPath+"?scope=shared", nil, &shared); err != nil {
		return nil, err
	}
	listed := make(map[string]bool, len(mine))
	for _, sb := range mine {
		listed[sb.ID] = true
	}
	for _, sb := range shared {
		if !listed[sb.ID] {
			mine = append(mine, sb)
			listed[sb.ID] = true
		}
	}
	return mine, nil
}

func (c *Client) ListEverySandbox(ctx context.Context) ([]api.Sandbox, error) {
	var out []api.Sandbox
	return out, c.Do(ctx, http.MethodGet, sandboxesPath, nil, &out)
}

func (c *Client) GetSandbox(ctx context.Context, id string) (api.Sandbox, error) {
	var out api.Sandbox
	return out, c.Do(ctx, http.MethodGet, sandboxPath(id), nil, &out)
}

func (c *Client) ListSessions(ctx context.Context, sandbox string) ([]api.ClaudeSession, error) {
	var out []api.ClaudeSession
	return out, c.Do(ctx, http.MethodGet, sandboxPath(sandbox)+"/sessions", nil, &out)
}

func (c *Client) ListAllSessions(ctx context.Context) ([]api.ClaudeSession, error) {
	var out []api.ClaudeSession
	return out, c.Do(ctx, http.MethodGet, "/api/v1/sessions?scope=mine", nil, &out)
}

func (c *Client) sessionPath(sandbox, id string) string {
	return sandboxPath(sandbox) + "/sessions/" + url.PathEscape(id)
}

func (c *Client) ResumeSession(ctx context.Context, sandbox, id string) error {
	return c.Do(ctx, http.MethodPost, c.sessionPath(sandbox, id)+"/resume", nil, nil)
}

func (c *Client) ContinueWithACP(ctx context.Context, sandbox, id string) error {
	return c.Do(ctx, http.MethodPost, c.sessionPath(sandbox, id)+"/engine", api.SessionEngine{Engine: "acp"}, nil)
}

func (c *Client) ContinueInTerminal(ctx context.Context, sandbox, id string) error {
	return c.Do(ctx, http.MethodPost, c.sessionPath(sandbox, id)+"/engine", api.SessionEngine{Engine: "terminal"}, nil)
}

func (c *Client) MarkSessionRead(ctx context.Context, sandbox, id string) error {
	return c.Do(ctx, http.MethodPost, c.sessionPath(sandbox, id)+"/read", nil, nil)
}

func NewSessionID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func SpawningSession() (api.ParentRef, bool) {
	ref := api.ParentRef{SandboxID: os.Getenv("ENT_SANDBOX_ID"), SessionID: os.Getenv("CLAUDE_CODE_SESSION_ID")}
	return ref, ref.SandboxID != "" && ref.SessionID != ""
}

func (c *Client) RecordSpawningSession(ctx context.Context, sandbox, id string) error {
	parent, ok := SpawningSession()
	if !ok || parent.SessionID == id {
		return nil
	}
	return c.Do(ctx, http.MethodPut, c.sessionPath(sandbox, id)+"/parent", parent, nil)
}

func (c *Client) SetSessionSubagentModel(ctx context.Context, sandbox, id, model string) error {
	return c.Do(ctx, http.MethodPut, c.sessionPath(sandbox, id)+"/subagent-model", api.SessionModel{Model: model}, nil)
}

func (c *Client) ArchiveSession(ctx context.Context, sandbox, id string) error {
	return c.Do(ctx, http.MethodPost, c.sessionPath(sandbox, id)+"/archive", nil, nil)
}

func (c *Client) RestoreSession(ctx context.Context, sandbox, id string) error {
	return c.Do(ctx, http.MethodPost, c.sessionPath(sandbox, id)+"/restore", nil, nil)
}

func (c *Client) DeleteSession(ctx context.Context, sandbox, id string) error {
	return c.Do(ctx, http.MethodDelete, c.sessionPath(sandbox, id), nil, nil)
}

func (c *Client) CreateSandbox(ctx context.Context, req api.CreateSandboxRequest) (api.Sandbox, error) {
	var out api.Sandbox
	return out, c.Do(ctx, http.MethodPost, sandboxesPath, req, &out)
}

func (c *Client) ForkSandbox(ctx context.Context, id string, req api.ForkSandboxRequest) (api.Sandbox, error) {
	var out api.Sandbox
	return out, c.Do(ctx, http.MethodPost, "/api/v1/sandboxes/"+url.PathEscape(id)+"/fork", req, &out)
}

func (c *Client) MoveSandbox(ctx context.Context, id string, req api.MoveSandboxRequest) (api.Sandbox, error) {
	var out api.Sandbox
	return out, c.Do(ctx, http.MethodPost, "/api/v1/sandboxes/"+url.PathEscape(id)+"/move", req, &out)
}

func (c *Client) SetSandboxAdmin(ctx context.Context, id string, admin bool) (api.Sandbox, error) {
	var out api.Sandbox
	return out, c.Do(ctx, http.MethodPatch, sandboxPath(id), api.UpdateSandboxRequest{Admin: &admin}, &out)
}

func (c *Client) SetSandboxTools(ctx context.Context, id string, tools map[string]bool) (api.Sandbox, error) {
	var out api.Sandbox
	return out, c.Do(ctx, http.MethodPatch, sandboxPath(id), api.UpdateSandboxRequest{Tools: tools}, &out)
}

func (c *Client) CreateLoginLink(ctx context.Context) (api.LoginLink, error) {
	var link api.LoginLink
	err := c.Do(ctx, http.MethodPost, "/api/v1/auth/login-link", nil, &link)
	return link, err
}

func (c *Client) SetSandboxAutoStop(ctx context.Context, id, autoStop string) (api.Sandbox, error) {
	var out api.Sandbox
	return out, c.Do(ctx, http.MethodPatch, sandboxPath(id), api.UpdateSandboxRequest{AutoStop: &autoStop}, &out)
}

func (c *Client) RenameSandbox(ctx context.Context, id, name string) (api.Sandbox, error) {
	var out api.Sandbox
	return out, c.Do(ctx, http.MethodPatch, sandboxPath(id), api.UpdateSandboxRequest{Name: &name}, &out)
}

func (c *Client) SandboxAction(ctx context.Context, id, action string, force bool) (api.Sandbox, error) {
	var out api.Sandbox
	path := sandboxPath(id) + "/" + action
	if force {
		path += "?force=true"
	}
	return out, c.Do(ctx, http.MethodPost, path, nil, &out)
}

func (c *Client) DeleteSandbox(ctx context.Context, id string, force bool) error {
	path := sandboxPath(id)
	if force {
		path += "?force=true"
	}
	return c.Do(ctx, http.MethodDelete, path, nil, nil)
}

func (c *Client) Exec(ctx context.Context, id string, req api.ExecRequest) (api.ExecResult, error) {
	var out api.ExecResult
	return out, c.Do(ctx, http.MethodPost, sandboxPath(id)+"/exec", req, &out)
}

func (c *Client) HostPort(ctx context.Context, id string, port int, public bool) (api.Port, error) {
	return c.Share(ctx, id, api.HostPortRequest{Port: port, Public: public})
}

func (c *Client) Share(ctx context.Context, id string, req api.HostPortRequest) (api.Port, error) {
	var out api.Port
	return out, c.Do(ctx, http.MethodPost, sandboxPath(id)+"/ports", req, &out)
}

func (c *Client) UnhostPort(ctx context.Context, id string, port int) error {
	return c.Do(ctx, http.MethodDelete, fmt.Sprintf("%s/ports/%d", sandboxPath(id), port), nil, nil)
}

func (c *Client) ListeningPorts(ctx context.Context, id string) ([]api.ListeningPort, error) {
	var out []api.ListeningPort
	return out, c.Do(ctx, http.MethodGet, sandboxPath(id)+"/listening", nil, &out)
}

func (c *Client) PortURL(ctx context.Context, id string, port int) (api.AccessURL, error) {
	var out api.AccessURL
	return out, c.Do(ctx, http.MethodPost, fmt.Sprintf("%s/ports/%d/url", sandboxPath(id), port), nil, &out)
}

func (c *Client) ListNodes(ctx context.Context) ([]api.Node, error) {
	var out []api.Node
	return out, c.Do(ctx, http.MethodGet, "/api/v1/nodes", nil, &out)
}

func (c *Client) UpdateNode(ctx context.Context, id string, req api.UpdateNodeRequest) (api.Node, error) {
	var out api.Node
	return out, c.Do(ctx, http.MethodPatch, "/api/v1/nodes/"+url.PathEscape(id), req, &out)
}

func (c *Client) DeleteNode(ctx context.Context, id string, force bool) error {
	path := "/api/v1/nodes/" + url.PathEscape(id)
	if force {
		path += "?force=true"
	}
	return c.Do(ctx, http.MethodDelete, path, nil, nil)
}

func (c *Client) RebuildImage(ctx context.Context, id string) error {
	return c.Do(ctx, http.MethodPost, "/api/v1/nodes/"+url.PathEscape(id)+"/image/rebuild", nil, nil)
}

func (c *Client) CreateJoinToken(ctx context.Context) (api.JoinToken, error) {
	var out api.JoinToken
	return out, c.Do(ctx, http.MethodPost, "/api/v1/join-tokens", nil, &out)
}

func (c *Client) ListUsers(ctx context.Context) ([]api.User, error) {
	var out []api.User
	return out, c.Do(ctx, http.MethodGet, "/api/v1/users", nil, &out)
}

func (c *Client) AddUser(ctx context.Context, req api.AddUserRequest) (api.User, error) {
	var out api.User
	return out, c.Do(ctx, http.MethodPost, "/api/v1/users", req, &out)
}

func (c *Client) Me(ctx context.Context) (api.User, error) {
	var out api.User
	return out, c.Do(ctx, http.MethodGet, "/api/v1/me", nil, &out)
}

func (c *Client) ListAPITokens(ctx context.Context) ([]api.APIToken, error) {
	var out []api.APIToken
	return out, c.Do(ctx, http.MethodGet, "/api/v1/tokens", nil, &out)
}

func (c *Client) CreateAPIToken(ctx context.Context, req api.CreateAPITokenRequest) (api.APIToken, error) {
	var out api.APIToken
	return out, c.Do(ctx, http.MethodPost, "/api/v1/tokens", req, &out)
}

func (c *Client) SignOutEverywhere(ctx context.Context, keepCurrent bool) (api.SignOutEverywhereResult, error) {
	var out api.SignOutEverywhereResult
	return out, c.Do(ctx, http.MethodPost, "/api/v1/auth/sign-out-everywhere", api.SignOutEverywhereRequest{KeepCurrent: keepCurrent}, &out)
}

func (c *Client) DeleteAPIToken(ctx context.Context, id string) error {
	return c.Do(ctx, http.MethodDelete, "/api/v1/tokens/"+url.PathEscape(id), nil, nil)
}

func (c *Client) UpdateUser(ctx context.Context, id string, req api.UpdateUserRequest) (api.User, error) {
	var out api.User
	return out, c.Do(ctx, http.MethodPatch, "/api/v1/users/"+url.PathEscape(id), req, &out)
}

func (c *Client) DeleteUser(ctx context.Context, id string) error {
	return c.Do(ctx, http.MethodDelete, "/api/v1/users/"+url.PathEscape(id), nil, nil)
}

func (c *Client) Integrations(ctx context.Context) (api.Integrations, error) {
	var out api.Integrations
	return out, c.Do(ctx, http.MethodGet, "/api/v1/integrations", nil, &out)
}

func (c *Client) SetClaudeToken(ctx context.Context, req api.SetClaudeRequest) (api.ClaudeIntegration, error) {
	var out api.ClaudeIntegration
	return out, c.Do(ctx, http.MethodPut, "/api/v1/integrations/claude", req, &out)
}

func (c *Client) ClaudeAccounts(ctx context.Context, usage, refresh bool) ([]api.ClaudeAccount, error) {
	q := url.Values{}
	if !usage {
		q.Set("usage", "0")
	}
	if refresh {
		q.Set("refresh", "1")
	}
	var out []api.ClaudeAccount
	return out, c.Do(ctx, http.MethodGet, "/api/v1/integrations/claude/accounts?"+q.Encode(), nil, &out)
}

func (c *Client) ActivateClaudeAccount(ctx context.Context, id string) ([]api.ClaudeAccount, error) {
	var out []api.ClaudeAccount
	return out, c.Do(ctx, http.MethodPost, "/api/v1/integrations/claude/accounts/"+url.PathEscape(id)+"/activate", nil, &out)
}

func (c *Client) RenameClaudeAccount(ctx context.Context, id, label string) ([]api.ClaudeAccount, error) {
	var out []api.ClaudeAccount
	return out, c.Do(ctx, http.MethodPatch, "/api/v1/integrations/claude/accounts/"+url.PathEscape(id), api.ClaudeAccountUpdate{Label: &label}, &out)
}

func (c *Client) MoveClaudeAccount(ctx context.Context, id string, position int) ([]api.ClaudeAccount, error) {
	var out []api.ClaudeAccount
	return out, c.Do(ctx, http.MethodPatch, "/api/v1/integrations/claude/accounts/"+url.PathEscape(id), api.ClaudeAccountUpdate{Position: &position}, &out)
}

func (c *Client) RemoveClaudeAccount(ctx context.Context, id string) ([]api.ClaudeAccount, error) {
	var out []api.ClaudeAccount
	return out, c.Do(ctx, http.MethodDelete, "/api/v1/integrations/claude/accounts/"+url.PathEscape(id), nil, &out)
}

func (c *Client) SetClaudeAutoSwitch(ctx context.Context, enabled bool) (api.ClaudeAutoSwitch, error) {
	var out api.ClaudeAutoSwitch
	return out, c.Do(ctx, http.MethodPut, "/api/v1/integrations/claude/auto-switch", api.ClaudeAutoSwitch{Enabled: enabled}, &out)
}

func (c *Client) SetSandboxAccess(ctx context.Context, enabled bool) error {
	return c.Do(ctx, http.MethodPut, "/api/v1/integrations/sandbox-access", api.SandboxAccessSettings{Enabled: enabled}, nil)
}

func (c *Client) StartClaudeLogin(ctx context.Context) (api.ClaudeLoginStart, error) {
	var out api.ClaudeLoginStart
	return out, c.Do(ctx, http.MethodPost, "/api/v1/integrations/claude/login", nil, &out)
}

func (c *Client) CompleteClaudeLogin(ctx context.Context, req api.ClaudeLoginComplete) (api.ClaudeIntegration, error) {
	var out api.ClaudeIntegration
	return out, c.Do(ctx, http.MethodPost, "/api/v1/integrations/claude/login/complete", req, &out)
}

func (c *Client) SetGitHubToken(ctx context.Context, token string) (api.GitHubIntegration, error) {
	var out api.GitHubIntegration
	return out, c.Do(ctx, http.MethodPut, "/api/v1/integrations/github/token", map[string]string{"token": token}, &out)
}

func (c *Client) SetGitIdentity(ctx context.Context, ident api.GitIdentity) error {
	return c.Do(ctx, http.MethodPut, "/api/v1/integrations/git", ident, nil)
}

func (c *Client) ListEnv(ctx context.Context) ([]api.EnvVar, error) {
	var out []api.EnvVar
	return out, c.Do(ctx, http.MethodGet, "/api/v1/env", nil, &out)
}

func (c *Client) SetEnv(ctx context.Context, vars map[string]string, secret bool) error {
	return c.Do(ctx, http.MethodPut, "/api/v1/env", map[string]any{"vars": vars, "secret": secret}, nil)
}

func (c *Client) DeleteEnv(ctx context.Context, key string) error {
	return c.Do(ctx, http.MethodDelete, "/api/v1/env/"+url.PathEscape(key), nil, nil)
}

func (c *Client) WaitForState(ctx context.Context, id string, want api.SandboxState, onChange func(api.Sandbox)) (api.Sandbox, error) {
	var last api.SandboxState
	var copied int64
	for {
		sb, err := c.GetSandbox(ctx, id)
		if err != nil {
			return sb, err
		}
		if sb.State != last || sb.CopiedBytes != copied {
			last, copied = sb.State, sb.CopiedBytes
			if onChange != nil {
				onChange(sb)
			}
		}
		if sb.State == want {
			return sb, nil
		}
		if sb.State == api.SandboxError {
			return sb, fmt.Errorf("sandbox %s failed: %s", sb.Name, sb.Error)
		}
		select {
		case <-ctx.Done():
			return sb, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (c *Client) wsURL(path string) string {
	u := c.URL + path
	if strings.HasPrefix(u, "https://") {
		return "wss://" + strings.TrimPrefix(u, "https://")
	}
	return "ws://" + strings.TrimPrefix(u, "http://")
}

func (c *Client) Connect(ctx context.Context, id string) (net.Conn, error) {
	return c.ConnectWatching(ctx, id, nil)
}

func (c *Client) ConnectWatching(ctx context.Context, id string, linked func(up bool)) (net.Conn, error) {
	return resume.DialWatching(ctx, func(ctx context.Context) (net.Conn, error) {
		return c.connectOnce(ctx, id)
	}, linked)
}

func cannotReconnect(status int, message string) bool {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return true
	}
	if status != http.StatusConflict {
		return false
	}
	for _, state := range []api.SandboxState{api.SandboxStopping, api.SandboxStopped, api.SandboxDeleting, api.SandboxError} {
		if strings.HasSuffix(message, " is "+string(state)) {
			return true
		}
	}
	return false
}

func (c *Client) connectOnce(ctx context.Context, id string) (net.Conn, error) {
	path := sandboxPath(id) + "/connect"
	ws, resp, err := websocket.Dial(ctx, c.wsURL(path), &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + c.Token}},
	})
	if err != nil {
		if resp != nil && resp.Body != nil {
			var e api.Error
			if json.NewDecoder(resp.Body).Decode(&e) == nil && e.Error != "" {
				err := apiError(resp.StatusCode, e.Error, path)
				if cannotReconnect(resp.StatusCode, e.Error) {
					return nil, resume.Permanent(err)
				}
				return nil, err
			}
		}
		if resp == nil {
			return nil, Unreachable(ctx, c.URL, err)
		}
		return nil, err
	}
	return tunnel.WSConn(context.Background(), ws), nil
}

func (c *Client) AdminUsers(ctx context.Context, query url.Values) (api.AdminUserPage, error) {
	var out api.AdminUserPage
	return out, c.Do(ctx, http.MethodGet, "/api/v1/admin/users?"+query.Encode(), nil, &out)
}

func (c *Client) AdminUser(ctx context.Context, id string) (api.AdminUserDetail, error) {
	var out api.AdminUserDetail
	return out, c.Do(ctx, http.MethodGet, "/api/v1/admin/users/"+url.PathEscape(id), nil, &out)
}

func (c *Client) AdminUserPage(ctx context.Context, id string, ref api.PageRef) (api.Page, error) {
	var out api.Page
	return out, c.Do(ctx, http.MethodGet, "/api/v1/admin/users/"+url.PathEscape(id)+"/pages/"+url.PathEscape(ref.Extension)+"/"+url.PathEscape(ref.ID), nil, &out)
}

func (c *Client) AdminUserPanels(ctx context.Context, id string) ([]api.AdminPanel, error) {
	var out []api.AdminPanel
	return out, c.Do(ctx, http.MethodGet, "/api/v1/admin/users/"+url.PathEscape(id)+"/panels", nil, &out)
}

func (c *Client) SuspendUser(ctx context.Context, id, reason string) (api.AdminUser, error) {
	var out api.AdminUser
	return out, c.Do(ctx, http.MethodPost, "/api/v1/admin/users/"+url.PathEscape(id)+"/suspend", api.SuspendRequest{Reason: reason}, &out)
}

func (c *Client) SetUserAdmin(ctx context.Context, id string, admin bool) (api.AdminUser, error) {
	var out api.AdminUser
	return out, c.Do(ctx, http.MethodPost, "/api/v1/admin/users/"+url.PathEscape(id)+"/admin", api.SetAdminRequest{Admin: admin}, &out)
}

func (c *Client) UnsuspendUser(ctx context.Context, id string) (api.AdminUser, error) {
	var out api.AdminUser
	return out, c.Do(ctx, http.MethodPost, "/api/v1/admin/users/"+url.PathEscape(id)+"/unsuspend", nil, &out)
}

func (c *Client) Audit(ctx context.Context, query url.Values) (api.AuditPage, error) {
	var out api.AuditPage
	return out, c.Do(ctx, http.MethodGet, "/api/v1/admin/audit?"+query.Encode(), nil, &out)
}

func (c *Client) SandboxMembers(ctx context.Context, sandbox string) ([]api.SandboxMember, error) {
	var out []api.SandboxMember
	return out, c.Do(ctx, http.MethodGet, sandboxPath(sandbox)+"/members", nil, &out)
}

func (c *Client) ShareSandbox(ctx context.Context, sandbox string, req api.ShareSandboxRequest) ([]api.SandboxMember, error) {
	var out []api.SandboxMember
	return out, c.Do(ctx, http.MethodPut, sandboxPath(sandbox)+"/members", req, &out)
}

func (c *Client) UnshareSandbox(ctx context.Context, sandbox, user string) error {
	return c.Do(ctx, http.MethodDelete, sandboxPath(sandbox)+"/members/"+url.PathEscape(user), nil, nil)
}

func (c *Client) LeaveSandbox(ctx context.Context, sandbox string) error {
	return c.Do(ctx, http.MethodDelete, sandboxPath(sandbox)+"/membership", nil, nil)
}

type UnreachableError struct {
	URL       string
	Err       error
	MaybeDone bool
}

func (e *UnreachableError) Error() string {
	var dns *net.DNSError
	if errors.As(e.Err, &dns) && dns.IsNotFound {
		return fmt.Sprintf("there is no server at %s: check the address, it is the one your ent dashboard opens at", e.URL)
	}
	var gateway *gatewayError
	if errors.As(e.Err, &gateway) && e.MaybeDone {
		return fmt.Sprintf("the server at %s did not answer in time behind its proxy (%s): it may be restarting and may already have done this, so check before you try again", e.URL, gateway.Status)
	}
	if errors.As(e.Err, &gateway) {
		return fmt.Sprintf("the server at %s is not answering behind its proxy (%s): it may be restarting, so try again in a minute", e.URL, gateway.Status)
	}
	if e.MaybeDone {
		return fmt.Sprintf("lost the connection to %s before it answered (%s): the server may be restarting and may already have done this, so check before you try again", e.URL, unreachableCause(e.Err))
	}
	return fmt.Sprintf("could not reach %s (%s): check your internet connection; if it works, the server may be restarting, so try again in a minute", e.URL, unreachableCause(e.Err))
}

func gatewayMayHaveDoneIt(status int, method string) bool {
	switch status {
	case http.StatusGatewayTimeout:
		return method != http.MethodGet && method != http.MethodHead
	case http.StatusBadGateway:
		return method == http.MethodPost
	}
	return false
}

func requestMayHaveArrived(method string, err error) bool {
	if method == http.MethodGet || method == http.MethodHead {
		return false
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" {
		return false
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return false
	}
	cause := err.Error()
	return !strings.Contains(cause, "connection refused") && !strings.Contains(cause, "certificate") && !strings.Contains(cause, "network is unreachable") && !strings.Contains(cause, "no route to host")
}

func (e *UnreachableError) Unwrap() error { return e.Err }

type gatewayError struct {
	Status string
}

func (e *gatewayError) Error() string {
	return "its proxy answered " + e.Status
}

func proxyCouldNotReachServer(status int, contentType string, body []byte) bool {
	if status != http.StatusBadGateway && status != http.StatusServiceUnavailable && status != http.StatusGatewayTimeout {
		return false
	}
	return len(bytes.TrimSpace(body)) == 0 || strings.HasPrefix(contentType, "text/html")
}

func unreachableCause(err error) string {
	var timeout interface{ Timeout() bool }
	switch {
	case errors.As(err, &timeout) && timeout.Timeout():
		return "it did not answer in time"
	case strings.Contains(err.Error(), "connection refused"):
		return "nothing answered there"
	case strings.Contains(err.Error(), "certificate"):
		return "its HTTPS certificate is not valid"
	case strings.Contains(err.Error(), "network is unreachable"), strings.Contains(err.Error(), "no route to host"):
		return "no network"
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		return "the connection closed"
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Err != nil {
		return op.Err.Error()
	}
	var request *url.Error
	if errors.As(err, &request) && request.Err != nil {
		return request.Err.Error()
	}
	return err.Error()
}

func Unreachable(ctx context.Context, base string, err error) error {
	if ctx.Err() != nil {
		return err
	}
	return &UnreachableError{URL: base, Err: err}
}

func (c *Client) raw(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.URL+path, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/octet-stream")
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, Unreachable(ctx, c.URL, err)
	}
	if resp.StatusCode >= 300 {
		defer resp.Body.Close()
		var e api.Error
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		if json.Unmarshal(raw, &e) != nil || e.Error == "" {
			e.Error = resp.Status
		}
		return nil, apiError(resp.StatusCode, e.Error, path)
	}
	return resp, nil
}

func (c *Client) DownloadBackup(ctx context.Context, id string, w io.Writer) (int64, error) {
	resp, err := c.raw(ctx, http.MethodGet, sandboxPath(id)+"/backup", nil)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return io.Copy(w, resp.Body)
}

func (c *Client) RestoreSandbox(ctx context.Context, backup io.Reader, name, size string) (api.Sandbox, error) {
	q := url.Values{}
	if name != "" {
		q.Set("name", name)
	}
	if size != "" {
		q.Set("size", size)
	}
	var out api.Sandbox
	resp, err := c.raw(ctx, http.MethodPost, sandboxesPath+"/restore?"+q.Encode(), backup)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	return out, json.NewDecoder(resp.Body).Decode(&out)
}
