package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/browsercookies"
	"github.com/anforsm/bat.dev/internal/client"
)

const terminalHeartbeat = 30 * time.Second

func signinCmd() *cobra.Command {
	var from string
	var yes bool
	cmd := &cobra.Command{
		Use:     "signin <request-id>",
		GroupID: "access",
		Short:   "Copy a site's sign-in from a browser on this computer into a sandbox's Chrome",
		Long: "When Claude in a sandbox asks you to sign in to a site, this copies that site's cookies from Chrome, Firefox or Safari on this computer into the sandbox's Chrome, so the sandbox is signed in as you.\n" +
			"It asks before it reads your browser. Only cookies for the site (and the sign-in domains it uses) are copied, and Claude never sees them. bat claude asks the same question in your terminal when you pick Copy my sign-in.",
		Example: "  bat signin lr_ab12cd34ef\n  bat signin lr_ab12cd34ef --from firefox",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			var req api.SiteLoginRequest
			if err := c.Do(ctx, http.MethodGet, "/api/v1/login-requests/"+args[0], nil, &req); err != nil {
				return err
			}
			sources := browsercookies.Sources()
			if len(sources) == 0 {
				return errors.New("found no Chrome, Firefox or Safari profile on this computer")
			}
			browser := from
			if browser == "" {
				browser, err = chooseBrowser(sources, req)
				if err != nil {
					return err
				}
			}
			if err := confirm(yes, importQuestion(req, browser)); err != nil {
				return err
			}
			out, err := importCookies(ctx, c, req, sources, browser)
			if err != nil {
				return err
			}
			if out.State == api.LoginFailed {
				return errors.New(out.Detail)
			}
			success("copied your %s sign-in into %s's Chrome", bold(req.Site), bold(req.SandboxName))
			return nil
		},
	}
	cmd.Flags().StringVar(&from, "from", "", "browser to copy from: chrome, firefox, safari, brave, edge or chromium")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "copy without asking first")
	return cmd
}

func importQuestion(req api.SiteLoginRequest, browser string) string {
	return fmt.Sprintf("Copy your %s sign-in from %s on this computer into %s's Chrome?", req.Site, cmpOr(browser, "your browser"), req.SandboxName)
}

func chooseBrowser(sources []browsercookies.Source, req api.SiteLoginRequest) (string, error) {
	browsers := browsercookies.Browsers(sources)
	if len(browsers) == 1 || !isTTY(os.Stdin) {
		return browsers[0], nil
	}
	i, err := pick("Copy your "+req.Site+" sign-in from", browsers, 0)
	if err != nil {
		return "", err
	}
	return browsers[i], nil
}

func importCookies(ctx context.Context, c *client.Client, req api.SiteLoginRequest, sources []browsercookies.Source, browser string) (api.SiteLoginRequest, error) {
	src, cookies, err := browsercookies.BestSource(sources, browser, req.Domains)
	label := browser
	if src.Browser != "" {
		label = src.Label()
	}
	in := api.CookieImport{Browser: cmpOr(label, "your browsers"), Cookies: cookies}
	if err != nil && len(cookies) == 0 {
		in.Error = err.Error()
	}
	if in.Cookies == nil {
		in.Cookies = []api.BrowserCookie{}
	}
	var out api.SiteLoginRequest
	err = c.Do(ctx, http.MethodPost, loginRequestPath(req)+"/cookies", in, &out)
	return out, err
}

func loginRequestPath(req api.SiteLoginRequest) string {
	return "/api/v1/sandboxes/" + req.SandboxID + "/login-requests/" + req.ID
}

const (
	terminalEnvVar  = "BAT_TERMINAL"
	confirmTimeout  = 10 * time.Minute
	confirmNoClient = 3
	confirmYes      = 0
	popupWidth      = 64
	popupHeight     = 11
)

func newTerminalID() string {
	return "t_" + strings.ReplaceAll(client.NewSessionID(), "-", "")[:12]
}

func terminalEnv(terminal string) map[string]string {
	return map[string]string{terminalEnvVar: terminal}
}

type loginWatcher struct {
	c        *client.Client
	sandbox  string
	terminal string
	sources  []browsercookies.Source
	mu       sync.Mutex
	asking   map[string]bool
}

func watchLogins(ctx context.Context, c *client.Client, sandbox, terminal string) func() {
	ctx, cancel := context.WithCancel(ctx)
	w := &loginWatcher{c: c, sandbox: sandbox, terminal: terminal, asking: map[string]bool{}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.sources = browsercookies.Sources()
		if len(w.sources) == 0 {
			return
		}
		go w.heartbeat(ctx)
		w.follow(ctx)
	}()
	return func() {
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
		goneCtx, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		c.Do(goneCtx, http.MethodPost, "/api/v1/sandboxes/"+sandbox+"/terminals", map[string]any{"terminal": w.terminal, "gone": true}, nil)
	}
}

func (w *loginWatcher) heartbeat(ctx context.Context) {
	t := time.NewTicker(terminalHeartbeat)
	defer t.Stop()
	for {
		var pending []api.SiteLoginRequest
		if err := w.c.Do(ctx, http.MethodPost, "/api/v1/sandboxes/"+w.sandbox+"/terminals", map[string]any{"terminal": w.terminal, "browsers": browsercookies.Browsers(w.sources)}, &pending); err == nil {
			for _, r := range pending {
				w.consider(ctx, r)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (w *loginWatcher) follow(ctx context.Context) {
	for ctx.Err() == nil {
		w.stream(ctx)
		select {
		case <-ctx.Done():
		case <-time.After(3 * time.Second):
		}
	}
}

func (w *loginWatcher) stream(ctx context.Context) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, w.c.URL+"/api/v1/events", nil)
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+w.c.Token)
	req.Header.Set("Accept", "text/event-stream")
	resp, err := w.c.HTTP.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for sc.Scan() {
		data, ok := strings.CutPrefix(sc.Text(), "data: ")
		if !ok {
			continue
		}
		var e api.Event
		if json.Unmarshal([]byte(data), &e) != nil || e.Type != "login_request" || e.LoginRequest == nil {
			continue
		}
		if e.LoginRequest.SandboxName != w.sandbox && e.LoginRequest.SandboxID != w.sandbox {
			continue
		}
		w.consider(ctx, *e.LoginRequest)
	}
}

func (w *loginWatcher) consider(ctx context.Context, r api.SiteLoginRequest) {
	w.mu.Lock()
	asking := w.asking[r.ID]
	start := r.State == api.LoginImporting && !asking && w.hasBrowser(r.Browser)
	if start {
		w.asking[r.ID] = true
	}
	w.mu.Unlock()
	if asking && r.State != api.LoginImporting {
		w.closePopup(ctx)
		return
	}
	if start {
		go w.confirmAndImport(ctx, r)
	}
}

func (w *loginWatcher) hasBrowser(browser string) bool {
	if browser == "" {
		return true
	}
	for _, s := range w.sources {
		if strings.EqualFold(s.Browser, browser) || strings.EqualFold(s.Label(), browser) {
			return true
		}
	}
	return false
}

func (w *loginWatcher) confirmAndImport(ctx context.Context, r api.SiteLoginRequest) {
	defer func() {
		w.mu.Lock()
		delete(w.asking, r.ID)
		w.mu.Unlock()
	}()
	res, err := w.c.Exec(ctx, w.sandbox, api.ExecRequest{Command: w.confirmScript(r), Timeout: int(confirmTimeout / time.Second)})
	if err != nil || ctx.Err() != nil {
		return
	}
	var current api.SiteLoginRequest
	if err := w.c.Do(ctx, http.MethodGet, "/api/v1/login-requests/"+r.ID, nil, &current); err != nil || current.State != api.LoginImporting {
		return
	}
	switch res.ExitCode {
	case confirmYes:
		importCookies(ctx, w.c, current, w.sources, current.Browser)
	case confirmNoClient:
		w.c.Do(ctx, http.MethodPost, loginRequestPath(current)+"/cookies", api.CookieImport{Browser: cmpOr(current.Browser, "your browser"), Cookies: []api.BrowserCookie{}, Error: "Could not ask in your terminal. Run bat signin " + current.ID + " on your computer instead."}, nil)
	default:
		w.c.Do(ctx, http.MethodPost, loginRequestPath(current)+"/cookies", api.CookieImport{Browser: cmpOr(current.Browser, "your browser"), Cookies: []api.BrowserCookie{}, Error: "You said no on your computer, so nothing was copied."}, nil)
	}
}

func (w *loginWatcher) findClient() string {
	return fmt.Sprintf(`tty=""
for c in $(tmux list-clients -F '#{client_pid}:#{client_tty}' 2>/dev/null); do
  if tr '\0' '\n' < "/proc/${c%%%%:*}/environ" 2>/dev/null | grep -qx %s; then tty="${c#*:}"; fi
done
`, shellQuote(terminalEnvVar+"="+w.terminal))
}

func (w *loginWatcher) confirmScript(r api.SiteLoginRequest) string {
	question := fmt.Sprintf("printf '\\n  Copy your %%s sign-in from %%s\\n  on this computer into %%s?\\n\\n  Only %%s cookies are copied.\\n  Claude never sees them.\\n\\n  y  yes      any other key  no  ' %s %s %s %s; IFS= read -rsn1 key; [ \"$key\" = y ] || [ \"$key\" = Y ]",
		shellQuote(r.Site), shellQuote(cmpOr(r.Browser, "your browser")), shellQuote(r.SandboxName), shellQuote(r.Site))
	return w.findClient() + fmt.Sprintf(`[ -n "$tty" ] || exit %d
exec tmux display-popup -c "$tty" -w %d -h %d -T ' båt ' -E %s
`, confirmNoClient, popupWidth, popupHeight, shellQuote("bash -c "+shellQuote(question)))
}

func (w *loginWatcher) closePopup(ctx context.Context) {
	w.c.Exec(context.WithoutCancel(ctx), w.sandbox, api.ExecRequest{Command: w.findClient() + `[ -n "$tty" ] && tmux display-popup -C -c "$tty"` + "\n", Timeout: 10})
}

func cmpOr(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}
