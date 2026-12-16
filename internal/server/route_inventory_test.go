package server

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

type publicRoute struct {
	reason  string
	refuses bool
}

var publicRoutes = map[string]publicRoute{
	"GET /api/v1/status":                            {reason: "the sign-in page asks whether setup is needed and who is signed in"},
	"GET /auth/github":                              {reason: "starts GitHub sign-in"},
	"GET /auth/github/callback":                     {reason: "GitHub sign-in returns here and the handler checks the signed OAuth state"},
	"POST /api/v1/auth/login":                       {reason: "password sign-in, checked against the stored hash"},
	"POST /api/v1/auth/logout":                      {reason: "only clears the caller's own session cookie"},
	"POST /api/v1/auth/device":                      {reason: "the CLI starts device sign-in before it has a token"},
	"POST /api/v1/auth/device/poll":                 {reason: "the CLI polls with the secret device code it was given and learns nothing without it"},
	"GET /auth/link":                                {reason: "redeems a one-time login link"},
	"POST /auth/link":                               {reason: "confirms a one-time login link opened from another site; only accepted from the dashboard origin"},
	"GET /auth/github/connect":                      {reason: "sends strangers to sign-in and checks the session itself"},
	"GET /auth/claude/{state}":                      {reason: "redirects to Claude sign-in only for a state ent created", refuses: true},
	"GET /api/v1/public/pages/{page}":               {reason: "terms, privacy and help pages that extensions publish for everyone, read-only"},
	"GET /api/v1/shared/{token}":                    {reason: "read-only session share, authorized by its secret token", refuses: true},
	"GET /api/v1/shared/{token}/events":             {reason: "read-only session share, authorized by its secret token", refuses: true},
	"GET /api/v1/shared/{token}/images/{ref}":       {reason: "read-only session share, authorized by its secret token", refuses: true},
	"GET /api/v1/integrations/github/callback":      {reason: "GitHub App manifest flow returns here and the handler checks the signed state", refuses: true},
	"GET /api/v1/integrations/github/setup":         {reason: "GitHub App installation returns here and the handler checks the session itself"},
	"POST /api/v1/workers/register":                 {reason: "a new worker proves itself with a one-time join token", refuses: true},
	"GET /api/v1/workers/connect":                   {reason: "the handler checks the worker's node token itself", refuses: true},
	"GET /api/v1/files/{token}":                     {reason: "shared file link, authorized by its secret token", refuses: true},
	"GET /files/{token}/{name}":                     {reason: "shared file link, authorized by its secret token", refuses: true},
	"GET /install.sh":                               {reason: "public worker installer"},
	"GET /install-cli.sh":                           {reason: "public CLI installer"},
	"GET /install-cli.ps1":                          {reason: "public CLI installer for Windows"},
	"GET /download/{name}":                          {reason: "public release binaries"},
	"GET /api/v1/tls/ask":                           {reason: "Caddy asks whether a host may get a certificate"},
	"GET /healthz":                                  {reason: "load balancer health check"},
	"GET /.well-known/oauth-protected-resource":     {reason: "public OAuth metadata that tells MCP clients where to sign in for /mcp"},
	"GET /.well-known/oauth-protected-resource/mcp": {reason: "public OAuth metadata that tells MCP clients where to sign in for /mcp"},
	"GET /.well-known/oauth-authorization-server":   {reason: "public OAuth authorization server metadata"},
	"POST /oauth/register":                          {reason: "MCP clients register themselves before any user is involved; a client can do nothing until a signed-in user approves it, and unused registrations expire"},
	"GET /oauth/authorize":                          {reason: "sends strangers to sign-in and checks the session itself before showing the consent page"},
	"POST /oauth/authorize":                         {reason: "the consent form; only accepted from the dashboard origin with a session-bound signature", refuses: true},
	"POST /oauth/token":                             {reason: "an MCP client trades a one-time code with its PKCE verifier, or a refresh token, for an API token", refuses: true},
	"POST /oauth/revoke":                            {reason: "revokes the token it is given and nothing else; the token is the credential"},
	"/x/":                                           {reason: "routes of operator extensions; each declares user, admin or self-verified auth, and extensionGuard applies it before the extension sees the request, with self-verified bodies capped"},
	"GET /api/v1/runs/{id}":                         {reason: "the handler accepts the owner's session or the run's own webhook token", refuses: true},
	"POST /hooks/r/{token}":                         {reason: "routine webhook, authorized by its secret token", refuses: true},
	"POST /api/v1/integrations/github/webhook":      {reason: "GitHub App events, authorized by the app's webhook signature", refuses: true},
	"GET /hooks/r/{token}":                          {reason: "explains a routine webhook opened in a browser, authorized by its secret token", refuses: true},
	"POST /hooks/{token}":                           {reason: "retired webhook URL that only answers 410 Gone", refuses: true},
	"GET /api/v1/apps/{app}/authorize":              {reason: "sends strangers to sign-in and checks the session itself"},
	"GET /api/v1/slack/install":                     {reason: "sends strangers to sign-in and checks the session and admin role itself"},
	"GET /api/v1/slack/link":                        {reason: "sends strangers to sign-in and checks the session itself"},
	"GET /api/v1/apps/callback":                     {reason: "an app's OAuth sign-in returns here and the handler only accepts a state ent created for a signed-in user", refuses: true},
	"GET /api/v1/slack/oauth/callback":              {reason: "Slack install and Sign in with Slack return here and the handler only accepts a state ent created for a signed-in user", refuses: true},
	"POST /hooks/slack/events":                      {reason: "Slack Events API, verified with the app's signing secret", refuses: true},
	"POST /hooks/slack/interactive":                 {reason: "Slack interactivity, verified with the app's signing secret", refuses: true},
	"/api/":                                         {reason: "answers 404 for unknown API paths", refuses: true},
	"/":                                             {reason: "the dashboard app, which calls the API with the user's session"},
}

var authGuards = map[string]bool{"auth": true, "sandboxAuth": true, "adminAuth": true, "meta": true, "setupOrAdmin": true}

type registeredRoute struct {
	pattern string
	guard   string
	at      string
	handler ast.Expr
}

func registeredRoutes(t *testing.T) []registeredRoute {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var routes []registeredRoute
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (sel.Sel.Name != "HandleFunc" && sel.Sel.Name != "Handle") || len(call.Args) != 2 {
				return true
			}
			at := fset.Position(call.Pos()).String()
			if recv, ok := sel.X.(*ast.Ident); !ok || recv.Name != "mux" {
				t.Errorf("%s: register routes on the mux passed to routes() so the route inventory sees them", at)
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				t.Errorf("%s: route patterns must be string literals so the route inventory can read them", at)
				return true
			}
			pattern, err := strconv.Unquote(lit.Value)
			if err != nil {
				t.Fatalf("%s: %v", at, err)
			}
			routes = append(routes, registeredRoute{pattern: pattern, guard: guardOf(call.Args[1]), at: at, handler: call.Args[1]})
			return true
		})
	}
	if len(routes) < 100 {
		t.Fatalf("found only %d routes; the inventory is not reading the route registrations", len(routes))
	}
	return routes
}

func guardOf(handler ast.Expr) string {
	call, ok := handler.(*ast.CallExpr)
	if !ok {
		return ""
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	if recv, ok := sel.X.(*ast.Ident); !ok || recv.Name != "s" || !authGuards[sel.Sel.Name] {
		return ""
	}
	return sel.Sel.Name
}

var pathWildcard = regexp.MustCompile(`\{[^}]*\}`)

func routeRequest(pattern string) *http.Request {
	method, path, ok := strings.Cut(pattern, " ")
	if !ok {
		method, path = http.MethodGet, pattern
	}
	path = pathWildcard.ReplaceAllString(path, "x")
	var req *http.Request
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		req = httptest.NewRequest(method, "https://ent.example.com"+path, strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
	default:
		req = httptest.NewRequest(method, "https://ent.example.com"+path, nil)
	}
	return req
}

func TestEveryRouteHasAnAuthClassification(t *testing.T) {
	routes := registeredRoutes(t)
	s := newTestServer(t)
	mux := http.NewServeMux()
	s.routes(mux)
	seen := map[string]bool{}
	for _, r := range routes {
		seen[r.pattern] = true
		if _, got := mux.Handler(routeRequest(r.pattern)); got != r.pattern {
			t.Errorf("%s: a request for %q reached %q instead", r.at, r.pattern, got)
		}
		_, listed := publicRoutes[r.pattern]
		switch {
		case r.guard == "" && !listed:
			t.Errorf("%s: %q has no auth guard; wrap its handler in s.auth, s.sandboxAuth, s.adminAuth or s.meta, or add it to publicRoutes with the reason it must be public", r.at, r.pattern)
		case r.guard != "" && listed:
			t.Errorf("%s: %q is guarded by s.%s but still listed in publicRoutes; remove it from the list", r.at, r.pattern, r.guard)
		}
		method, _, _ := strings.Cut(r.pattern, " ")
		bodied := method == http.MethodPost || method == http.MethodPut || method == http.MethodPatch || method == http.MethodDelete
		if bodied && (r.guard == "" || r.guard == "setupOrAdmin") {
			if _, ok := publicBodyLimits[r.pattern]; !ok {
				t.Errorf("%s: %q accepts bodies from strangers; give it a size limit and read deadline in publicBodyLimits", r.at, r.pattern)
			}
		}
	}
	for pattern := range publicRoutes {
		if !seen[pattern] {
			t.Errorf("publicRoutes lists %q, which is no longer registered", pattern)
		}
	}
	for pattern := range publicBodyLimits {
		if !seen[pattern] {
			t.Errorf("publicBodyLimits lists %q, which is no longer registered", pattern)
		}
	}
}

func serveAnonymously(t *testing.T, s *Server, pattern string) *httptest.ResponseRecorder {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, routeRequest(pattern).WithContext(ctx))
	return rec
}

func TestGuardedRoutesRefuseAnonymousRequests(t *testing.T) {
	s := newTestServer(t)
	addUser(t, s, "admin", true)
	for _, r := range registeredRoutes(t) {
		rec := serveAnonymously(t, s, r.pattern)
		if r.guard != "" {
			if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
				t.Errorf("%s: %q answered %d without credentials", r.at, r.pattern, rec.Code)
			}
			continue
		}
		if publicRoutes[r.pattern].refuses && (rec.Code < 400 || rec.Code >= 500) {
			t.Errorf("%s: %q is public but should refuse a stranger without its secret, and answered %d", r.at, r.pattern, rec.Code)
		}
	}
}

func TestNoRouteCanBeFramed(t *testing.T) {
	s := newTestServer(t)
	addUser(t, s, "admin", true)
	for _, r := range registeredRoutes(t) {
		h := serveAnonymously(t, s, r.pattern).Header()
		if h.Get("X-Frame-Options") != "DENY" || h.Get("Content-Security-Policy") != "frame-ancestors 'none'" {
			t.Errorf("%s: %q framing headers %q / %q", r.at, r.pattern, h.Get("X-Frame-Options"), h.Get("Content-Security-Policy"))
		}
		if h.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: %q has no nosniff", r.at, r.pattern)
		}
	}
}

func TestPublicBodiesAreSmall(t *testing.T) {
	s := newTestServer(t)
	req := httptest.NewRequest("POST", "https://ent.example.com/api/v1/auth/login", strings.NewReader(`{"password":"`+strings.Repeat("a", 32<<10)+`"}`))
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "too large") {
		t.Fatalf("an oversized login body: %d %s", rec.Code, rec.Body)
	}
}
