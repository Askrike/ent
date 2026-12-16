package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Askrike/ent/extend"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

type fakeExtension struct {
	name   string
	answer func(ctx context.Context) error
	routes []extend.Route
	links  []extend.Link
	panel  extend.Panel
	host   extend.Host

	mu     sync.Mutex
	starts []extend.Start
}

func (f *fakeExtension) Name() string { return f.name }

func (f *fakeExtension) Attach(h extend.Host) error {
	f.host = h
	return nil
}

func (f *fakeExtension) CheckStart(ctx context.Context, start extend.Start) error {
	f.mu.Lock()
	f.starts = append(f.starts, start)
	f.mu.Unlock()
	if f.answer == nil {
		return nil
	}
	return f.answer(ctx)
}

func (f *fakeExtension) seen() []extend.Start {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]extend.Start(nil), f.starts...)
}

func (f *fakeExtension) Routes() []extend.Route { return f.routes }

func (f *fakeExtension) SettingsLinks(ctx context.Context, u extend.User) []extend.Link {
	return f.links
}

func (f *fakeExtension) AdminUserPanel(ctx context.Context, userID string) extend.Panel {
	return f.panel
}

type usageExtension struct{ fakeExtension }

func (*usageExtension) ReadsUsage() {}

func refuse(msg string) func(context.Context) error {
	return func(context.Context) error {
		return &extend.Refusal{Message: msg, Link: extend.Link{Label: "Open billing", Href: "/x/fake/portal"}}
	}
}

func extendedServer(t *testing.T, exts ...extend.Extension) *Server {
	t.Helper()
	return newServerWith(t, Config{Extensions: exts})
}

func TestStartChecksSeeTheRequestAndFailClosed(t *testing.T) {
	sb := extend.Sandbox{ID: "sbnew", Name: "web", Size: "medium", CPUs: 4, MemoryMB: 8192, DiskGB: 50}
	cases := []struct {
		name   string
		answer func(ctx context.Context) error
		want   string
	}{
		{"allow", nil, ""},
		{"refuse", refuse("Your trial has ended."), "Your trial has ended."},
		{"error", func(context.Context) error { return errors.New("connection refused") }, extensionUnavailable},
		{"wrapped refusal", func(context.Context) error {
			return errors.Join(errors.New("outer"), &extend.Refusal{Message: "Out of credit."})
		}, "Out of credit."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fake := &fakeExtension{name: "fake", answer: c.answer}
			s := extendedServer(t, fake)
			owner := addUser(t, s, "octocat", false)
			ownedSandbox(t, s, owner, api.SandboxRunning)
			ownedSandbox(t, s, owner, api.SandboxStopped)
			err := s.checkStart(t.Context(), extend.ActionStart, owner.ID, sb)
			if c.want == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
			} else {
				var refused startRefusal
				if !errors.As(err, &refused) || refused.msg != c.want {
					t.Fatalf("refusal %v", err)
				}
			}
			seen := fake.seen()
			if len(seen) != 1 {
				t.Fatalf("the extension saw %d starts", len(seen))
			}
			got := seen[0]
			if got.Action != extend.ActionStart || got.User.ID != owner.ID || got.User.Login != "octocat" || got.Sandbox != sb || got.Running != (extend.Running{Count: 1, CPUs: 1, MemoryMB: 1024}) {
				t.Fatalf("start %+v", got)
			}
		})
	}
}

func TestAStartCheckThatHangsIsCutOff(t *testing.T) {
	fake := &fakeExtension{name: "fake", answer: func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}}
	s := extendedServer(t, fake)
	owner := addUser(t, s, "octocat", false)
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	var refused startRefusal
	if err := s.checkStart(ctx, extend.ActionCreate, owner.ID, extend.Sandbox{}); !errors.As(err, &refused) || refused.msg != extensionUnavailable {
		t.Fatalf("a hanging check gave %v", err)
	}
}

func TestCreatingASandboxIsRefusedWhenAnExtensionSaysNo(t *testing.T) {
	fake := &fakeExtension{name: "fake", answer: refuse("Choose a plan to keep going.")}
	s := extendedServer(t, fake)
	u := addUser(t, s, "octocat", false)
	rec := send(s, "POST", "/api/v1/sandboxes", `{"name":"web","size":"medium"}`, sessionFor(t, s, u))
	var apiErr api.Error
	json.Unmarshal(rec.Body.Bytes(), &apiErr)
	if rec.Code != http.StatusForbidden || apiErr.Code != api.ErrorStartRefused || apiErr.Error != "Choose a plan to keep going." {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	if apiErr.Link == nil || apiErr.Link.Href != "https://ent.example.com/x/fake/portal" || apiErr.Link.Label != "Open billing" {
		t.Fatalf("link %+v", apiErr.Link)
	}
	if seen := fake.seen(); len(seen) != 1 || seen[0].Action != extend.ActionCreate || seen[0].Sandbox.Name != "web" || seen[0].Sandbox.Size != "medium" {
		t.Fatalf("starts %+v", seen)
	}
	if taken, _ := s.store.SandboxNameTaken(t.Context(), "web"); taken {
		t.Fatal("a refused sandbox was created")
	}
}

func TestStartForkAndTemplateCopiesGoThroughStartChecks(t *testing.T) {
	fake := &fakeExtension{name: "fake", answer: refuse("Out of credit.")}
	s := extendedServer(t, fake)
	registerWorker(t, s, "node1", "", 65536, allFeatures...)
	connectWorker(t, s, "node1")
	owner := addUser(t, s, "octocat", false)
	stopped := ownedSandbox(t, s, owner, api.SandboxStopped)
	stored, _ := s.store.Sandbox(t.Context(), stopped.ID)
	if _, _, err := s.startSandbox(t.Context(), stored); err == nil || !strings.Contains(err.Error(), "Out of credit.") {
		t.Fatalf("start: %v", err)
	}
	if rec, _ := s.store.Sandbox(t.Context(), stopped.ID); rec.State != api.SandboxStopped {
		t.Fatalf("a refused start left the sandbox %s", rec.State)
	}
	if _, err := s.forkSandbox(t.Context(), stored, "copy", owner, ""); err == nil || !strings.Contains(err.Error(), "Out of credit.") {
		t.Fatalf("fork: %v", err)
	}
	if _, err := s.copySandbox(t.Context(), sandboxCopy{src: stored, name: "tpl-copy", owner: owner, size: sizeOf(stored), template: &store.TemplateRecord{}}); err == nil || !strings.Contains(err.Error(), "Out of credit.") {
		t.Fatalf("from template: %v", err)
	}
	if _, err := s.copySandbox(t.Context(), sandboxCopy{src: stored, name: "saved", owner: owner, size: sizeOf(stored), noBoot: true, backingFor: "tpl1"}); err != nil && strings.Contains(err.Error(), "Out of credit.") {
		t.Fatalf("saving a template, which never runs, was checked: %v", err)
	}
	var actions []string
	for _, start := range fake.seen() {
		actions = append(actions, string(start.Action))
	}
	if strings.Join(actions, ",") != "start,fork,create" {
		t.Fatalf("checked %v", actions)
	}
}

func TestWithoutExtensionsNothingIsAskedOrShown(t *testing.T) {
	s := newTestServer(t)
	u := addUser(t, s, "octocat", false)
	if err := s.checkStart(t.Context(), extend.ActionCreate, u.ID, extend.Sandbox{}); err != nil {
		t.Fatal(err)
	}
	if st := statusWith(t, s, sessionFor(t, s, u)); len(st.SettingsLinks) != 0 {
		t.Fatalf("links %+v", st.SettingsLinks)
	}
	if rec := send(s, "GET", "/x/billing/portal", "", sessionFor(t, s, u)); rec.Code != http.StatusNotFound {
		t.Fatalf("/x/ without extensions: %d", rec.Code)
	}
}

func TestExtensionRoutesGetTheAuthTheyDeclare(t *testing.T) {
	var sawUser extend.User
	fake := &fakeExtension{name: "fake"}
	fake.routes = []extend.Route{
		{Pattern: "POST /x/fake/hooks/{id}", Auth: extend.AuthSelf, Handler: func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte("hook " + r.PathValue("id")))
		}},
		{Pattern: "GET /x/fake/portal", Auth: extend.AuthUser, Handler: func(w http.ResponseWriter, r *http.Request) {
			sawUser, _ = fake.host.CurrentUser(r)
			w.Write([]byte("portal"))
		}},
		{Pattern: "GET /x/fake/admin", Auth: extend.AuthAdmin, Handler: func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte("admin"))
		}},
	}
	s := extendedServer(t, fake)
	admin := addUser(t, s, "boss", true)
	alice := addUser(t, s, "alice", false)
	if rec := send(s, "POST", "/x/fake/hooks/42", "{}", nil); rec.Code != http.StatusOK || rec.Body.String() != "hook 42" {
		t.Fatalf("self-verified route: %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, "GET", "/x/fake/portal", "", nil); rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Fatalf("signed out portal: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if rec := send(s, "GET", "/x/fake/portal", "", sessionFor(t, s, alice)); rec.Code != http.StatusOK || sawUser.ID != alice.ID || sawUser.Login != "alice" {
		t.Fatalf("signed in portal: %d %+v", rec.Code, sawUser)
	}
	if rec := send(s, "GET", "/x/fake/admin", "", sessionFor(t, s, alice)); rec.Code != http.StatusForbidden {
		t.Fatalf("member on admin route: %d", rec.Code)
	}
	if rec := send(s, "GET", "/x/fake/admin", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("stranger on admin route: %d", rec.Code)
	}
	if rec := send(s, "GET", "/x/fake/admin", "", sessionFor(t, s, admin)); rec.Code != http.StatusOK {
		t.Fatalf("admin route: %d", rec.Code)
	}
	if rec := send(s, "GET", "/x/fake/hooks/42", "", nil); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("wrong method: %d", rec.Code)
	}
	if rec := send(s, "GET", "/x/fake/nothing", "", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown route: %d", rec.Code)
	}
}

func TestAnExtensionBodyIsCappedForSelfVerifiedRoutes(t *testing.T) {
	var readErr error
	fake := &fakeExtension{name: "fake", routes: []extend.Route{{Pattern: "POST /x/fake/hook", Auth: extend.AuthSelf, Handler: func(w http.ResponseWriter, r *http.Request) {
		_, readErr = json.NewDecoder(r.Body).Token()
		buf := make([]byte, extensionBodyLimit+1)
		for readErr == nil {
			_, readErr = r.Body.Read(buf)
		}
	}}}}
	s := extendedServer(t, fake)
	send(s, "POST", "/x/fake/hook", `"`+strings.Repeat("x", extensionBodyLimit+10)+`"`, nil)
	var tooLarge *http.MaxBytesError
	if !errors.As(readErr, &tooLarge) {
		t.Fatalf("an oversized body read as %v", readErr)
	}
}

func TestBadExtensionsStopTheServer(t *testing.T) {
	ok := func(w http.ResponseWriter, r *http.Request) {}
	cases := map[string][]extend.Extension{
		"bad name":       {&fakeExtension{name: "Billing!"}},
		"same name":      {&fakeExtension{name: "a"}, &fakeExtension{name: "a"}},
		"outside prefix": {&fakeExtension{name: "a", routes: []extend.Route{{Pattern: "GET /api/v1/sandboxes", Handler: ok}}}},
		"other prefix":   {&fakeExtension{name: "a", routes: []extend.Route{{Pattern: "GET /x/b/thing", Handler: ok}}}},
		"no method":      {&fakeExtension{name: "a", routes: []extend.Route{{Pattern: "/x/a/thing", Handler: ok}}}},
		"no handler":     {&fakeExtension{name: "a", routes: []extend.Route{{Pattern: "GET /x/a/thing"}}}},
		"unknown auth":   {&fakeExtension{name: "a", routes: []extend.Route{{Pattern: "GET /x/a/thing", Auth: 9, Handler: ok}}}},
		"twice":          {&fakeExtension{name: "a", routes: []extend.Route{{Pattern: "GET /x/a/{id}", Handler: ok}, {Pattern: "GET /x/a/{other}", Handler: ok}}}},
	}
	for name, exts := range cases {
		cfg := Config{BaseURL: "https://ent.example.com", DataDir: t.TempDir(), Extensions: exts}
		if s, err := New(cfg); err == nil {
			s.Close()
			t.Errorf("%s: the server started", name)
		}
	}
}

func TestSettingsLinksAndAdminPanelsComeFromExtensions(t *testing.T) {
	fake := &fakeExtension{
		name: "fake",
		links: []extend.Link{
			{Label: "Billing", Href: "/x/fake/portal", Description: "Plan and invoices."},
			{Label: "Unsafe", Href: "javascript:alert(1)"},
		},
		panel: extend.Panel{Title: "Billing", Rows: []extend.Row{{Label: "Plan", Value: "$100"}}, Link: extend.Link{Label: "Open in billing", Href: "https://billing.example/admin/u1"}},
	}
	s := extendedServer(t, fake)
	admin := addUser(t, s, "boss", true)
	alice := addUser(t, s, "alice", false)
	st := statusWith(t, s, sessionFor(t, s, alice))
	if len(st.SettingsLinks) != 1 || st.SettingsLinks[0] != (api.Link{Label: "Billing", Href: "https://ent.example.com/x/fake/portal", Description: "Plan and invoices."}) {
		t.Fatalf("links %+v", st.SettingsLinks)
	}
	if st := statusWith(t, s, nil); len(st.SettingsLinks) != 0 {
		t.Fatalf("signed out links %+v", st.SettingsLinks)
	}
	token := userToken(t, s, admin)
	if detail := decode[api.AdminUserDetail](t, call(s, "GET", "/api/v1/admin/users/"+alice.ID, token)); !detail.Panels {
		t.Fatal("the user page does not know there are panels")
	}
	panels := decode[[]api.AdminPanel](t, call(s, "GET", "/api/v1/admin/users/"+alice.ID+"/panels", token))
	if len(panels) != 1 || panels[0].Title != "Billing" || len(panels[0].Rows) != 1 || panels[0].Rows[0].Value != "$100" || panels[0].Link == nil || panels[0].Link.Href != "https://billing.example/admin/u1" {
		t.Fatalf("panels %+v", panels)
	}
	if rec := call(s, "GET", "/api/v1/admin/users/"+alice.ID+"/panels", userToken(t, s, alice)); rec.Code != http.StatusForbidden {
		t.Fatalf("a member read panels: %d", rec.Code)
	}
}

func TestHostStopsEveryRunningSandboxOfTheUser(t *testing.T) {
	fake := &fakeExtension{name: "fake"}
	s := extendedServer(t, fake)
	connectWorker(t, s, "node1")
	owner := addUser(t, s, "octocat", false)
	running := ownedSandbox(t, s, owner, api.SandboxRunning)
	ownedSandbox(t, s, owner, api.SandboxStopped)
	other := sandboxWithDisk(t, s, "node1", api.SandboxRunning, 30)
	if r, err := fake.host.Running(t.Context(), owner.ID); err != nil || r != (extend.Running{Count: 1, CPUs: 1, MemoryMB: 1024}) {
		t.Fatalf("running %+v %v", r, err)
	}
	stopped, err := fake.host.StopUserSandboxes(t.Context(), owner.ID)
	if err != nil || len(stopped) != 1 || stopped[0] != running.ID {
		t.Fatalf("stopped %v %v", stopped, err)
	}
	if rec, _ := s.store.Sandbox(t.Context(), running.ID); rec.State != api.SandboxStopping {
		t.Fatalf("the running sandbox is %s", rec.State)
	}
	if rec, _ := s.store.Sandbox(t.Context(), other.ID); rec.State != api.SandboxRunning {
		t.Fatalf("another user's sandbox is %s", rec.State)
	}
}

func TestUsageReadersNeverSeeUsageFromBeforeTheyWereAdded(t *testing.T) {
	dir := t.TempDir()
	plain, err := New(Config{BaseURL: "https://ent.example.com", DataDir: dir, Addr: ":0"})
	if err != nil {
		t.Fatal(err)
	}
	sandboxWithDisk(t, plain, "node1", api.SandboxRunning, 30)
	if err := plain.store.CheckpointUsage(t.Context(), time.Now().Add(5*time.Minute), func(store.SandboxRecord) bool { return false }); err != nil {
		t.Fatal(err)
	}
	if hours, _ := plain.store.TopUsersByRunningHours(t.Context(), time.Now().Add(-time.Hour), time.Now().Add(10*time.Minute), 5); len(hours) != 1 {
		t.Fatalf("usage is not recorded without extensions: %+v", hours)
	}
	plain.Close()
	reader := &usageExtension{fakeExtension{name: "meter"}}
	metered, err := New(Config{BaseURL: "https://ent.example.com", DataDir: dir, Addr: ":0", Extensions: []extend.Extension{reader}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { metered.Close() })
	if segs, err := reader.host.UsageSegments(t.Context(), 0, 100); err != nil || len(segs) != 0 {
		t.Fatalf("the reader sees usage from before it was added: %+v %v", segs, err)
	}
	for range 2 {
		sandboxWithDisk(t, metered, "node1", api.SandboxRunning, 50)
	}
	if err := metered.store.CheckpointUsage(t.Context(), time.Now().Add(5*time.Minute), func(store.SandboxRecord) bool { return false }); err != nil {
		t.Fatal(err)
	}
	first, _ := reader.host.UsageSegments(t.Context(), 0, 1)
	if len(first) != 1 || first[0].DiskGB != 50 || first[0].End.Sub(first[0].Start) < 5*time.Minute-time.Second {
		t.Fatalf("first page %+v", first)
	}
	rest, _ := reader.host.UsageSegments(t.Context(), first[0].ID, 100)
	if len(rest) != 1 || rest[0].ID <= first[0].ID {
		t.Fatalf("second page %+v", rest)
	}
}

type pricedExtension struct{ fakeExtension }

func (*pricedExtension) SizePrices() map[string]string {
	return map[string]string{"small": "$0.018/h", "large": "$0.072/h"}
}

func TestSizePricesComeFromExtensions(t *testing.T) {
	s := extendedServer(t, &pricedExtension{fakeExtension{name: "fake"}})
	alice := addUser(t, s, "alice", false)
	sizes := decode[[]api.Size](t, call(s, "GET", "/api/v1/sizes", userToken(t, s, alice)))
	prices := map[string]string{}
	for _, size := range sizes {
		prices[size.Name] = size.Price
	}
	if prices["small"] != "$0.018/h" || prices["medium"] != "" || prices["large"] != "$0.072/h" {
		t.Fatalf("sizes %+v", sizes)
	}
	plain := newServerWith(t, Config{})
	bob := addUser(t, plain, "bob", false)
	for _, size := range decode[[]api.Size](t, call(plain, "GET", "/api/v1/sizes", userToken(t, plain, bob))) {
		if size.Price != "" {
			t.Fatalf("a server without extensions priced %+v", size)
		}
	}
}

func TestHostStopsSandboxesWithTheReasonTheExtensionGives(t *testing.T) {
	fake := &fakeExtension{name: "fake"}
	s := extendedServer(t, fake)
	connectWorker(t, s, "node1")
	owner := addUser(t, s, "octocat", false)
	running := ownedSandbox(t, s, owner, api.SandboxRunning)
	stopper, ok := fake.host.(extend.ReasonedStopHost)
	if !ok {
		t.Fatal("the host cannot stop sandboxes with a reason")
	}
	stopped, err := stopper.StopUserSandboxesBecause(t.Context(), owner.ID, "Stopped when your credit ran out")
	if err != nil || len(stopped) != 1 {
		t.Fatalf("stopped %v %v", stopped, err)
	}
	if rec, _ := s.store.Sandbox(t.Context(), running.ID); rec.StopReason != "Stopped when your credit ran out" {
		t.Fatalf("stop reason %q", rec.StopReason)
	}
}

type notedExtension struct{ fakeExtension }

func (*notedExtension) SignInNote() extend.SignInNote {
	return extend.SignInNote{Text: "Invite only for now.", Links: []extend.Link{{Label: "Help", Href: "/legal/help"}, {Label: "Bad", Href: "javascript:alert(1)"}}}
}

func TestTheSignInPageGetsTheSignupModeAndExtensionNotes(t *testing.T) {
	s := extendedServer(t, &notedExtension{fakeExtension{name: "fake"}})
	st := statusWith(t, s, nil)
	if st.Signup != "invite" || st.SignInNote != "Invite only for now." || len(st.SignInLinks) != 1 || st.SignInLinks[0].Href != "https://ent.example.com/legal/help" {
		t.Fatalf("status %+v", st)
	}
	plain := newServerWith(t, Config{Signup: "open"})
	if st := statusWith(t, plain, nil); st.Signup != "open" || st.SignInNote != "" || len(st.SignInLinks) != 0 {
		t.Fatalf("plain status %+v", st)
	}
}

type openNotedExtension struct{ fakeExtension }

func (*openNotedExtension) SignInNote() extend.SignInNote {
	return extend.SignInNote{Text: "Invite only for now.", OpenText: "Questions? Write to us."}
}

func TestTheSignInNoteFollowsWhetherSignupHasRoom(t *testing.T) {
	s := extendedServer(t, &openNotedExtension{fakeExtension{name: "fake"}})
	addUser(t, s, "admin", true)
	if st := statusWith(t, s, nil); st.SignInNote != "Invite only for now." {
		t.Fatalf("invite note %q", st.SignInNote)
	}
	if err := s.store.SetSettingJSON(t.Context(), signupSettingKey, signupPolicy{Mode: "open", Limit: 2}); err != nil {
		t.Fatal(err)
	}
	if st := statusWith(t, s, nil); st.Signup != "open" || st.SignInNote != "Questions? Write to us." {
		t.Fatalf("open status %+v", st)
	}
	addUser(t, s, "alice", false)
	if st := statusWith(t, s, nil); st.Signup != "invite" || st.SignInNote != "Invite only for now." {
		t.Fatalf("full status %+v", st)
	}
}

func TestARoutineRunRefusedForCreditSaysWhyAndLinksToBilling(t *testing.T) {
	s := extendedServer(t, &fakeExtension{name: "fake", answer: refuse("Your plan has ended. Choose a plan to keep going.")})
	registerWorker(t, s, "node1", "", 65536, allFeatures...)
	connectWorker(t, s, "node1")
	owner := addUser(t, s, "octocat", false)
	stopped := ownedSandbox(t, s, owner, api.SandboxStopped)
	for _, kind := range []string{"sandbox", "fork"} {
		rec := store.RoutineRecord{ID: "rt_" + kind, UserID: owner.ID, Name: "nightly", Prompt: "tick", Status: api.RoutineActive, Action: api.ActionStart,
			Place: api.Place{Kind: kind, Sandbox: stopped.ID}}
		run := store.RunRecord{}
		run.ID = "run" + randomID(10)
		_, err := s.runSandbox(t.Context(), rec, &run)
		if err == nil || !strings.Contains(err.Error(), "Your plan has ended. Choose a plan to keep going. Open billing: https://") {
			t.Fatalf("%s run reason: %v", kind, err)
		}
	}
}
