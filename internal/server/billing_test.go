package server

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const testBillingSecret = "0123456789abcdef0123456789abcdef0123456789abcdef"

type fakeBilling struct {
	mu       sync.Mutex
	answer   func(w http.ResponseWriter)
	requests []billingAuthorizeRequest
	srv      *httptest.Server
}

func newFakeBilling(t *testing.T, answer func(w http.ResponseWriter)) *fakeBilling {
	f := &fakeBilling{answer: answer}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/v1/authorize" || verifyBillingSignature([]byte(testBillingSecret), r.Header.Get(billingSignatureHeader), body, time.Now()) != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req billingAuthorizeRequest
		json.Unmarshal(body, &req)
		f.mu.Lock()
		f.requests = append(f.requests, req)
		f.mu.Unlock()
		f.answer(w)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeBilling) seen() []billingAuthorizeRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]billingAuthorizeRequest(nil), f.requests...)
}

func answerJSON(v any) func(w http.ResponseWriter) {
	return func(w http.ResponseWriter) { json.NewEncoder(w).Encode(v) }
}

func newServerWith(t *testing.T, cfg Config) *Server {
	t.Helper()
	cfg.BaseURL, cfg.DataDir, cfg.Addr = "https://ent.example.com", t.TempDir(), ":0"
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func newBillingServer(t *testing.T, billingURL string) *Server {
	t.Helper()
	secretFile := filepath.Join(t.TempDir(), "billing.secret")
	if err := os.WriteFile(secretFile, []byte(testBillingSecret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return newServerWith(t, Config{BillingURL: billingURL, BillingSecretFile: secretFile})
}

func TestBillingSignatureAcceptsOnlyFreshExactSignatures(t *testing.T) {
	secret := []byte(testBillingSecret)
	now := time.Now()
	body := []byte(`{"x":1}`)
	good := signBilling(secret, now, body)
	if err := verifyBillingSignature(secret, good, body, now); err != nil {
		t.Fatalf("a fresh signature was refused: %v", err)
	}
	cases := map[string]struct {
		header string
		body   []byte
	}{
		"other body":      {good, []byte(`{"x":2}`)},
		"other secret":    {signBilling([]byte("another secret that is long enough to use"), now, body), body},
		"six minutes":     {signBilling(secret, now.Add(-6*time.Minute), body), body},
		"from the future": {signBilling(secret, now.Add(2*time.Minute), body), body},
		"no v1":           {"t=" + good[2:strings.Index(good, ",")], body},
		"not hex":         {strings.Split(good, ",")[0] + ",v1=zz", body},
		"empty":           {"", body},
	}
	for name, c := range cases {
		if err := verifyBillingSignature(secret, c.header, c.body, now); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := verifyBillingSignature(secret, signBilling(secret, now.Add(-4*time.Minute), body), body, now); err != nil {
		t.Errorf("a four minute old signature was refused: %v", err)
	}
}

func TestBillingTicketIsSignedAndExpiresInAMinute(t *testing.T) {
	secret := []byte(testBillingSecret)
	now := time.Now()
	ticket := makeBillingTicket(secret, api.User{ID: "u1", Login: "octocat", Admin: true}, now)
	payload, mac, ok := strings.Cut(ticket, ".")
	if !ok || mac != billingMAC(secret, payload) {
		t.Fatalf("ticket %q is not payload.hmac", ticket)
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		t.Fatal(err)
	}
	var got billingTicket
	json.Unmarshal(raw, &got)
	if got.UID != "u1" || got.Login != "octocat" || !got.Admin || got.Exp != now.Add(time.Minute).Unix() {
		t.Fatalf("ticket payload %+v", got)
	}
}

func TestBillingNeedsALongSecret(t *testing.T) {
	short := filepath.Join(t.TempDir(), "short")
	os.WriteFile(short, []byte("tooshort"), 0o600)
	for name, cfg := range map[string]Config{
		"no secret":    {BillingURL: "https://billing.example"},
		"short secret": {BillingURL: "https://billing.example", BillingSecretFile: short},
		"bad url":      {BillingURL: "billing.example", BillingSecretFile: short},
		"bad signup":   {Signup: "everyone"},
	} {
		cfg.BaseURL, cfg.DataDir = "https://ent.example.com", t.TempDir()
		if s, err := New(cfg); err == nil {
			s.Close()
			t.Errorf("%s: the server started", name)
		}
	}
}

func TestOpenSignupCreatesAMemberWithTheDefaultQuota(t *testing.T) {
	newFakeGitHub(t, githubProfile{ID: 11, Login: "alice"}, githubProfile{ID: 22, Login: "bob", Name: "Bob"})
	s := newServerWith(t, Config{Signup: "open", DefaultQuota: api.Quota{CPUs: 4, MemoryMB: 8192, DiskGB: 100}})
	withGitHubApp(t, s)
	if c, _ := signIn(t, s, "alice"); c == nil {
		t.Fatal("the first sign-in did not create the admin")
	}
	cookie, _ := signIn(t, s, "bob")
	if cookie == nil {
		t.Fatal("open signup refused a stranger")
	}
	st := statusWith(t, s, cookie)
	if st.User == nil || st.User.Login != "bob" || st.User.Admin || st.User.Name != "Bob" {
		t.Fatalf("signed up as %+v", st.User)
	}
	if st.User.Quota != (api.Quota{CPUs: 4, MemoryMB: 8192, DiskGB: 100}) {
		t.Fatalf("quota %+v", st.User.Quota)
	}
	again, _ := signIn(t, s, "bob")
	if again == nil {
		t.Fatal("signing in again failed")
	}
	users, _ := s.store.Users(t.Context())
	if len(users) != 2 {
		t.Fatalf("%d users after signing in twice", len(users))
	}
}

func TestInviteSignupStillRefusesStrangers(t *testing.T) {
	newFakeGitHub(t, githubProfile{ID: 11, Login: "alice"}, githubProfile{ID: 22, Login: "bob"})
	s := newTestServer(t)
	withGitHubApp(t, s)
	signIn(t, s, "alice")
	if c, _ := signIn(t, s, "bob"); c != nil {
		t.Fatal("invite mode let a stranger in")
	}
	if _, err := s.store.UserByGitHubID(t.Context(), 22); err == nil {
		t.Fatal("invite mode created an account")
	}
}

func TestParseQuota(t *testing.T) {
	q, err := ParseQuota("cpus=4, memory=8,disk=100")
	if err != nil || q != (api.Quota{CPUs: 4, MemoryMB: 8192, DiskGB: 100}) {
		t.Fatalf("%+v %v", q, err)
	}
	if q, err := ParseQuota(""); err != nil || q != (api.Quota{}) {
		t.Fatalf("empty: %+v %v", q, err)
	}
	for _, bad := range []string{"cpus", "cpus=-1", "gpus=1", "memory=lots"} {
		if _, err := ParseQuota(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestAuthorizeAsksBillingAndFailsClosed(t *testing.T) {
	old := billingAuthorizeWait
	billingAuthorizeWait = 300 * time.Millisecond
	t.Cleanup(func() { billingAuthorizeWait = old })
	sb := billingSandbox{ID: "sbnew", Name: "web", Size: "medium", CPUs: 4, MemoryMB: 8192, DiskGB: 50}
	cases := []struct {
		name   string
		answer func(w http.ResponseWriter)
		want   string
	}{
		{"allow", answerJSON(billingAuthorizeAnswer{Allow: true}), ""},
		{"deny", answerJSON(billingAuthorizeAnswer{Reason: "Your trial has ended."}), "Your trial has ended."},
		{"timeout", func(w http.ResponseWriter) { time.Sleep(time.Second) }, billingUnavailable},
		{"error", func(w http.ResponseWriter) { w.WriteHeader(http.StatusInternalServerError) }, billingUnavailable},
		{"garbage", func(w http.ResponseWriter) { w.Write([]byte("ok")) }, billingUnavailable},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fake := newFakeBilling(t, c.answer)
			s := newBillingServer(t, fake.srv.URL)
			owner := addUser(t, s, "octocat", false)
			ownedSandbox(t, s, owner, api.SandboxRunning)
			ownedSandbox(t, s, owner, api.SandboxStopped)
			err := s.authorizeRun(t.Context(), billingStart, owner.ID, sb)
			if c.want == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
			} else {
				be, ok := err.(billingError)
				if !ok || !strings.Contains(be.msg, c.want) || !strings.Contains(be.msg, "https://ent.example.com/billing") {
					t.Fatalf("refusal %v", err)
				}
			}
			seen := fake.seen()
			if len(seen) != 1 {
				t.Fatalf("billing saw %d requests", len(seen))
			}
			req := seen[0]
			if req.Action != "start" || req.User.ID != owner.ID || req.User.Login != "octocat" || req.Sandbox != sb || req.Running != (billingRunning{Count: 1, CPUs: 1, MemoryMB: 1024}) {
				t.Fatalf("authorize request %+v", req)
			}
		})
	}
}

func TestCreatingASandboxIsRefusedWhenBillingSaysNo(t *testing.T) {
	fake := newFakeBilling(t, answerJSON(billingAuthorizeAnswer{Reason: "Choose a plan to keep going."}))
	s := newBillingServer(t, fake.srv.URL)
	u := addUser(t, s, "octocat", false)
	rec := send(s, "POST", "/api/v1/sandboxes", `{"name":"web","size":"medium"}`, sessionFor(t, s, u))
	var apiErr api.Error
	json.Unmarshal(rec.Body.Bytes(), &apiErr)
	if rec.Code != http.StatusPaymentRequired || apiErr.Code != api.ErrorBillingRequired || !strings.Contains(apiErr.Error, "Choose a plan") || !strings.Contains(apiErr.Error, "/billing") {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	if seen := fake.seen(); len(seen) != 1 || seen[0].Action != "create" || seen[0].Sandbox.Name != "web" || seen[0].Sandbox.Size != "medium" {
		t.Fatalf("authorize requests %+v", seen)
	}
	if taken, _ := s.store.SandboxNameTaken(t.Context(), "web"); taken {
		t.Fatal("a refused sandbox was created")
	}
}

func TestWithoutBillingNothingIsAsked(t *testing.T) {
	s := newTestServer(t)
	u := addUser(t, s, "octocat", false)
	if err := s.authorizeRun(t.Context(), billingCreate, u.ID, billingSandbox{}); err != nil {
		t.Fatal(err)
	}
	if st := statusWith(t, s, nil); st.Billing {
		t.Fatal("status says billing is on")
	}
	if rec := send(s, "GET", "/billing", "", sessionFor(t, s, u)); rec.Code != http.StatusNotFound {
		t.Fatalf("/billing without billing: %d", rec.Code)
	}
}

func signedBillingRequest(method, path, body string, at time.Time) *http.Request {
	req := httptest.NewRequest(method, "https://ent.example.com"+path, strings.NewReader(body))
	req.Header.Set(billingSignatureHeader, signBilling([]byte(testBillingSecret), at, []byte(body)))
	return req
}

func serve(s *Server, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestBillingRoutesAcceptOnlyTheBillingSignature(t *testing.T) {
	s := newBillingServer(t, "https://billing.example")
	admin := addUser(t, s, "admin", true)
	paths := []struct{ method, path string }{
		{"GET", "/api/v1/billing/usage"},
		{"GET", "/api/v1/billing/users/" + admin.ID},
		{"POST", "/api/v1/billing/users/" + admin.ID + "/stop"},
	}
	for _, p := range paths {
		withToken := httptest.NewRequest(p.method, "https://ent.example.com"+p.path, nil)
		withToken.Header.Set("Authorization", "Bearer "+userToken(t, s, admin))
		withToken.AddCookie(sessionFor(t, s, admin))
		if rec := serve(s, withToken); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s with the admin's token: %d", p.method, p.path, rec.Code)
		}
		if rec := serve(s, signedBillingRequest(p.method, p.path, "", time.Now().Add(-10*time.Minute))); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s with an old signature: %d", p.method, p.path, rec.Code)
		}
		forged := signedBillingRequest(p.method, p.path, "", time.Now())
		forged.Header.Set(billingSignatureHeader, signBilling([]byte("not the shared secret but long enough"), time.Now(), nil))
		if rec := serve(s, forged); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s with a forged signature: %d", p.method, p.path, rec.Code)
		}
		if rec := serve(s, signedBillingRequest(p.method, p.path, "", time.Now())); rec.Code != http.StatusOK {
			t.Errorf("%s %s signed: %d %s", p.method, p.path, rec.Code, rec.Body)
		}
	}
}

func TestBillingUsageListsClosedSegmentsInPages(t *testing.T) {
	s := newBillingServer(t, "https://billing.example")
	for range 3 {
		sandboxWithDisk(t, s, "node1", api.SandboxRunning, 50)
	}
	if err := s.store.CheckpointUsage(t.Context(), time.Now().Add(5*time.Minute), func(store.SandboxRecord) bool { return false }); err != nil {
		t.Fatal(err)
	}
	sandboxWithDisk(t, s, "node1", api.SandboxRunning, 50)
	var page billingUsagePage
	rec := serve(s, signedBillingRequest("GET", "/api/v1/billing/usage?after=0&limit=2", "", time.Now()))
	json.Unmarshal(rec.Body.Bytes(), &page)
	if len(page.Segments) != 2 || page.Next != page.Segments[1].ID {
		t.Fatalf("first page: %s", rec.Body)
	}
	if seg := page.Segments[0]; seg.End.Sub(seg.Start) < 5*time.Minute-time.Second || seg.End.Sub(seg.Start) > 5*time.Minute+time.Second || seg.DiskGB != 50 {
		t.Fatalf("segment %+v", seg)
	}
	rec = serve(s, signedBillingRequest("GET", "/api/v1/billing/usage?after="+jsonNumber(page.Next), "", time.Now()))
	var rest billingUsagePage
	json.Unmarshal(rec.Body.Bytes(), &rest)
	if len(rest.Segments) != 1 || rest.Segments[0].ID <= page.Next {
		t.Fatalf("second page: %s", rec.Body)
	}
	rec = serve(s, signedBillingRequest("GET", "/api/v1/billing/usage?after="+jsonNumber(rest.Next), "", time.Now()))
	var empty billingUsagePage
	json.Unmarshal(rec.Body.Bytes(), &empty)
	if len(empty.Segments) != 0 || empty.Next != rest.Next || !strings.Contains(rec.Body.String(), `"segments":[]`) {
		t.Fatalf("last page: %s", rec.Body)
	}
}

func jsonNumber(n int64) string {
	raw, _ := json.Marshal(n)
	return string(raw)
}

func TestBillingUserShowsWhatRuns(t *testing.T) {
	s := newBillingServer(t, "https://billing.example")
	rec := sandboxWithDisk(t, s, "node1", api.SandboxRunning, 30)
	sandboxWithDisk(t, s, "node1", api.SandboxStopped, 30)
	out := serve(s, signedBillingRequest("GET", "/api/v1/billing/users/"+rec.UserID, "", time.Now()))
	var view billingUserView
	json.Unmarshal(out.Body.Bytes(), &view)
	if out.Code != http.StatusOK || view.ID != rec.UserID || view.Running != (billingRunning{Count: 1, CPUs: 1, MemoryMB: 1024}) {
		t.Fatalf("user: %d %s", out.Code, out.Body)
	}
	if out := serve(s, signedBillingRequest("GET", "/api/v1/billing/users/unobody", "", time.Now())); out.Code != http.StatusNotFound {
		t.Fatalf("unknown user: %d", out.Code)
	}
}

func TestBillingStopStopsEveryRunningSandboxOfTheUser(t *testing.T) {
	s := newBillingServer(t, "https://billing.example")
	connectWorker(t, s, "node1")
	owner := addUser(t, s, "octocat", false)
	running := ownedSandbox(t, s, owner, api.SandboxRunning)
	ownedSandbox(t, s, owner, api.SandboxStopped)
	other := sandboxWithDisk(t, s, "node1", api.SandboxRunning, 30)
	out := serve(s, signedBillingRequest("POST", "/api/v1/billing/users/"+running.UserID+"/stop", "", time.Now()))
	var got billingStopped
	json.Unmarshal(out.Body.Bytes(), &got)
	if out.Code != http.StatusOK || len(got.Stopped) != 1 || got.Stopped[0] != running.ID {
		t.Fatalf("stop: %d %s", out.Code, out.Body)
	}
	if rec, _ := s.store.Sandbox(t.Context(), running.ID); rec.State != api.SandboxStopping {
		t.Fatalf("the running sandbox is %s", rec.State)
	}
	if rec, _ := s.store.Sandbox(t.Context(), other.ID); rec.State != api.SandboxRunning {
		t.Fatalf("another user's sandbox is %s", rec.State)
	}
}

func TestBillingPortalRedirectsWithATicket(t *testing.T) {
	s := newBillingServer(t, "https://billing.example")
	u := addUser(t, s, "octocat", false)
	if st := statusWith(t, s, nil); !st.Billing {
		t.Fatal("status does not say billing is on")
	}
	if rec := send(s, "GET", "/billing", "", nil); rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Fatalf("signed out: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	rec := send(s, "GET", "/billing", "", sessionFor(t, s, u))
	loc, err := url.Parse(rec.Header().Get("Location"))
	if rec.Code != http.StatusFound || err != nil || loc.Host != "billing.example" || loc.Path != "/portal" {
		t.Fatalf("redirect: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	payload, mac, _ := strings.Cut(loc.Query().Get("ticket"), ".")
	raw, _ := base64.RawURLEncoding.DecodeString(payload)
	var ticket billingTicket
	json.Unmarshal(raw, &ticket)
	if mac != billingMAC([]byte(testBillingSecret), payload) || ticket.UID != u.ID || ticket.Admin || ticket.Exp-time.Now().Unix() > 60 {
		t.Fatalf("ticket %+v", ticket)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("the ticket redirect may be cached")
	}
}

func ownedSandbox(t *testing.T, s *Server, owner api.User, state api.SandboxState) store.SandboxRecord {
	t.Helper()
	rec := store.SandboxRecord{Sandbox: api.Sandbox{
		ID: "sb" + randomID(10), Name: "sb-" + randomID(6), NodeID: "node1", State: state,
		Size: "custom", CPUs: 1, MemoryMB: 1024, DiskGB: 30, UserID: owner.ID, CreatedAt: time.Now().UTC(),
	}}
	if err := s.store.CreateSandbox(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

func TestStartForkAndTemplateCopiesGoThroughBilling(t *testing.T) {
	fake := newFakeBilling(t, answerJSON(billingAuthorizeAnswer{Reason: "Out of credit."}))
	s := newBillingServer(t, fake.srv.URL)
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
		t.Fatalf("saving a template, which never runs, asked billing: %v", err)
	}
	var actions []string
	for _, req := range fake.seen() {
		actions = append(actions, req.Action)
	}
	if strings.Join(actions, ",") != "start,fork,create" {
		t.Fatalf("billing was asked for %v", actions)
	}
}
