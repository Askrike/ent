package sandboxtools

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/metadata"
	"github.com/Askrike/ent/internal/secretredact"
)

const LoginInstructions = `request_login is always the first step of a sign-in: it checks the logins the user saved in their ent password manager (Settings → Password manager) and returns a matching one at once without asking the user, and shows them a card only when none fits. So when a website shows a sign-in page, a sign-in wall, a "confirm you're not a bot" page, or content that needs the user's account, call request_login with the site and a short reason straight away: do not first tell the user you are signed out, ask whether you may, assume no login is saved, or reach for connect_app when the user wants you to use the browser. Call it too when the user asks you to sign in or log in, and when they want a site people normally use signed in (YouTube, Gmail, GitHub, X and the like) and it isn't: open it, then offer request_login in one line. Never tell the user to sign in on the desktop themselves; request_login already offers that, live in its card, besides copying their sign-in from their own browser. The user answers in the ent dashboard or in their terminal: they sign in themselves in this sandbox's Chrome, copy the site's cookies from the browser on their own computer, or hand over a login that you never see. Look at the sign-in page first and pass request_login the fields it really asks for (only a password, a customer number and a PIN, an email and a security answer, and so on), so the user's form matches the site. When the user saved a login for the site and granted it to this sandbox, request_login returns it at once without asking, so call it again whenever a site has signed you out. Never ask the user for passwords, codes or cookies in the chat. When request_login returns a login, open the site's sign-in page in your browser and type each field it lists with fill_secret, one field at a time: pass the field's CSS selector, or click the field and wait for that click to finish before calling fill_secret. A sign-in through request_login is copied into your own browser window as well, so reload the page there afterwards. When it reports that a sign-in failed, tell the user what went wrong in one sentence and offer the way it suggests. After fill_secret, look at that page with screenshots rather than snapshots until the form is submitted: snapshots, evaluated scripts and network logs show input values, and ent masks the typed values there as •••• only as a safety net. When you sign up on a website for an account you will own (a test account for an app you build, or a service the user asked you to register for), call create_login with the site and the username before the password step: ent generates a strong password, saves the login in the user's Settings → Password manager marked as created by you, and you type it into the form with fill_secret (field "password", once per password input), so it never appears in this conversation. Never make up, print or write down a password yourself. When a site shows you a secret that account needs later (an API key, recovery codes, a 2FA setup key), save it with save_login and do not repeat it in your replies. When you sign up to a site with a Continue with Google, GitHub, Microsoft or Apple button, call save_login with via (such as google.com) and username (that account's email), so the user's ent password manager shows the account.`

const (
	loginWaitTimeout = 20 * time.Minute
	LoginToolTimeout = loginWaitTimeout + time.Minute
	signInWidth      = 480
	signInHeight     = 860
	loginRetryPause  = 2 * time.Second
)

type RequestLoginInput struct {
	Site   string           `json:"site"`
	Reason string           `json:"reason"`
	URL    string           `json:"url,omitempty"`
	Fields []api.LoginField `json:"fields,omitempty"`
	Ask    bool             `json:"ask,omitempty"`
}

type FillSecretInput struct {
	Login    string `json:"login"`
	Field    string `json:"field"`
	Selector string `json:"selector,omitempty"`
	Submit   bool   `json:"submit,omitempty"`
}

type Elicitation struct {
	Mode          string
	Message       string
	Schema        map[string]any
	URL           string
	ElicitationID string
}

type ElicitAnswer struct {
	Action  string
	Content map[string]any
}

type LoginAsker interface {
	CanAsk(mode string) bool
	Ask(ctx context.Context, e Elicitation) (ElicitAnswer, error)
	Progress(message string)
}

type LoginCall struct {
	ToolUseID string
	ClaudeID  string
	Asker     LoginAsker
}

type LoginRequester func(ctx context.Context, method, path string, body, out any) error

type grantedLogin struct {
	ID         string           `json:"id"`
	Site       string           `json:"site"`
	HasTOTP    bool             `json:"hasTotp"`
	Fields     []api.LoginField `json:"fields"`
	Via        string           `json:"via,omitempty"`
	Account    string           `json:"account,omitempty"`
	OtherSites []string         `json:"otherSites,omitempty"`
}

func (g grantedLogin) sites() []string {
	return append([]string{g.Site}, g.OtherSites...)
}

func (g grantedLogin) filledFields() []api.LoginField {
	if len(g.Fields) > 0 {
		return g.Fields
	}
	return legacyFields(g.HasTOTP)
}

func legacyFields(hasTOTP bool) []api.LoginField {
	fields := api.DefaultLoginFields()
	if !hasTOTP {
		fields = fields[:2]
	}
	return fields
}

type signInSession struct {
	targetID string
	baseline map[string]string
}

var signIns sync.Map

type loginFlow struct {
	call    LoginCall
	request LoginRequester
}

func (f loginFlow) report(ctx context.Context, rid string, p api.SiteLoginProgress) (api.SiteLoginRequest, error) {
	var out api.SiteLoginRequest
	err := f.request(context.WithoutCancel(ctx), http.MethodPost, "/v1/login-requests/"+rid, p, &out)
	return out, err
}

func RequestLogin(ctx context.Context, call LoginCall, in RequestLoginInput) (string, error) {
	return loginFlow{call: call, request: metadata.RequestContext}.run(ctx, in)
}

func (f loginFlow) run(ctx context.Context, in RequestLoginInput) (string, error) {
	if strings.TrimSpace(in.Site) == "" {
		return "", errors.New("site is required, for example youtube.com")
	}
	if len(in.Fields) > 0 {
		if _, err := api.NormalizeLoginFields(in.Fields); err != nil {
			return "", err
		}
	}
	create := api.SiteLoginCreate{Site: in.Site, Reason: in.Reason, URL: in.URL, Fields: in.Fields, ToolUseID: f.call.ToolUseID, ClaudeID: f.call.ClaudeID}
	if !in.Ask {
		if saved, ok := f.savedLoginFor(ctx, in.Site, in.Fields); ok {
			var created api.SiteLoginRequest
			if err := f.request(ctx, http.MethodPost, "/v1/login-requests", create, &created); err == nil {
				f.report(ctx, created.ID, api.SiteLoginProgress{State: api.LoginCredentials, Method: api.LoginMethodPassword, LoginID: saved.ID, Detail: "Claude signs in with your saved login"})
			}
			if saved.Via != "" {
				return viaResult(in.Site, saved.Via, saved.Account, true), nil
			}
			return credentialsResult(in.Site, saved.ID, saved.filledFields(), true), nil
		}
	}
	var created api.SiteLoginRequest
	if err := f.request(ctx, http.MethodPost, "/v1/login-requests", create, &created); err != nil {
		return "", fmt.Errorf("could not ask the user: %w", err)
	}
	prepareSignIn(ctx, f, created)
	return f.wait(ctx, created)
}

func prepareSignIn(ctx context.Context, f loginFlow, r api.SiteLoginRequest) {
	cdp, err := dialBrowser(ctx)
	if err != nil {
		return
	}
	defer cdp.Close()
	baseline := map[string]string{}
	if cookies, err := cdp.cookies(ctx); err == nil {
		baseline = cookieFingerprint(cookies, r.Domains)
	}
	target, bounds, err := cdp.openWindow(ctx, r.URL, windowBounds{Left: 0, Top: 0, Width: signInWidth, Height: signInHeight})
	if err != nil {
		return
	}
	signIns.Store(r.ID, signInSession{targetID: target, baseline: baseline})
	left, right, top, bottom := frameExtents(bounds)
	visible := api.ScreenRect{X: bounds.Left + left, Y: bounds.Top + top, Width: bounds.Width - left - right, Height: bounds.Height - top - bottom}
	f.report(ctx, r.ID, api.SiteLoginProgress{Window: &visible})
}

func closeSignInWindow(id string) {
	s, ok := signIns.LoadAndDelete(id)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cdp, err := dialBrowser(ctx)
	if err != nil {
		return
	}
	defer cdp.Close()
	cdp.call(ctx, "", "Target.closeTarget", map[string]any{"targetId": s.(signInSession).targetID}, nil)
}

func cookieFingerprint(cookies []cdpCookie, domains []string) map[string]string {
	out := map[string]string{}
	for _, c := range cookies {
		if !hostIn(c.Domain, domains) {
			continue
		}
		sum := sha256.Sum256([]byte(c.Value))
		out[c.Domain+"\x00"+c.Name] = fmt.Sprintf("%x", sum[:8])
	}
	return out
}

func hostIn(host string, domains []string) bool {
	return api.HostUnder(host, domains)
}

type loginEvent struct {
	wait   *api.SiteLoginWait
	gone   bool
	prompt string
	answer *ElicitAnswer
	err    error
}

func (f loginFlow) poll(ctx context.Context, rid string, events chan<- loginEvent) {
	since := ""
	for ctx.Err() == nil {
		var wait api.SiteLoginWait
		err := f.request(ctx, http.MethodGet, "/v1/login-requests/"+rid+"?since="+url.QueryEscape(since), nil, &wait)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if strings.Contains(err.Error(), "login request not found") {
				events <- loginEvent{gone: true}
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(loginRetryPause):
			}
			continue
		}
		since = wait.Request.State
		select {
		case events <- loginEvent{wait: &wait}:
		case <-ctx.Done():
			return
		}
	}
}

type runningPrompt struct {
	key    string
	cancel context.CancelFunc
}

func (p *runningPrompt) stop() {
	if p != nil && p.cancel != nil {
		p.cancel()
	}
}

func (f loginFlow) wait(ctx context.Context, current api.SiteLoginRequest) (string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	events := make(chan loginEvent, 4)
	go f.poll(ctx, current.ID, events)
	deadline := time.NewTimer(loginWaitTimeout)
	defer deadline.Stop()
	var prompt *runningPrompt
	defer func() { prompt.stop() }()
	terminalWorks := f.call.Asker != nil
	for {
		select {
		case <-ctx.Done():
			f.report(ctx, current.ID, api.SiteLoginProgress{State: api.LoginDeclined, Detail: "Claude stopped waiting"})
			closeSignInWindow(current.ID)
			return "", ctx.Err()
		case <-deadline.C:
			f.report(ctx, current.ID, api.SiteLoginProgress{State: api.LoginDeclined, Detail: "Claude stopped waiting after 20 minutes"})
			closeSignInWindow(current.ID)
			return "The user did not answer within 20 minutes. Carry on without signing in, or call request_login again later.", nil
		case ev := <-events:
			switch {
			case ev.gone:
				closeSignInWindow(current.ID)
				return "The sign-in request is gone: it expired after a day or its sandbox was removed. Call request_login again.", nil
			case ev.wait != nil:
				current = ev.wait.Request
				if ev.wait.Import != nil {
					return f.applyImport(ctx, current, *ev.wait.Import), nil
				}
			case prompt == nil || ev.prompt != prompt.key:
				continue
			case ev.err != nil:
				if ctx.Err() == nil && !errors.Is(ev.err, context.Canceled) {
					terminalWorks = false
				}
				prompt = nil
			default:
				prompt = nil
				if next, ok := f.answer(ctx, current, ev.prompt, *ev.answer); ok {
					current = next
				}
			}
		}
		if current.State == api.LoginVerifying && current.Method == api.LoginMethodHere {
			if text, done := f.finishSignIn(ctx, current); done {
				return text, nil
			}
			continue
		}
		if text, done := settledResult(current); done {
			if current.State == api.LoginDeclined {
				closeSignInWindow(current.ID)
			}
			return text, nil
		}
		if f.call.Asker != nil {
			f.call.Asker.Progress(waitingMessage(current))
		}
		key := promptKey(current)
		if prompt != nil && prompt.key == key {
			continue
		}
		prompt.stop()
		prompt = nil
		if key == "" || !terminalWorks || len(current.Terminals) == 0 {
			continue
		}
		e, ok := f.terminalPrompt(current)
		if !ok {
			continue
		}
		askCtx, stop := context.WithCancel(ctx)
		prompt = &runningPrompt{key: key, cancel: stop}
		go func() {
			answer, err := f.call.Asker.Ask(askCtx, e)
			ev := loginEvent{prompt: key, err: err}
			if err == nil {
				ev.answer = &answer
			}
			select {
			case events <- ev:
			case <-ctx.Done():
			}
		}()
	}
}

func settledResult(r api.SiteLoginRequest) (string, bool) {
	switch r.State {
	case api.LoginSignedIn:
		return fmt.Sprintf("Signed in to %s. %s Reload the page and carry on.", r.Site, r.Detail), true
	case api.LoginDeclined:
		if r.Failure != "" {
			return stoppedAfterFailure(r), true
		}
		return fmt.Sprintf("The user declined to sign in to %s. Carry on without the account, or explain what you could not do.", r.Site), true
	case api.LoginCredentials:
		if r.LoginVia != "" {
			return viaResult(r.Site, r.LoginVia, r.LoginAccount, false), true
		}
		fields := r.LoginFields
		if len(fields) == 0 {
			fields = legacyFields(r.LoginHasTOTP)
		}
		return credentialsResult(r.Site, r.LoginID, fields, false), true
	}
	return "", false
}

func stoppedAfterFailure(r api.SiteLoginRequest) string {
	attempt := "Signing in to " + r.Site
	if r.Method == api.LoginMethodImport {
		attempt = "Importing " + r.Site + " cookies from " + cmpOr(r.Browser, "the user's browser")
	}
	reason := strings.TrimSuffix(r.Failure, ".")
	if r.Problem == api.ProblemFullDiskAccess {
		reason = "macOS needs Full Disk Access for the user's terminal app (" + cmpOr(r.App, "unknown") + ") before ent can read Safari's cookies"
	}
	suggest := "Sign in on a remote desktop (the user signs in themselves in this sandbox's Chrome, live in the card, no permissions needed)"
	if len(r.Alternatives) > 0 {
		suggest += ", or copying from " + strings.Join(r.Alternatives, " or ") + " on their computer"
	}
	return fmt.Sprintf("%s failed: %s. The user stopped there and is not signed in. Tell them in one line what went wrong. If you still need the account, offer to call request_login again and suggest %s.", attempt, reason, suggest)
}

func cmpOr(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

func promptKey(r api.SiteLoginRequest) string {
	switch {
	case r.State == api.LoginAsking && r.Method == api.LoginMethodPassword:
		return "password|" + r.UpdatedAt.String()
	case r.State == api.LoginAsking, r.State == api.LoginFailed:
		return "method|" + r.State + "|" + r.Detail
	case r.State == api.LoginSigningIn:
		return "here|" + r.Detail
	}
	return ""
}

func (f loginFlow) terminalPrompt(r api.SiteLoginRequest) (Elicitation, bool) {
	asker := f.call.Asker
	switch {
	case r.State == api.LoginAsking && r.Method == api.LoginMethodPassword:
		return linkPrompt(asker, r, "password", "Open this link and enter your "+r.Site+" login in ent's private form. Claude never sees it.")
	case r.State == api.LoginSigningIn:
		message := "Open this link and sign in to " + r.Site + " in the sandbox's Chrome, then pick I'm signed in."
		if r.Detail != "" {
			message = r.Detail + "\n" + message
		}
		return linkPrompt(asker, r, "here", message)
	}
	if !asker.CanAsk("form") {
		return Elicitation{}, false
	}
	message := "Claude wants this sandbox's Chrome signed in to " + r.Site + "."
	if r.Reason != "" {
		message += "\n" + r.Reason
	}
	if r.State == api.LoginFailed && r.Detail != "" {
		message = r.Detail + "\nPick another way, or try again."
		if r.Problem == api.ProblemFullDiskAccess {
			app := cmpOr(r.App, "your terminal app")
			message = r.Detail + "\nTurn it on in System Settings → Privacy & Security → Full Disk Access,\nquit and reopen " + app + ", run ent claude -c and pick Safari again.\nThis stays open. Or pick another way now."
		}
	}
	return Elicitation{
		Mode:    "form",
		Message: message,
		Schema: map[string]any{
			"type":       "object",
			"properties": map[string]any{"method": map[string]any{"type": "string", "title": "How", "oneOf": methodChoices(r)}},
			"required":   []string{"method"},
		},
	}, true
}

func linkPrompt(asker LoginAsker, r api.SiteLoginRequest, stage, message string) (Elicitation, bool) {
	if !asker.CanAsk("form") {
		return Elicitation{}, false
	}
	choice := func(value, title string) map[string]any {
		return map[string]any{"const": value, "title": title}
	}
	choices := []map[string]any{choice("back", "Choose another way")}
	if stage == "here" {
		choices = append([]map[string]any{choice("done", "I'm signed in")}, choices...)
	}
	return Elicitation{
		Mode:    "form",
		Message: message + "\n\n" + signInLink(r, stage),
		Schema: map[string]any{
			"type":       "object",
			"properties": map[string]any{"next": map[string]any{"type": "string", "title": "Then", "oneOf": choices}},
			"required":   []string{"next"},
		},
	}, true
}

func methodChoices(r api.SiteLoginRequest) []map[string]any {
	choice := func(value, title string) map[string]any {
		return map[string]any{"const": value, "title": title}
	}
	choices := []map[string]any{
		choice(api.LoginMethodPassword, "Username and password (private form, saved in ent)"),
		choice(api.LoginMethodHere, "Sign in myself on a remote desktop (the sandbox's Chrome)"),
	}
	for _, browser := range r.Terminals {
		title := "Copy my sign-in from " + browser + " on this computer"
		if slices.Contains(r.NeedsAccess, browser) {
			title = "Copy from " + browser + " (needs Full Disk Access)"
		}
		choices = append(choices, choice(api.LoginMethodImport+":"+browser, title))
	}
	stop := "Don't sign in"
	if r.State == api.LoginFailed {
		stop = "Stop here"
	}
	return append(choices, choice("decline", stop))
}

func signInLink(r api.SiteLoginRequest, stage string) string {
	base := strings.TrimRight(os.Getenv("ENT_URL"), "/")
	link := fmt.Sprintf("%s/sandboxes/%s/logins/%s", base, url.PathEscape(r.SandboxName), url.PathEscape(r.ID))
	if stage == "password" {
		link += "#password"
	}
	return link
}

func (f loginFlow) answer(ctx context.Context, r api.SiteLoginRequest, key string, a ElicitAnswer) (api.SiteLoginRequest, bool) {
	stage, _, _ := strings.Cut(key, "|")
	set := func(p api.SiteLoginProgress) (api.SiteLoginRequest, bool) {
		if r.State == api.LoginFailed && p.State != api.LoginAsking && p.State != api.LoginDeclined {
			f.report(ctx, r.ID, api.SiteLoginProgress{State: api.LoginAsking})
		}
		next, err := f.report(ctx, r.ID, p)
		return next, err == nil
	}
	accepted := a.Action == "accept"
	switch stage {
	case "method":
		choice, _ := a.Content["method"].(string)
		switch {
		case !accepted || choice == "decline":
			return set(api.SiteLoginProgress{State: api.LoginDeclined})
		case strings.HasPrefix(choice, api.LoginMethodImport+":"):
			browser := strings.TrimPrefix(choice, api.LoginMethodImport+":")
			return set(api.SiteLoginProgress{State: api.LoginImporting, Method: api.LoginMethodImport, Browser: browser, Detail: "Waiting for you to confirm on your computer"})
		case choice == api.LoginMethodPassword:
			return set(api.SiteLoginProgress{State: api.LoginAsking, Method: api.LoginMethodPassword})
		default:
			return set(api.SiteLoginProgress{State: api.LoginSigningIn, Method: api.LoginMethodHere})
		}
	case "here", "password":
		next, _ := a.Content["next"].(string)
		if accepted && next == "done" && stage == "here" {
			return set(api.SiteLoginProgress{State: api.LoginVerifying, Detail: "Checking the sign-in in the sandbox's Chrome"})
		}
		if !accepted || next == "back" {
			return set(api.SiteLoginProgress{State: api.LoginAsking})
		}
	}
	return r, false
}

func waitingMessage(r api.SiteLoginRequest) string {
	switch r.State {
	case api.LoginSigningIn:
		return "The user is signing in to " + r.Site + " in the sandbox's Chrome"
	case api.LoginImporting:
		return "Waiting for cookies from the user's computer"
	case api.LoginVerifying:
		return "Checking the sign-in"
	case api.LoginFailed:
		return "That didn't work; waiting for the user to try again"
	}
	return "Waiting for the user to sign in to " + r.Site
}

func (f loginFlow) applyImport(ctx context.Context, r api.SiteLoginRequest, in api.CookieImport) string {
	cdp, err := dialBrowser(ctx)
	if err != nil {
		f.report(ctx, r.ID, api.SiteLoginProgress{State: api.LoginFailed, Detail: "Could not reach the sandbox's Chrome: " + err.Error()})
		return "Could not reach Chrome to sign it in: " + err.Error()
	}
	defer cdp.Close()
	var cookies []map[string]any
	for _, c := range in.Cookies {
		if !hostIn(c.Domain, r.Domains) {
			continue
		}
		cookie := map[string]any{"name": c.Name, "value": c.Value, "domain": c.Domain, "path": c.Path, "secure": c.Secure, "httpOnly": c.HTTPOnly}
		if c.SameSite != "" {
			cookie["sameSite"] = c.SameSite
		}
		if c.Expires > 0 {
			cookie["expires"] = c.Expires
		}
		cookies = append(cookies, cookie)
	}
	if err := cdp.setCookies(ctx, cookies); err != nil {
		f.report(ctx, r.ID, api.SiteLoginProgress{State: api.LoginFailed, Detail: "Chrome refused the cookies: " + err.Error()})
		return "Chrome refused the imported cookies: " + err.Error()
	}
	if s, ok := signIns.Load(r.ID); ok {
		cdp.reload(ctx, s.(signInSession).targetID)
	}
	cdp.shareSignIn(ctx, r.Domains)
	f.report(ctx, r.ID, api.SiteLoginProgress{State: api.LoginSignedIn, Detail: fmt.Sprintf("Copied %d cookies from %s.", len(cookies), in.Browser)})
	return fmt.Sprintf("Signed in to %s: the user copied their sign-in from %s on their computer (%d cookies for %s). Reload the page and carry on.", r.Site, in.Browser, len(cookies), strings.Join(r.Domains, ", "))
}

func (f loginFlow) finishSignIn(ctx context.Context, r api.SiteLoginRequest) (string, bool) {
	cdp, err := dialBrowser(ctx)
	if err != nil {
		f.report(ctx, r.ID, api.SiteLoginProgress{State: api.LoginSignedIn, Detail: "The user says they signed in."})
		return fmt.Sprintf("The user says they signed in to %s in Chrome. Reload the page and carry on.", r.Site), true
	}
	defer cdp.Close()
	cookies, _ := cdp.cookies(ctx)
	now := cookieFingerprint(cookies, r.Domains)
	var before map[string]string
	if s, ok := signIns.Load(r.ID); ok {
		before = s.(signInSession).baseline
	}
	changed := 0
	for k, v := range now {
		if before[k] != v {
			changed++
		}
	}
	if changed == 0 {
		f.report(ctx, r.ID, api.SiteLoginProgress{State: api.LoginSigningIn, Detail: "Chrome has no new " + r.Site + " cookies yet. Finish signing in, then press I'm signed in again."})
		return "", false
	}
	cdp.shareSignIn(ctx, r.Domains)
	f.report(ctx, r.ID, api.SiteLoginProgress{State: api.LoginSignedIn, Detail: "Signed in by you in the sandbox's Chrome."})
	return fmt.Sprintf("Signed in to %s: the user signed in themselves in this sandbox's Chrome. Reload the page and carry on.", r.Site), true
}

func describeFields(fields []api.LoginField) string {
	parts := make([]string, len(fields))
	for i, f := range fields {
		what := f.Label
		switch {
		case f.Kind == api.FieldTOTP:
			what = "types a fresh 2FA code"
		case f.Hint != "":
			what += ", " + f.Hint
		}
		parts[i] = fmt.Sprintf("%q (%s)", f.Name, what)
	}
	switch len(parts) {
	case 0:
		return "none"
	case 1:
		return parts[0]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

func credentialsResult(site, loginID string, fields []api.LoginField, saved bool) string {
	lead := "The user handed over a login for " + site
	if saved {
		lead = "There is a saved login for " + site + " that this sandbox may use, so the user was not asked"
	}
	first := api.FieldUsername
	if len(fields) > 0 {
		first = fields[0].Name
	}
	return fmt.Sprintf(`%s: login %s with the fields %s. You never see its values. In the sign-in page in Chrome, call fill_secret with the field's CSS selector (or click the field and wait for the click to finish first: one field at a time, never a click and fill_secret in the same batch), with login %q and field %q, continue, and do the same for each other field the page asks for, possibly on later pages. Pass submit: true on the last field to press Enter. Then check that you are signed in. If the page needs a value this login lacks, or the saved login stops working, call request_login again with ask: true and the fields the page really has.`, lead, loginID, describeFields(fields), loginID, first)
}

func viaResult(site, via, account string, saved bool) string {
	name := via
	if p, ok := api.SignInProviderFor(via); ok {
		name = p.Name
	}
	lead := "The user's account on " + site
	if saved {
		lead = "There is a saved login for " + site + " that this sandbox may use, so the user was not asked. The account"
	}
	return fmt.Sprintf(`%s has no password of its own: it signs in with %s as %s. On %s's sign-in page press its "Continue with %s" (or "Sign in with %s") button and pick %s. If %s itself asks you to sign in, call request_login for %s, which returns that account's login.`, lead, name, account, site, name, name, account, name, via)
}

func coversFields(l grantedLogin, wanted []api.LoginField) bool {
	have := l.filledFields()
	for _, w := range wanted {
		if !w.Optional && !slices.ContainsFunc(have, func(f api.LoginField) bool { return f.Name == w.Name }) {
			return false
		}
	}
	return true
}

func (f loginFlow) savedLoginFor(ctx context.Context, site string, fields []api.LoginField) (grantedLogin, bool) {
	host := api.LoginHost(site)
	var logins []grantedLogin
	if err := f.request(ctx, http.MethodGet, "/v1/logins", nil, &logins); err != nil {
		return grantedLogin{}, false
	}
	wanted, _ := api.NormalizeLoginFields(fields)
	if len(fields) == 0 {
		wanted = nil
	}
	exact := func(l grantedLogin) bool {
		return slices.ContainsFunc(l.sites(), func(s string) bool { return api.LoginHost(s) == host })
	}
	near := func(l grantedLogin) bool {
		return slices.ContainsFunc(l.sites(), func(s string) bool { return hostIn(host, []string{api.LoginHost(s)}) })
	}
	related := func(l grantedLogin) bool { return api.LoginServesSite(l.sites(), host) }
	for _, matches := range []func(grantedLogin) bool{
		func(l grantedLogin) bool { return exact(l) && coversFields(l, wanted) },
		func(l grantedLogin) bool { return near(l) && coversFields(l, wanted) },
		func(l grantedLogin) bool { return related(l) && coversFields(l, wanted) },
		exact,
		near,
		related,
	} {
		if i := slices.IndexFunc(logins, matches); i >= 0 {
			return logins[i], true
		}
	}
	return grantedLogin{}, false
}

func FillSecret(ctx context.Context, in FillSecretInput) (string, error) {
	if strings.TrimSpace(in.Field) == "" {
		return "", errors.New(`field is required: the name of one of the login's fields, such as "username" or "password"`)
	}
	var secret api.SavedLoginSecret
	if err := metadata.RequestContext(ctx, http.MethodGet, "/v1/logins/"+url.PathEscape(in.Login)+"/"+url.PathEscape(in.Field), nil, &secret); err != nil {
		return "", fmt.Errorf("could not get the %s of login %s: %w", in.Field, in.Login, err)
	}
	cdp, err := dialBrowser(ctx)
	if err != nil {
		return "", err
	}
	defer cdp.Close()
	target, err := loginTarget(ctx, cdp, secret.Domains)
	if err != nil {
		return "", err
	}
	if in.Field != api.FieldUsername {
		secretredact.Remember(secret.Value)
	}
	if err := cdp.insertText(ctx, target, in.Selector, secret.Value, expectedInput(in.Field, secret.Kind), in.Submit); err != nil {
		return "", err
	}
	what := "the " + strings.ReplaceAll(in.Field, "_", " ")
	if in.Field == api.FieldTOTP || secret.Kind == api.FieldTOTP {
		what = "the current 2FA code"
	}
	return fmt.Sprintf("Typed %s of login %s into Chrome. Its value is not shown to you: until the form is submitted, check this page with screenshots rather than snapshots.", what, in.Login), nil
}

func expectedInput(field, kind string) string {
	switch {
	case field == api.FieldPassword:
		return inputPassword
	case field == api.FieldUsername, kind == api.FieldText:
		return inputText
	}
	return inputAny
}

func loginTarget(ctx context.Context, cdp *cdpConn, domains []string) (string, error) {
	var signInWindows []string
	signIns.Range(func(_, v any) bool {
		signInWindows = append(signInWindows, v.(signInSession).targetID)
		return true
	})
	pages, err := cdp.pages(ctx)
	if err != nil {
		return "", err
	}
	if len(pages) == 0 {
		return "", errors.New("Chrome has no open page")
	}
	contexts, _ := cdp.otherContexts(ctx)
	tool := browserToolWindows(browserWindowsDir, currentSession(), contexts)
	for _, tier := range loginTargetTiers(pages, tool, signInWindows, domains) {
		if len(tier) > 0 {
			return frontmost(tier, func(id string) pageFocus { return cdp.focus(ctx, id) }), nil
		}
	}
	return pages[0].TargetID, nil
}

func loginTargetTiers(pages []cdpTarget, tool toolWindows, signInWindows, domains []string) [][]string {
	onSite := func(p cdpTarget) bool {
		u, err := url.Parse(p.URL)
		return err == nil && hostIn(u.Hostname(), domains)
	}
	var mineOnSite, toolOnSite, windows, anyOnSite, all []string
	for _, p := range slices.Backward(pages) {
		if !onSite(p) {
			continue
		}
		if tool.isMine(p) {
			mineOnSite = append(mineOnSite, p.TargetID)
		}
		if tool.isTool(p) {
			toolOnSite = append(toolOnSite, p.TargetID)
		}
	}
	for _, id := range slices.Backward(signInWindows) {
		if slices.ContainsFunc(pages, func(p cdpTarget) bool { return p.TargetID == id }) {
			windows = append(windows, id)
		}
	}
	for _, p := range pages {
		if onSite(p) {
			anyOnSite = append(anyOnSite, p.TargetID)
		}
		all = append(all, p.TargetID)
	}
	return [][]string{mineOnSite, toolOnSite, windows, anyOnSite, all}
}

type pageFocus struct {
	Focused bool `json:"focused"`
	Visible bool `json:"visible"`
}

func frontmost(ids []string, focusOf func(string) pageFocus) string {
	if len(ids) == 1 {
		return ids[0]
	}
	visible := ""
	for _, id := range ids {
		f := focusOf(id)
		if f.Focused {
			return id
		}
		if f.Visible && visible == "" {
			visible = id
		}
	}
	if visible != "" {
		return visible
	}
	return ids[0]
}

func frameExtents(bounds windowBounds) (left, right, top, bottom int) {
	ids, err := exec.Command("xdotool", "search", "--onlyvisible", "--class", "google-chrome").Output()
	if err != nil {
		return 0, 0, 0, 0
	}
	want := fmt.Sprintf("X=%d Y=%d WIDTH=%d HEIGHT=%d", bounds.Left, bounds.Top, bounds.Width, bounds.Height)
	for _, id := range strings.Fields(string(ids)) {
		geometry, err := exec.Command("xdotool", "getwindowgeometry", "--shell", id).Output()
		if err != nil || !strings.Contains(strings.Join(strings.Fields(string(geometry)), " "), want) {
			continue
		}
		out, err := exec.Command("xprop", "-id", id, "_GTK_FRAME_EXTENTS").Output()
		if err != nil {
			continue
		}
		_, values, ok := strings.Cut(string(out), "=")
		if !ok {
			continue
		}
		var n [4]int
		for i, v := range strings.Split(values, ",") {
			if i < 4 {
				n[i], _ = strconv.Atoi(strings.TrimSpace(v))
			}
		}
		left, right, top, bottom = n[0], n[1], n[2], n[3]
	}
	return left, right, top, bottom
}
