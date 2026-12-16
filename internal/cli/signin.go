package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/browsercookies"
	"github.com/Askrike/ent/internal/client"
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
			"It asks before it reads your browser. Only cookies for the site (and the sign-in domains it uses) are copied, and Claude never sees them. ent claude asks the same question in your terminal when you pick Copy my sign-in.",
		Example: "  ent signin lr_ab12cd34ef\n  ent signin lr_ab12cd34ef --from firefox",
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
			browser := canonicalBrowser(sources, from)
			if browser == "" {
				browser, err = chooseBrowser(sources, req)
				if err != nil {
					return err
				}
			}
			if browsercookies.NeedsAccess(sources, browser) {
				browser, err = whenSafariIsLocked(ctx, c, req, sources, browser)
				if err != nil || browser == "" {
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
	browsers := rankForSite(sources, req.Domains)
	if len(browsers) == 1 || !isTTY(os.Stdin) {
		return browsers[0].name, nil
	}
	labels := make([]string, len(browsers))
	for i, b := range browsers {
		labels[i] = b.name
		switch {
		case b.locked:
			labels[i] += "  " + dim("needs Full Disk Access")
		case !b.signedIn:
			labels[i] += "  " + dim("no "+req.Site+" cookies")
		}
	}
	i, err := pick("Copy your "+req.Site+" sign-in from", labels, 0)
	if err != nil {
		return "", err
	}
	return browsers[i].name, nil
}

type browserChoice struct {
	name     string
	locked   bool
	signedIn bool
}

func rankForSite(sources []browsercookies.Source, domains []string) []browserChoice {
	withCookies := browsercookies.Alternatives(sources, "", domains)
	var out []browserChoice
	for _, name := range browsercookies.Browsers(sources) {
		out = append(out, browserChoice{name: name, locked: browsercookies.NeedsAccess(sources, name), signedIn: slices.Contains(withCookies, name)})
	}
	slices.SortStableFunc(out, func(a, b browserChoice) int {
		return rankChoice(a) - rankChoice(b)
	})
	return out
}

func rankChoice(b browserChoice) int {
	switch {
	case b.signedIn:
		return 0
	case b.locked:
		return 1
	}
	return 2
}

func canonicalBrowser(sources []browsercookies.Source, name string) string {
	for _, s := range sources {
		if strings.EqualFold(s.Browser, name) {
			return s.Browser
		}
		if strings.EqualFold(s.Label(), name) {
			return s.Label()
		}
	}
	return name
}

func fullDiskAccessDetail(app string) string {
	return "Safari's cookies need Full Disk Access, which " + cmpOr(app, "your terminal app") + " doesn't have."
}

func fullDiskAccessSteps(app, again string) []string {
	app = cmpOr(app, "your terminal app")
	return []string{
		"Turn it on in System Settings, then quit and reopen " + app + " and run " + again + ". The sign-in stays open.",
		"Anything you run in " + app + " can then read all your files.",
	}
}

func lockedImport(req api.SiteLoginRequest, sources []browsercookies.Source, browser, app string) api.CookieImport {
	return api.CookieImport{
		Browser:      cmpOr(browser, "Safari"),
		Cookies:      []api.BrowserCookie{},
		Error:        fullDiskAccessDetail(app),
		Problem:      api.ProblemFullDiskAccess,
		App:          app,
		Alternatives: browsercookies.Alternatives(sources, cmpOr(browser, "Safari"), req.Domains),
	}
}

func whenSafariIsLocked(ctx context.Context, c *client.Client, req api.SiteLoginRequest, sources []browsercookies.Source, browser string) (string, error) {
	app := browsercookies.TerminalApp()
	blocked := lockedImport(req, sources, browser, app)
	fmt.Fprintln(os.Stderr, yellow("! ")+blocked.Error)
	for _, line := range fullDiskAccessSteps(app, "ent signin "+req.ID+" again") {
		fmt.Fprintln(os.Stderr, "  "+dim(line))
	}
	reportLocked := func() error {
		return c.Do(ctx, http.MethodPost, loginRequestPath(req)+"/cookies", blocked, nil)
	}
	if !isTTY(os.Stdin) {
		reportLocked()
		return "", errors.New("nothing was copied")
	}
	var options []string
	for _, alt := range blocked.Alternatives {
		options = append(options, "Copy from "+alt+" instead")
	}
	options = append(options, "Open Full Disk Access settings", "Not now")
	i, err := pick("What now?", options, 0)
	if err != nil {
		return "", err
	}
	switch {
	case i < len(blocked.Alternatives):
		return blocked.Alternatives[i], nil
	case options[i] == "Open Full Disk Access settings":
		if err := browsercookies.OpenFullDiskAccess(); err != nil {
			info("open System Settings → Privacy & Security → Full Disk Access")
		}
		reportLocked()
		info("turn on %s there, quit and reopen it, then run %s", bold(cmpOr(app, "your terminal app")), cyan("ent signin "+req.ID))
		return "", nil
	}
	reportLocked()
	info("nothing was copied; the sign-in card still offers %s, which needs no permissions", bold("Sign in on a remote desktop"))
	return "", nil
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
	if errors.Is(err, browsercookies.ErrNeedsFullDiskAccess) && len(cookies) == 0 {
		in = lockedImport(req, sources, cmpOr(browser, "Safari"), browsercookies.TerminalApp())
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
	terminalEnvVar  = "ENT_TERMINAL"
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
		if err := w.c.Do(ctx, http.MethodPost, "/api/v1/sandboxes/"+w.sandbox+"/terminals", map[string]any{"terminal": w.terminal, "browsers": browsercookies.Browsers(w.sources), "needsAccess": browsercookies.BlockedBrowsers(w.sources)}, &pending); err == nil {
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
	if browsercookies.NeedsAccess(browsercookies.Sources(), r.Browser) {
		w.askForFullDiskAccess(ctx, r)
		return
	}
	res, err := w.popup(ctx, w.confirmScript(r))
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
		w.c.Do(ctx, http.MethodPost, loginRequestPath(current)+"/cookies", api.CookieImport{Browser: cmpOr(current.Browser, "your browser"), Cookies: []api.BrowserCookie{}, Error: "Could not ask in your terminal. Run ent signin " + current.ID + " on your computer instead."}, nil)
	default:
		w.c.Do(ctx, http.MethodPost, loginRequestPath(current)+"/cookies", api.CookieImport{Browser: cmpOr(current.Browser, "your browser"), Cookies: []api.BrowserCookie{}, Error: "You said no on your computer, so nothing was copied."}, nil)
	}
}

const (
	accessOpenSettings = 0
	accessUseOther     = 10
)

func (w *loginWatcher) askForFullDiskAccess(ctx context.Context, r api.SiteLoginRequest) {
	sources := browsercookies.Sources()
	blocked := lockedImport(r, sources, r.Browser, browsercookies.TerminalApp())
	res, err := w.popup(ctx, w.fullDiskAccessScript(blocked))
	if err != nil || ctx.Err() != nil {
		return
	}
	var current api.SiteLoginRequest
	if err := w.c.Do(ctx, http.MethodGet, "/api/v1/login-requests/"+r.ID, nil, &current); err != nil || current.State != api.LoginImporting {
		return
	}
	switch {
	case res.ExitCode == accessUseOther && len(blocked.Alternatives) > 0:
		importCookies(ctx, w.c, current, sources, blocked.Alternatives[0])
		return
	case res.ExitCode == accessOpenSettings:
		browsercookies.OpenFullDiskAccess()
	}
	w.c.Do(ctx, http.MethodPost, loginRequestPath(current)+"/cookies", blocked, nil)
}

func (w *loginWatcher) fullDiskAccessScript(blocked api.CookieImport) string {
	lines := wrap(blocked.Error+" "+strings.Join(fullDiskAccessSteps(blocked.App, "ent\u00a0claude\u00a0-c"), " "), popupWidth-6)
	for i := range lines {
		lines[i] = strings.ReplaceAll(lines[i], "\u00a0", " ")
	}
	lines = append(lines, "")
	keys := `case "$key" in o|O) exit 0;; `
	if len(blocked.Alternatives) > 0 {
		lines = append(lines, "c  copy from "+blocked.Alternatives[0]+" instead")
		keys += fmt.Sprintf(`c|C) exit %d;; `, accessUseOther)
	}
	lines = append(lines, "o  open Full Disk Access settings", "any other key  not now  ")
	keys += `*) exit 1;; esac`
	text := "\n  " + strings.Join(lines, "\n  ")
	question := fmt.Sprintf("printf '%%s' %s; IFS= read -rsn1 key; %s", shellQuote(text), keys)
	return w.findClient() + fmt.Sprintf(`[ -n "$tty" ] || exit %d
exec tmux display-popup -c "$tty" -w %d -h %d -T ' ent ' -E %s
`, confirmNoClient, popupWidth, len(lines)+4, shellQuote("bash -c "+shellQuote(question)))
}

func wrap(text string, width int) []string {
	var lines []string
	line := ""
	for _, word := range strings.Split(text, " ") {
		if word == "" {
			continue
		}
		if line != "" && len([]rune(line))+1+len([]rune(word)) > width {
			lines = append(lines, line)
			line = ""
		}
		if line != "" {
			line += " "
		}
		line += word
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}

func (w *loginWatcher) popup(ctx context.Context, script string) (api.ExecResult, error) {
	for attempt := 0; ; attempt++ {
		res, err := w.c.Exec(ctx, w.sandbox, api.ExecRequest{Command: script, Timeout: int(confirmTimeout / time.Second)})
		if err != nil || res.ExitCode != confirmNoClient || attempt == 5 {
			return res, err
		}
		select {
		case <-ctx.Done():
			return res, ctx.Err()
		case <-time.After(2 * time.Second):
		}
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
exec tmux display-popup -c "$tty" -w %d -h %d -T ' ent ' -E %s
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
