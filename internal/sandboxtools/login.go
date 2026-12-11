package sandboxtools

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/metadata"
	"github.com/anforsm/bat.dev/internal/version"
)

const loginInstructions = `When a website shows a sign-in wall, a "confirm you're not a bot" page, or content that needs the user's account, call request_login with the site and a short reason. The user answers in the båt dashboard or in their terminal: they sign in themselves in this sandbox's Chrome, copy the site's cookies from the browser on their own computer, or hand over a username and password that you never see. Never ask the user for passwords, codes or cookies in the chat. When request_login returns a saved login, type its values with fill_secret: click the field first, or pass a CSS selector.`

const (
	loginWaitTimeout = 20 * time.Minute
	signInWidth      = 480
	signInHeight     = 860
	stateSeparator   = "|"
	toolUseMetaKey   = "claudecode/toolUseId"
	capabilitiesKey  = "io.modelcontextprotocol/clientCapabilities"
)

type requestLoginInput struct {
	Site   string `json:"site" jsonschema:"the site to sign in to, e.g. youtube.com"`
	Reason string `json:"reason" jsonschema:"one sentence the user sees: why you need to be signed in, e.g. YouTube asks to confirm you're not a bot"`
	URL    string `json:"url,omitempty" jsonschema:"the sign-in page to open; leave empty to use the site's usual one"`
	Ask    bool   `json:"ask,omitempty" jsonschema:"ask the user even when a saved login for this site exists, e.g. after it stopped working"`
}

type fillSecretInput struct {
	Login    string `json:"login" jsonschema:"the saved login id that request_login returned, e.g. lg_ab12cd34ef"`
	Field    string `json:"field" jsonschema:"username, password or totp (the current 2FA code)"`
	Selector string `json:"selector,omitempty" jsonschema:"CSS selector of the input to fill; leave empty to type into the focused field"`
	Submit   bool   `json:"submit,omitempty" jsonschema:"press Enter after typing, to submit the form"`
}

type grantedLogin struct {
	ID      string `json:"id"`
	Site    string `json:"site"`
	HasTOTP bool   `json:"hasTotp"`
}

type signInSession struct {
	targetID string
	baseline map[string]string
}

var signIns sync.Map

func ServeLoginMCP(ctx context.Context) error {
	s := sdk.NewServer(&sdk.Implementation{Name: api.ToolLogin, Title: "båt logins", Version: version.Version}, &sdk.ServerOptions{Instructions: loginInstructions})
	sdk.AddTool(s, &sdk.Tool{
		Name:        "request_login",
		Title:       "Ask the user to sign in",
		Description: "Ask the user to sign this sandbox's Chrome in to a website. Blocks until they have signed in, handed over a login, or declined. Returns what happened; reload the page afterwards.",
	}, requestLogin)
	sdk.AddTool(s, &sdk.Tool{
		Name:        "fill_secret",
		Title:       "Type a saved login's value",
		Description: "Type the username, password or current 2FA code of a saved login into Chrome, without the value ever reaching you. Click the input first or pass its CSS selector.",
	}, fillSecret)
	return s.Run(ctx, &sdk.StdioTransport{})
}

func loginText(format string, args ...any) *sdk.CallToolResult {
	return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: fmt.Sprintf(format, args...)}}}
}

func supportsElicitation(req *sdk.CallToolRequest) bool {
	if caps, ok := req.Params.Meta[capabilitiesKey].(map[string]any); ok {
		_, ok := caps["elicitation"]
		return ok
	}
	if p := req.Session.InitializeParams(); p != nil && p.Capabilities != nil {
		return p.Capabilities.Elicitation != nil
	}
	return false
}

func toolUseID(req *sdk.CallToolRequest) string {
	id, _ := req.Params.Meta[toolUseMetaKey].(string)
	return id
}

func requestLogin(ctx context.Context, req *sdk.CallToolRequest, in requestLoginInput) (*sdk.CallToolResult, any, error) {
	if state := req.Params.RequestState; state != "" {
		rid, stage, _ := strings.Cut(state, stateSeparator)
		return continueLogin(ctx, req, rid, stage)
	}
	if !in.Ask {
		if saved, ok := savedLoginFor(in.Site); ok {
			var created api.SiteLoginRequest
			if err := metadata.Request(http.MethodPost, "/v1/login-requests", api.SiteLoginCreate{Site: in.Site, Reason: in.Reason, URL: in.URL, ToolUseID: toolUseID(req)}, &created); err == nil {
				reportLogin(created.ID, api.SiteLoginProgress{State: api.LoginCredentials, Method: api.LoginMethodPassword, Detail: "Claude signs in with your saved login"})
			}
			return credentialsResult(in.Site, saved.ID, saved.HasTOTP, true), nil, nil
		}
	}
	var created api.SiteLoginRequest
	if err := metadata.Request(http.MethodPost, "/v1/login-requests", api.SiteLoginCreate{Site: in.Site, Reason: in.Reason, URL: in.URL, ToolUseID: toolUseID(req)}, &created); err != nil {
		return nil, nil, fmt.Errorf("could not ask the user: %w", err)
	}
	prepareSignIn(ctx, created)
	if supportsElicitation(req) && len(created.Terminals) > 0 {
		return askInTerminal(created), nil, nil
	}
	return waitForUser(ctx, req, created.ID, created.State)
}

func prepareSignIn(ctx context.Context, r api.SiteLoginRequest) {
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
	reportLogin(r.ID, api.SiteLoginProgress{State: r.State, Window: &visible})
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
	h := strings.TrimPrefix(strings.ToLower(host), ".")
	for _, d := range domains {
		if h == d || strings.HasSuffix(h, "."+d) {
			return true
		}
	}
	return false
}

func reportLogin(rid string, p api.SiteLoginProgress) (api.SiteLoginRequest, error) {
	var out api.SiteLoginRequest
	err := metadata.Request(http.MethodPost, "/v1/login-requests/"+rid, p, &out)
	return out, err
}

func methodChoices(r api.SiteLoginRequest) []*jsonschema.Schema {
	choice := func(value, title string) *jsonschema.Schema {
		var v any = value
		return &jsonschema.Schema{Const: &v, Title: title}
	}
	choices := []*jsonschema.Schema{choice(api.LoginMethodHere, "Sign in myself in the sandbox's Chrome")}
	for _, browser := range r.Terminals {
		choices = append(choices, choice(api.LoginMethodImport+":"+browser, "Copy my sign-in from "+browser+" here"))
	}
	choices = append(choices,
		choice(api.LoginMethodPassword, "Username and password (private form)"),
		choice("decline", "Don't sign in"),
	)
	return choices
}

func askInTerminal(r api.SiteLoginRequest) *sdk.CallToolResult {
	message := "Claude wants this sandbox's Chrome signed in to " + r.Site + "."
	if r.Reason != "" {
		message += "\n" + r.Reason
	}
	return &sdk.CallToolResult{
		RequestState: r.ID + stateSeparator + "method",
		InputRequests: sdk.InputRequestMap{"method": &sdk.ElicitParams{
			Message: message,
			RequestedSchema: &jsonschema.Schema{
				Type:       "object",
				Properties: map[string]*jsonschema.Schema{"method": {Type: "string", Title: "How", OneOf: methodChoices(r)}},
				Required:   []string{"method"},
			},
		}},
	}
}

func signInLink(r api.SiteLoginRequest, fragment string) string {
	base := strings.TrimRight(os.Getenv("BAT_URL"), "/")
	link := fmt.Sprintf("%s/sandboxes/%s/logins/%s", base, r.SandboxName, r.ID)
	if fragment != "" {
		link += "#" + fragment
	}
	return link
}

func continueLogin(ctx context.Context, req *sdk.CallToolRequest, rid, stage string) (*sdk.CallToolResult, any, error) {
	answer, _ := req.Params.InputResponses[stage].(*sdk.ElicitResult)
	if answer == nil || answer.Action != "accept" {
		if _, err := reportLogin(rid, api.SiteLoginProgress{State: api.LoginDeclined}); err != nil {
			return waitForUser(ctx, req, rid, "")
		}
		return loginText("The user declined to sign in. Carry on without the account, or explain what you could not do."), nil, nil
	}
	switch stage {
	case "method":
		choice, _ := answer.Content["method"].(string)
		var current api.SiteLoginRequest
		switch {
		case choice == "decline":
			reportLogin(rid, api.SiteLoginProgress{State: api.LoginDeclined})
			return loginText("The user declined to sign in. Carry on without the account, or explain what you could not do."), nil, nil
		case strings.HasPrefix(choice, api.LoginMethodImport+":"):
			browser := strings.TrimPrefix(choice, api.LoginMethodImport+":")
			if _, err := reportLogin(rid, api.SiteLoginProgress{State: api.LoginImporting, Method: api.LoginMethodImport, Browser: browser, Detail: "Reading cookies from " + browser + " on your computer"}); err != nil {
				return nil, nil, err
			}
			return waitForUser(ctx, req, rid, api.LoginImporting)
		case choice == api.LoginMethodPassword:
			current, _ = reportLogin(rid, api.SiteLoginProgress{State: api.LoginAsking, Method: api.LoginMethodPassword})
			return urlStep(current, "password", "Open the link and enter your "+current.Site+" login. Claude never sees it."), nil, nil
		default:
			current, _ = reportLogin(rid, api.SiteLoginProgress{State: api.LoginSigningIn, Method: api.LoginMethodHere})
			return urlStep(current, "here", "Open the link and sign in to "+current.Site+", then pick I'm done."), nil, nil
		}
	case "here":
		if r, err := reportLogin(rid, api.SiteLoginProgress{State: api.LoginVerifying, Detail: "Checking the sign-in in the sandbox's Chrome"}); err == nil && r.State == api.LoginVerifying {
			return finishSignIn(ctx, r)
		}
		return waitForUser(ctx, req, rid, "")
	}
	return waitForUser(ctx, req, rid, "")
}

func urlStep(r api.SiteLoginRequest, stage, message string) *sdk.CallToolResult {
	fragment := ""
	if stage == "password" {
		fragment = "password"
	}
	return &sdk.CallToolResult{
		RequestState: r.ID + stateSeparator + stage,
		InputRequests: sdk.InputRequestMap{stage: &sdk.ElicitParams{
			Mode:          "url",
			ElicitationID: r.ID + "-" + stage,
			URL:           signInLink(r, fragment),
			Message:       message,
		}},
	}
}

func waitForUser(ctx context.Context, req *sdk.CallToolRequest, rid, since string) (*sdk.CallToolResult, any, error) {
	deadline := time.Now().Add(loginWaitTimeout)
	token := req.Params.GetProgressToken()
	step := 0.0
	for time.Now().Before(deadline) {
		var wait api.SiteLoginWait
		err := metadata.Request(http.MethodGet, "/v1/login-requests/"+rid+"?since="+since, nil, &wait)
		if err != nil {
			if ctx.Err() != nil {
				return nil, nil, ctx.Err()
			}
			time.Sleep(2 * time.Second)
			continue
		}
		r := wait.Request
		since = r.State
		if token != nil {
			step++
			req.Session.NotifyProgress(ctx, &sdk.ProgressNotificationParams{ProgressToken: token, Progress: step, Message: waitingMessage(r)})
		}
		if wait.Import != nil {
			return applyImport(ctx, r, *wait.Import)
		}
		switch r.State {
		case api.LoginVerifying:
			if r.Method == api.LoginMethodHere {
				return finishSignIn(ctx, r)
			}
		case api.LoginSignedIn:
			return loginText("Signed in to %s. %s Reload the page and carry on.", r.Site, r.Detail), nil, nil
		case api.LoginDeclined:
			return loginText("The user declined to sign in to %s. Carry on without the account, or explain what you could not do.", r.Site), nil, nil
		case api.LoginCredentials:
			saved, _ := savedLoginByID(r.LoginID)
			return credentialsResult(r.Site, r.LoginID, saved.HasTOTP, false), nil, nil
		case api.LoginFailed:
			if req.Session != nil && supportsElicitation(req) && len(r.Terminals) > 0 {
				if _, err := reportLogin(rid, api.SiteLoginProgress{State: api.LoginAsking, Detail: r.Detail}); err == nil {
					r.Reason = r.Detail + "\nPick another way, or try again."
					return askInTerminal(r), nil, nil
				}
			}
		}
	}
	reportLogin(rid, api.SiteLoginProgress{State: api.LoginFailed, Detail: "Claude stopped waiting after 20 minutes"})
	return loginText("The user did not answer within 20 minutes. Carry on without signing in, or call request_login again later."), nil, nil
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

func applyImport(ctx context.Context, r api.SiteLoginRequest, in api.CookieImport) (*sdk.CallToolResult, any, error) {
	cdp, err := dialBrowser(ctx)
	if err != nil {
		reportLogin(r.ID, api.SiteLoginProgress{State: api.LoginFailed, Detail: "Could not reach the sandbox's Chrome: " + err.Error()})
		return loginText("Could not reach Chrome to sign it in: %v", err), nil, nil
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
		reportLogin(r.ID, api.SiteLoginProgress{State: api.LoginFailed, Detail: "Chrome refused the cookies: " + err.Error()})
		return loginText("Chrome refused the imported cookies: %v", err), nil, nil
	}
	if s, ok := signIns.Load(r.ID); ok {
		cdp.reload(ctx, s.(signInSession).targetID)
	}
	detail := fmt.Sprintf("Copied %d cookies from %s.", len(cookies), in.Browser)
	reportLogin(r.ID, api.SiteLoginProgress{State: api.LoginSignedIn, Detail: detail})
	return loginText("Signed in to %s: the user copied their sign-in from %s on their computer (%d cookies for %s). Reload the page and carry on.", r.Site, in.Browser, len(cookies), strings.Join(r.Domains, ", ")), nil, nil
}

func finishSignIn(ctx context.Context, r api.SiteLoginRequest) (*sdk.CallToolResult, any, error) {
	cdp, err := dialBrowser(ctx)
	if err != nil {
		reportLogin(r.ID, api.SiteLoginProgress{State: api.LoginSignedIn, Detail: "The user says they signed in."})
		return loginText("The user says they signed in to %s in Chrome. Reload the page and carry on.", r.Site), nil, nil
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
		reportLogin(r.ID, api.SiteLoginProgress{State: api.LoginSigningIn, Detail: "Chrome has no new " + r.Site + " cookies yet. Finish signing in, then press I'm signed in again."})
		return waitForUserAgain(ctx, r)
	}
	reportLogin(r.ID, api.SiteLoginProgress{State: api.LoginSignedIn, Detail: "Signed in by you in the sandbox's Chrome."})
	return loginText("Signed in to %s: the user signed in themselves in this sandbox's Chrome. Reload the page and carry on.", r.Site), nil, nil
}

func waitForUserAgain(ctx context.Context, r api.SiteLoginRequest) (*sdk.CallToolResult, any, error) {
	req := &sdk.CallToolRequest{Params: &sdk.CallToolParamsRaw{}}
	return waitForUser(ctx, req, r.ID, api.LoginSigningIn)
}

func credentialsResult(site, loginID string, hasTOTP, saved bool) *sdk.CallToolResult {
	fields := `"username" and "password"`
	if hasTOTP {
		fields = `"username", "password" and "totp" (a fresh 2FA code)`
	}
	lead := "The user handed over a login for " + site
	if saved {
		lead = "There is a saved login for " + site + " that this sandbox may use, so the user was not asked again"
	}
	return loginText(`%s: login %s. You never see its values. In the sign-in page in Chrome, click the username field (or pass a selector) and call fill_secret with login %q and field "username", continue, and do the same for the other fields: %s. Pass submit: true on the last field to press Enter. Then check that you are signed in.`, lead, loginID, loginID, fields)
}

func savedLogins() ([]grantedLogin, error) {
	var out []grantedLogin
	err := metadata.Request(http.MethodGet, "/v1/logins", nil, &out)
	return out, err
}

func savedLoginFor(site string) (grantedLogin, bool) {
	site = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(site)), "www.")
	logins, err := savedLogins()
	if err != nil {
		return grantedLogin{}, false
	}
	i := slices.IndexFunc(logins, func(l grantedLogin) bool { return l.Site == site })
	if i < 0 {
		return grantedLogin{}, false
	}
	return logins[i], true
}

func savedLoginByID(id string) (grantedLogin, bool) {
	logins, err := savedLogins()
	if err != nil {
		return grantedLogin{}, false
	}
	i := slices.IndexFunc(logins, func(l grantedLogin) bool { return l.ID == id })
	if i < 0 {
		return grantedLogin{ID: id}, false
	}
	return logins[i], true
}

func fillSecret(ctx context.Context, req *sdk.CallToolRequest, in fillSecretInput) (*sdk.CallToolResult, any, error) {
	switch in.Field {
	case "username", "password", "totp":
	default:
		return nil, nil, errors.New(`field must be "username", "password" or "totp"`)
	}
	var secret api.SavedLoginSecret
	if err := metadata.Request(http.MethodGet, "/v1/logins/"+in.Login+"/"+in.Field, nil, &secret); err != nil {
		return nil, nil, fmt.Errorf("could not get the %s of login %s: %w", in.Field, in.Login, err)
	}
	cdp, err := dialBrowser(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer cdp.Close()
	target, err := loginTarget(ctx, cdp)
	if err != nil {
		return nil, nil, err
	}
	if err := cdp.insertText(ctx, target, in.Selector, secret.Value, in.Submit); err != nil {
		return nil, nil, err
	}
	what := map[string]string{"username": "the username", "password": "the password", "totp": "the current 2FA code"}[in.Field]
	return loginText("Typed %s of login %s into Chrome. Its value is not shown to you.", what, in.Login), nil, nil
}

func loginTarget(ctx context.Context, cdp *cdpConn) (string, error) {
	var newest string
	signIns.Range(func(_, v any) bool {
		newest = v.(signInSession).targetID
		return true
	})
	pages, err := cdp.pages(ctx)
	if err != nil {
		return "", err
	}
	for _, p := range pages {
		if p.TargetID == newest {
			return newest, nil
		}
	}
	if len(pages) == 0 {
		return "", errors.New("Chrome has no open page")
	}
	return pages[0].TargetID, nil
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
