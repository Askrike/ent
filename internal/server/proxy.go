package server

import (
	"context"
	"crypto/hmac"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const (
	previewCookie       = "ent_preview"
	securePreviewCookie = "__Host-ent_preview"
)

var reservedCookies = map[string]bool{previewCookie: true, securePreviewCookie: true, sessionCookie: true, secureSessionCookie: true}

func (s *Server) previewCookieName() string {
	if s.secureCookies() {
		return securePreviewCookie
	}
	return previewCookie
}

var previewHostRe = regexp.MustCompile(`^(sb[a-z0-9]+)-([0-9]{1,5})\.`)

func (s *Server) previewTarget(host string) (string, int, bool) {
	host = strings.ToLower(host)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if !strings.HasSuffix(host, "."+s.cfg.PreviewDomain) {
		return "", 0, false
	}
	m := previewHostRe.FindStringSubmatch(host)
	if m == nil || len(host) != len(m[0])+len(s.cfg.PreviewDomain) {
		return "", 0, false
	}
	port, err := strconv.Atoi(m[2])
	if err != nil || port < 1 || port > 65535 {
		return "", 0, false
	}
	return m[1], port, true
}

func (s *Server) withPreview(next http.Handler) http.Handler {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, portStr, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			port, _ := strconv.Atoi(portStr)
			id := strings.TrimSuffix(host, ".sandbox")
			c, err := s.hub.DialAgent(ctx, id, agentproto.Request{Op: agentproto.OpTCP, Port: port, Reattach: true})
			if err != nil {
				return nil, err
			}
			return c, nil
		},
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       60 * time.Second,
		ResponseHeaderTimeout: 5 * time.Minute,
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, port, ok := s.previewTarget(r.Host)
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		s.servePreview(w, r, transport, id, port)
	})
}

func (s *Server) validPreviewToken(token, id string, port int, secret string) bool {
	exp, sig, ok := strings.Cut(token, ".")
	if !ok {
		return false
	}
	return unexpired(exp) && hmac.Equal([]byte(sig), []byte(s.previewSignature(id, port, secret, exp)))
}

func (s *Server) servePreview(w http.ResponseWriter, r *http.Request, transport http.RoundTripper, id string, port int) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer s.previewConns.track(id, port, cancel)()
	rec, err := s.store.Sandbox(r.Context(), id)
	if err != nil || rec.ID != id {
		previewError(w, http.StatusNotFound, "No such sandbox", "This preview URL does not belong to any sandbox.")
		return
	}
	hostHint := "'ent host " + rec.Name + " " + strconv.Itoa(port) + "'"
	access, err := s.store.PortAccess(r.Context(), id, port)
	if errors.Is(err, store.ErrNotFound) {
		previewError(w, http.StatusNotFound, "Port not shared", "Port "+strconv.Itoa(port)+" of "+rec.Name+" is not shared. Share it from the ent dashboard or with "+hostHint+".")
		return
	}
	if err != nil {
		previewError(w, http.StatusInternalServerError, "Preview unavailable", err.Error())
		return
	}
	if token := previewTokenFrom(r.URL.Query()); token != "" {
		valid := s.validPreviewToken(token, id, port, access.Secret)
		if !valid && !access.Public {
			title, detail := refusedPreviewLink(token, hostHint)
			previewError(w, http.StatusForbidden, title, detail)
			return
		}
		if valid {
			exp, _, _ := strings.Cut(token, ".")
			n, _ := strconv.ParseInt(exp, 10, 64)
			http.SetCookie(w, &http.Cookie{
				Name:     s.previewCookieName(),
				Value:    token,
				Path:     "/",
				HttpOnly: true,
				Secure:   s.secureCookies(),
				SameSite: http.SameSiteLaxMode,
				Expires:  time.Unix(n, 0),
			})
		}
		q := r.URL.Query()
		q.Del(previewTokenParam)
		target := "/" + strings.TrimLeft(r.URL.EscapedPath(), `/\`)
		if len(q) > 0 {
			target += "?" + q.Encode()
		}
		http.Redirect(w, r, target, http.StatusFound)
		return
	}
	if !access.Public {
		c, err := r.Cookie(s.previewCookieName())
		if err != nil || !s.validPreviewToken(c.Value, id, port, access.Secret) {
			previewError(w, http.StatusUnauthorized, "Private preview", "This port is private. Open it from the ent dashboard, or run "+hostHint+" to get a signed link.")
			return
		}
		if !s.requestFromOwnSandbox(r, id) {
			previewError(w, http.StatusForbidden, "Blocked request", "A page from another site tried to use this private preview. Open it directly instead.")
			return
		}
	}
	proxy := &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = "http"
			pr.Out.URL.Host = fmt.Sprintf("%s.sandbox:%d", id, port)
			pr.Out.Host = r.Host
			pr.SetXForwarded()
			presentSameOriginAsLocal(pr, port)
			stripReservedCookies(pr.Out)
		},
		ModifyResponse: func(res *http.Response) error {
			keepCookiesOnThisHost(res.Header)
			dropSiteWideHeaders(res.Header)
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			nothingListening(w, r, rec.Name, rec.State, port)
		},
	}
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		s.activity.touch(id, activityPreview)
	} else {
		defer s.activity.hold(id, activityPreview)()
	}
	proxy.ServeHTTP(w, r.WithContext(ctx))
}

func refusedPreviewLink(token, hostHint string) (string, string) {
	next := " Ask whoever shared it for a new one. If the sandbox is yours, get one from the dashboard or with " + hostHint + "."
	exp, _, _ := strings.Cut(token, ".")
	if n, err := strconv.ParseInt(exp, 10, 64); err == nil && time.Now().Unix() > n {
		return "Link expired", "This private link has expired." + next
	}
	return "Link no longer works", "This private link was replaced by a newer one." + next
}

func presentSameOriginAsLocal(pr *httputil.ProxyRequest, port int) {
	websocket := strings.EqualFold(pr.In.Header.Get("Upgrade"), "websocket")
	safe := pr.In.Method == http.MethodGet || pr.In.Method == http.MethodHead || pr.In.Method == http.MethodOptions
	if !websocket && !safe {
		return
	}
	origin, err := url.Parse(pr.In.Header.Get("Origin"))
	if err != nil || !strings.EqualFold(origin.Host, pr.In.Host) {
		return
	}
	local := fmt.Sprintf("localhost:%d", port)
	pr.Out.Header.Set("Origin", "http://"+local)
	if websocket {
		pr.Out.Host = local
	}
}

func (s *Server) requestFromOwnSandbox(r *http.Request, id string) bool {
	websocket := strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
	safe := r.Method == http.MethodGet || r.Method == http.MethodHead
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-site", "cross-site":
		if r.Header.Get("Sec-Fetch-Mode") == "navigate" && r.Header.Get("Sec-Fetch-Dest") == "document" && safe && !websocket {
			return true
		}
		return s.initiatorInSandbox(r, id)
	}
	if (websocket || !safe) && r.Header.Get("Origin") != "" {
		return s.initiatorInSandbox(r, id)
	}
	return true
}

func (s *Server) initiatorInSandbox(r *http.Request, id string) bool {
	for _, header := range []string{"Origin", "Referer"} {
		u, err := url.Parse(r.Header.Get(header))
		if err != nil || u.Host == "" {
			continue
		}
		owner, _, ok := s.previewTarget(u.Host)
		return ok && owner == id
	}
	return false
}

func stripReservedCookies(r *http.Request) {
	var kept []string
	for _, header := range r.Header.Values("Cookie") {
		for _, part := range strings.Split(header, ";") {
			name, _, _ := strings.Cut(strings.TrimSpace(part), "=")
			if part = strings.TrimSpace(part); part != "" && !reservedCookies[strings.TrimSpace(name)] {
				kept = append(kept, part)
			}
		}
	}
	r.Header.Del("Cookie")
	if len(kept) > 0 {
		r.Header.Set("Cookie", strings.Join(kept, "; "))
	}
}

func keepCookiesOnThisHost(h http.Header) {
	var kept []string
	for _, cookie := range h.Values("Set-Cookie") {
		name, _, _ := strings.Cut(cookie, "=")
		if reservedCookies[strings.TrimSpace(name)] {
			continue
		}
		var parts []string
		for _, part := range strings.Split(cookie, ";") {
			if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(part)), "domain=") {
				parts = append(parts, part)
			}
		}
		kept = append(kept, strings.Join(parts, ";"))
	}
	h.Del("Set-Cookie")
	for _, cookie := range kept {
		h.Add("Set-Cookie", cookie)
	}
}

var siteWideHeaders = []string{"Clear-Site-Data", "Alt-Svc", "Set-Cookie2", "Public-Key-Pins", "Public-Key-Pins-Report-Only"}

func dropSiteWideHeaders(h http.Header) {
	for _, name := range siteWideHeaders {
		h.Del(name)
	}
}

const previewWaitingHeader = "X-Ent-Preview-Waiting"

const reloadWhenTheAppAnswers = `<script>(()=>{let delay=1500,until=Date.now()+600000;let retry=()=>{if(Date.now()<until)setTimeout(check,delay=Math.min(delay*1.4,10000))};let check=()=>fetch(location.href,{method:'HEAD',cache:'no-store',credentials:'same-origin'}).then(r=>{if(r.headers.has('` + previewWaitingHeader + `'))retry();else location.reload()},retry);retry()})()</script>`

func nothingListening(w http.ResponseWriter, r *http.Request, name string, state api.SandboxState, port int) {
	w.Header().Set(previewWaitingHeader, "1")
	w.Header().Set("Cache-Control", "no-store")
	title := "Nothing is listening"
	msg := fmt.Sprintf("Nothing in %s answers on port %d yet. Start your app on port %d inside the sandbox; this page opens it as soon as it answers.", name, port, port)
	if state != api.SandboxRunning {
		title = name + " is not running"
		msg = fmt.Sprintf("Start it from the ent dashboard or with 'ent start %s'. This page opens your app once it answers on port %d.", name, port)
	}
	head := ""
	if r.Method == http.MethodGet && strings.Contains(r.Header.Get("Accept"), "text/html") {
		head = reloadWhenTheAppAnswers
	}
	errorPage(w, http.StatusBadGateway, title, msg, head)
}

func previewError(w http.ResponseWriter, status int, title, msg string) {
	errorPage(w, status, title, msg, "")
}

func errorPage(w http.ResponseWriter, status int, title, msg, head string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">%s<title>%s · ent</title><style>:root{color-scheme:light dark}body{margin:0;min-height:100vh;display:grid;place-items:center;background:#fff;color:#171717;font:14px/1.5 ui-sans-serif,system-ui,-apple-system,'Segoe UI',Roboto,sans-serif;-webkit-font-smoothing:antialiased}main{max-width:440px;padding:32px}h1{font-size:18px;font-weight:600;letter-spacing:-.01em;margin:0 0 6px}p{color:#5f5f5f;margin:0}.k{display:inline-block;margin-bottom:20px;font-weight:600;color:#171717}@media (prefers-color-scheme:dark){body{background:#0a0a0a;color:#ededed}p{color:#a1a1a1}.k{color:#ededed}}</style></head><body><main><div class="k">ent</div><h1>%s</h1><p>%s</p></main></body></html>`, head, htmlEscape(title), htmlEscape(title), htmlEscape(msg))
}

func htmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;")
	return r.Replace(s)
}

type previewConns struct {
	mu   sync.Mutex
	next int
	open map[string]map[int]context.CancelFunc
}

func previewKey(id string, port int) string {
	return id + ":" + strconv.Itoa(port)
}

func (c *previewConns) track(id string, port int, cancel context.CancelFunc) (untrack func()) {
	key := previewKey(id, port)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.open == nil {
		c.open = map[string]map[int]context.CancelFunc{}
	}
	if c.open[key] == nil {
		c.open[key] = map[int]context.CancelFunc{}
	}
	n := c.next
	c.next++
	c.open[key][n] = cancel
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(c.open[key], n)
		if len(c.open[key]) == 0 {
			delete(c.open, key)
		}
	}
}

func (c *previewConns) closePort(id string, port int) {
	c.close(func(key string) bool { return key == previewKey(id, port) })
}

func (c *previewConns) closeSandbox(id string) {
	c.close(func(key string) bool { return strings.HasPrefix(key, id+":") })
}

func (c *previewConns) close(match func(key string) bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, conns := range c.open {
		if !match(key) {
			continue
		}
		for _, cancel := range conns {
			cancel()
		}
		delete(c.open, key)
	}
}
