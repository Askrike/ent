package sandboxtools

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
)

type fakeLogins struct {
	mu      sync.Mutex
	req     api.SiteLoginRequest
	saved   []grantedLogin
	changed chan struct{}
	reports []api.SiteLoginProgress
}

func newFakeLogins(terminals ...string) *fakeLogins {
	return &fakeLogins{changed: make(chan struct{}), req: api.SiteLoginRequest{ID: "lr_1", SandboxName: "li-test", Site: "httpbin.org", Domains: []string{"httpbin.org"}, State: api.LoginAsking, Terminals: terminals}}
}

func (f *fakeLogins) get() api.SiteLoginRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.req
}

func (f *fakeLogins) set(change func(*api.SiteLoginRequest)) api.SiteLoginRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(&f.req)
	f.req.UpdatedAt = time.Now()
	close(f.changed)
	f.changed = make(chan struct{})
	return f.req
}

func (f *fakeLogins) do(ctx context.Context, method, path string, body, out any) error {
	switch {
	case method == http.MethodGet && path == "/v1/logins":
		*(out.(*[]grantedLogin)) = f.saved
	case method == http.MethodPost && path == "/v1/login-requests":
		f.mu.Lock()
		*(out.(*api.SiteLoginRequest)) = f.req
		f.mu.Unlock()
	case method == http.MethodGet:
		since := path[strings.Index(path, "since=")+len("since="):]
		for {
			f.mu.Lock()
			req, changed := f.req, f.changed
			f.mu.Unlock()
			if req.State != since {
				*(out.(*api.SiteLoginWait)) = api.SiteLoginWait{Request: req}
				return nil
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-changed:
			case <-time.After(200 * time.Millisecond):
				*(out.(*api.SiteLoginWait)) = api.SiteLoginWait{Request: req}
				return nil
			}
		}
	case method == http.MethodPost:
		p := body.(api.SiteLoginProgress)
		f.mu.Lock()
		f.reports = append(f.reports, p)
		f.mu.Unlock()
		next := f.set(func(r *api.SiteLoginRequest) {
			if p.State == "" {
				return
			}
			if r.State == api.LoginFailed && p.State == api.LoginDeclined {
				r.State, r.Failure = p.State, r.Detail
				return
			}
			r.State, r.Detail = p.State, p.Detail
			if p.State == api.LoginAsking {
				r.Method = ""
			}
			if p.Method != "" {
				r.Method = p.Method
			}
			if p.LoginID != "" {
				r.LoginID = p.LoginID
			}
			if p.Browser != "" {
				r.Browser = p.Browser
			}
		})
		if out != nil {
			*(out.(*api.SiteLoginRequest)) = next
		}
	}
	return nil
}

type fakeAsker struct {
	asks    chan Elicitation
	answers chan ElicitAnswer
	ended   chan error
}

func newFakeAsker() *fakeAsker {
	return &fakeAsker{asks: make(chan Elicitation, 4), answers: make(chan ElicitAnswer), ended: make(chan error, 4)}
}

func (a *fakeAsker) CanAsk(string) bool { return true }

func (a *fakeAsker) Progress(string) {}

func (a *fakeAsker) Ask(ctx context.Context, e Elicitation) (ElicitAnswer, error) {
	a.asks <- e
	select {
	case <-ctx.Done():
		a.ended <- ctx.Err()
		return ElicitAnswer{}, ctx.Err()
	case answer := <-a.answers:
		return answer, nil
	}
}

func runFlow(t *testing.T, cp *fakeLogins, asker LoginAsker, in RequestLoginInput) chan string {
	t.Helper()
	t.Setenv("ENT_CHROME_CDP", "127.0.0.1:1")
	done := make(chan string, 1)
	go func() {
		text, err := loginFlow{call: LoginCall{Asker: asker}, request: cp.do}.run(context.Background(), in)
		if err != nil {
			text = "error: " + err.Error()
		}
		done <- text
	}()
	return done
}

func waitText(t *testing.T, done chan string) string {
	t.Helper()
	select {
	case text := <-done:
		return text
	case <-time.After(5 * time.Second):
		t.Fatal("request_login never returned")
		return ""
	}
}

func nextAsk(t *testing.T, a *fakeAsker) Elicitation {
	t.Helper()
	select {
	case e := <-a.asks:
		return e
	case <-time.After(3 * time.Second):
		t.Fatal("the terminal was never asked")
		return Elicitation{}
	}
}

func TestSavedLoginIsUsedWithoutAsking(t *testing.T) {
	cp := newFakeLogins("Chrome")
	cp.saved = []grantedLogin{{ID: "lg_1", Site: "httpbin.org"}}
	text := waitText(t, runFlow(t, cp, newFakeAsker(), RequestLoginInput{Site: "https://www.httpbin.org/", Reason: "test"}))
	if !strings.Contains(text, `"lg_1"`) || !strings.Contains(text, "was not asked") {
		t.Fatal(text)
	}
	if r := cp.get(); r.State != api.LoginCredentials || r.LoginID != "lg_1" {
		t.Fatalf("request left as %s with login %q", r.State, r.LoginID)
	}
}

func TestAskAgainSkipsTheSavedLogin(t *testing.T) {
	cp := newFakeLogins("Chrome")
	cp.saved = []grantedLogin{{ID: "lg_1", Site: "httpbin.org"}}
	asker := newFakeAsker()
	done := runFlow(t, cp, asker, RequestLoginInput{Site: "httpbin.org", Ask: true})
	nextAsk(t, asker)
	asker.answers <- ElicitAnswer{Action: "accept", Content: map[string]any{"method": "decline"}}
	if text := waitText(t, done); !strings.Contains(text, "declined") {
		t.Fatal(text)
	}
}

func TestTerminalChoicesListTheBrowsersOfAttachedTerminals(t *testing.T) {
	cp := newFakeLogins("Chrome", "Firefox")
	asker := newFakeAsker()
	done := runFlow(t, cp, asker, RequestLoginInput{Site: "httpbin.org"})
	e := nextAsk(t, asker)
	var titles []string
	for _, c := range e.Schema["properties"].(map[string]any)["method"].(map[string]any)["oneOf"].([]map[string]any) {
		titles = append(titles, c["title"].(string))
	}
	if len(titles) != 5 || !strings.HasPrefix(titles[0], "Username and password") || !strings.Contains(titles[2], "Chrome") || !strings.Contains(titles[3], "Firefox") {
		t.Fatal(titles)
	}
	asker.answers <- ElicitAnswer{Action: "cancel"}
	waitText(t, done)
}

func TestNoTerminalMeansNoTerminalPrompt(t *testing.T) {
	cp := newFakeLogins()
	asker := newFakeAsker()
	done := runFlow(t, cp, asker, RequestLoginInput{Site: "httpbin.org"})
	time.Sleep(300 * time.Millisecond)
	cp.set(func(r *api.SiteLoginRequest) { r.State = api.LoginDeclined })
	if text := waitText(t, done); !strings.Contains(text, "declined") {
		t.Fatal(text)
	}
	select {
	case e := <-asker.asks:
		t.Fatalf("asked %q with no terminal attached", e.Message)
	default:
	}
}

func TestDashboardAnswerClosesTheTerminalPrompt(t *testing.T) {
	cp := newFakeLogins("Chrome")
	asker := newFakeAsker()
	done := runFlow(t, cp, asker, RequestLoginInput{Site: "httpbin.org"})
	nextAsk(t, asker)
	cp.set(func(r *api.SiteLoginRequest) { r.State, r.Method = api.LoginSigningIn, api.LoginMethodHere })
	select {
	case err := <-asker.ended:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the terminal prompt stayed open after the dashboard answered")
	}
	if e := nextAsk(t, asker); !strings.HasSuffix(e.Message, "/sandboxes/li-test/logins/lr_1") {
		t.Fatalf("expected the sign-in link, got %+v", e)
	}
	cp.set(func(r *api.SiteLoginRequest) { r.State = api.LoginVerifying })
	if text := waitText(t, done); !strings.Contains(text, "signed in") {
		t.Fatal(text)
	}
}

func TestTerminalImportChoiceWaitsForTheComputer(t *testing.T) {
	cp := newFakeLogins("Chrome")
	asker := newFakeAsker()
	done := runFlow(t, cp, asker, RequestLoginInput{Site: "httpbin.org"})
	nextAsk(t, asker)
	asker.answers <- ElicitAnswer{Action: "accept", Content: map[string]any{"method": "import:Chrome"}}
	time.Sleep(300 * time.Millisecond)
	if r := cp.get(); r.State != api.LoginImporting || r.Method != api.LoginMethodImport {
		t.Fatalf("state %s method %s", r.State, r.Method)
	}
	cp.set(func(r *api.SiteLoginRequest) { r.State = api.LoginFailed; r.Detail = "You said no on your computer" })
	e := nextAsk(t, asker)
	if !strings.Contains(e.Message, "You said no") {
		t.Fatal(e.Message)
	}
	asker.answers <- ElicitAnswer{Action: "accept", Content: map[string]any{"method": "decline"}}
	if text := waitText(t, done); !strings.Contains(text, "Importing httpbin.org cookies from Chrome failed: You said no on your computer") || strings.Contains(text, "declined") {
		t.Fatal(text)
	}
}

func TestStoppingAfterSafariNeedsFullDiskAccessTellsClaudeWhy(t *testing.T) {
	cp := newFakeLogins("Chrome", "Safari")
	cp.req.NeedsAccess = []string{"Safari"}
	asker := newFakeAsker()
	done := runFlow(t, cp, asker, RequestLoginInput{Site: "httpbin.org"})
	e := nextAsk(t, asker)
	var titles []string
	for _, c := range e.Schema["properties"].(map[string]any)["method"].(map[string]any)["oneOf"].([]map[string]any) {
		titles = append(titles, c["title"].(string))
	}
	if titles[3] != "Copy from Safari (needs Full Disk Access)" || strings.Contains(titles[2], "Full Disk") {
		t.Fatal(titles)
	}
	asker.answers <- ElicitAnswer{Action: "accept", Content: map[string]any{"method": "import:Safari"}}
	time.Sleep(300 * time.Millisecond)
	cp.set(func(r *api.SiteLoginRequest) {
		r.State, r.Method, r.Browser = api.LoginFailed, api.LoginMethodImport, "Safari"
		r.Detail, r.Problem, r.App, r.Alternatives = "Safari's cookies need Full Disk Access, which Ghostty doesn't have.", api.ProblemFullDiskAccess, "Ghostty", []string{"Chrome"}
	})
	e = nextAsk(t, asker)
	if !strings.Contains(e.Message, "quit and reopen Ghostty, run ent claude -c and pick Safari again") {
		t.Fatal(e.Message)
	}
	asker.answers <- ElicitAnswer{Action: "accept", Content: map[string]any{"method": "decline"}}
	text := waitText(t, done)
	for _, want := range []string{"Importing httpbin.org cookies from Safari failed", "Full Disk Access for the user's terminal app (Ghostty)", "Sign in on a remote desktop", "copying from Chrome"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in %q", want, text)
		}
	}
}

func TestSavedLoginMatchesAPortOrASubdomainOfItsSite(t *testing.T) {
	for _, site := range []string{"localhost:8123", "http://localhost:8123/login", "accounts.localhost"} {
		cp := newFakeLogins("Chrome")
		cp.saved = []grantedLogin{{ID: "lg_other", Site: "example.com"}, {ID: "lg_1", Site: "localhost"}}
		text := waitText(t, runFlow(t, cp, newFakeAsker(), RequestLoginInput{Site: site, Reason: "test"}))
		if !strings.Contains(text, `"lg_1"`) {
			t.Fatalf("%s: %s", site, text)
		}
	}
}

func TestSavedLoginMatchesAnotherAddressOfTheSameAccount(t *testing.T) {
	for _, c := range []struct{ saved, asked string }{
		{"outlook.com", "outlook.live.com"},
		{"outlook.com", "https://login.live.com/"},
		{"outlook.com", "hotmail.com"},
		{"hotmail.com", "outlook.com"},
		{"live.com", "outlook.cloud.microsoft"},
		{"twitter.com", "x.com"},
	} {
		cp := newFakeLogins("Chrome")
		cp.saved = []grantedLogin{{ID: "lg_other", Site: "github.com"}, {ID: "lg_1", Site: c.saved}}
		text := waitText(t, runFlow(t, cp, newFakeAsker(), RequestLoginInput{Site: c.asked, Reason: "test"}))
		if !strings.Contains(text, `"lg_1"`) {
			t.Fatalf("saved %s, asked %s: %s", c.saved, c.asked, text)
		}
	}
}

func TestSavedLoginServesTheOtherSitesTheUserAdded(t *testing.T) {
	cp := newFakeLogins("Chrome")
	cp.saved = []grantedLogin{{ID: "lg_1", Site: "intranet.example", OtherSites: []string{"sso.example.org"}}}
	text := waitText(t, runFlow(t, cp, newFakeAsker(), RequestLoginInput{Site: "https://login.sso.example.org/start", Reason: "test"}))
	if !strings.Contains(text, `"lg_1"`) {
		t.Fatal(text)
	}
}

func TestSavedLoginOfAnUnrelatedSiteIsNotUsed(t *testing.T) {
	cp := newFakeLogins("Chrome")
	cp.saved = []grantedLogin{{ID: "lg_1", Site: "outlook.com"}}
	asker := newFakeAsker()
	done := runFlow(t, cp, asker, RequestLoginInput{Site: "github.com", Reason: "test"})
	nextAsk(t, asker)
	asker.answers <- ElicitAnswer{Action: "accept", Content: map[string]any{"method": "decline"}}
	if text := waitText(t, done); strings.Contains(text, "lg_1") {
		t.Fatal(text)
	}
}

func TestSavedLoginWithTheRequestedFieldsIsPreferred(t *testing.T) {
	cp := newFakeLogins("Chrome")
	cp.saved = []grantedLogin{
		{ID: "lg_plain", Site: "httpbin.org"},
		{ID: "lg_pin", Site: "httpbin.org", Fields: []api.LoginField{{Name: "email", Label: "Email", Kind: api.FieldText}, {Name: "pin", Label: "PIN", Kind: api.FieldSecret}}},
	}
	text := waitText(t, runFlow(t, cp, newFakeAsker(), RequestLoginInput{Site: "httpbin.org", Fields: []api.LoginField{{Name: "email"}, {Name: "pin"}}}))
	if !strings.Contains(text, `"lg_pin"`) || !strings.Contains(text, `"pin" (PIN)`) || !strings.Contains(text, `field "email"`) {
		t.Fatal(text)
	}
}

func TestInvalidFieldsAreRefusedBeforeAsking(t *testing.T) {
	cp := newFakeLogins("Chrome")
	_, err := loginFlow{request: cp.do}.run(t.Context(), RequestLoginInput{Site: "httpbin.org", Fields: []api.LoginField{{Name: "pin", Kind: "number"}}})
	if err == nil || !strings.Contains(err.Error(), "text, secret or totp") {
		t.Fatal(err)
	}
}

func TestSavedAccountThatSignsInWithGoogleSaysWhichButtonToUse(t *testing.T) {
	cp := newFakeLogins("Chrome")
	cp.saved = []grantedLogin{{ID: "lg_1", Site: "linear.app", Via: "google.com", Account: "karl@gmail.test"}}
	text := waitText(t, runFlow(t, cp, newFakeAsker(), RequestLoginInput{Site: "linear.app", Reason: "test"}))
	for _, want := range []string{"Continue with Google", "karl@gmail.test", "request_login for google.com", "no password"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in %s", want, text)
		}
	}
	if strings.Contains(text, "fill_secret") {
		t.Fatal(text)
	}
}
