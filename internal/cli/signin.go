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
	cmd := &cobra.Command{
		Use:     "signin <request-id>",
		GroupID: "access",
		Short:   "Copy a site's sign-in from a browser on this computer into a sandbox's Chrome",
		Long: "When Claude in a sandbox asks you to sign in to a site, this copies that site's cookies from Chrome, Firefox or Safari on this computer into the sandbox's Chrome, so the sandbox is signed in as you.\n" +
			"Only cookies for the site (and the sign-in domains it uses) are copied, and Claude never sees them. bat claude does this for you when you pick Import in Claude's prompt.",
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
			if browser == "" && isTTY(os.Stdin) {
				browser, err = chooseBrowser(sources, req)
				if err != nil {
					return err
				}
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
	return cmd
}

func chooseBrowser(sources []browsercookies.Source, req api.SiteLoginRequest) (string, error) {
	type option struct {
		label string
		count int
	}
	var options []option
	for _, s := range sources {
		cookies, err := browsercookies.Read(s, req.Domains)
		if err != nil || len(cookies) == 0 {
			continue
		}
		options = append(options, option{s.Label(), len(cookies)})
	}
	switch len(options) {
	case 0:
		return "", fmt.Errorf("none of your browsers has %s cookies: sign in to %s in your browser first", req.Site, req.Site)
	case 1:
		return options[0].label, nil
	}
	items := make([]string, len(options))
	for i, o := range options {
		items[i] = fmt.Sprintf("%s  %s", o.label, dim(fmt.Sprintf("%d cookies", o.count)))
	}
	i, err := pick("Copy your "+req.Site+" sign-in from", items, 0)
	if err != nil {
		return "", err
	}
	return options[i].label, nil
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

type loginWatcher struct {
	c        *client.Client
	sandbox  string
	terminal string
	sources  []browsercookies.Source
	mu       sync.Mutex
	handled  map[string]bool
}

func watchLogins(ctx context.Context, c *client.Client, sandbox string) func() {
	ctx, cancel := context.WithCancel(ctx)
	w := &loginWatcher{c: c, sandbox: sandbox, terminal: "t_" + client.NewSessionID()[:12], handled: map[string]bool{}}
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
	if r.State != api.LoginImporting {
		return
	}
	w.mu.Lock()
	key := r.ID + "/" + r.Browser + "/" + r.UpdatedAt.String()
	if w.handled[key] {
		w.mu.Unlock()
		return
	}
	w.handled[key] = true
	w.mu.Unlock()
	importCookies(ctx, w.c, r, w.sources, r.Browser)
}

func cmpOr(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}
