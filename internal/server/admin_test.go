package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

func suspend(t *testing.T, s *Server, admin api.User, target api.User, reason string) *httptest.ResponseRecorder {
	t.Helper()
	return callBody(s, "POST", "/api/v1/admin/users/"+target.ID+"/suspend", userToken(t, s, admin), `{"reason":`+jsonString(reason)+`}`)
}

func jsonString(v string) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

func TestSuspensionLocksTheUserOutEverywhere(t *testing.T) {
	s := newTestServer(t)
	connectWorker(t, s, "node1")
	admin := addUser(t, s, "boss", true)
	mallory := addUser(t, s, "mallory", false)
	cookie := sessionFor(t, s, mallory)
	cliToken := userToken(t, s, mallory)
	mcpToken := userToken(t, s, mallory)
	running := ownedSandbox(t, s, mallory, api.SandboxRunning)
	stopped := ownedSandbox(t, s, mallory, api.SandboxStopped)
	sandboxToken := "bat_" + randomHex(24)
	if err := s.store.CreateSandboxToken(t.Context(), api.APIToken{ID: randomID(10), Name: "sandbox", Prefix: sandboxToken[:10], CreatedAt: time.Now()}, hashToken(sandboxToken), running.ID); err != nil {
		t.Fatal(err)
	}
	hookRoutine := decode[api.Routine](t, callBody(s, "POST", "/api/v1/routines", cliToken, `{"name":"hook","prompt":"go","action":"start","place":{"kind":"sandbox","sandbox":"`+stopped.Name+`"},"policy":{"overlap":"parallel"},"triggers":[{"kind":"webhook"}]}`))
	hookPath := strings.TrimPrefix(hookRoutine.Triggers[0].URL, s.cfg.BaseURL)
	before := postHook(s, hookPath, `{}`, nil)
	if before.Code != http.StatusAccepted {
		t.Fatalf("webhook before suspension: %d %s", before.Code, before.Body)
	}
	pendingRun := decode[api.HookWebhookResponse](t, before).Runs[0]

	device := decode[api.DeviceCode](t, callBody(s, "POST", "/api/v1/auth/device", "", `{"name":"laptop"}`))
	approve := httptest.NewRequest("POST", "/api/v1/auth/device/approve", strings.NewReader(`{"userCode":"`+device.UserCode+`"}`))
	approve.AddCookie(cookie)
	if got := serve(s, approve); got.Code != http.StatusOK {
		t.Fatalf("approve device: %d %s", got.Code, got.Body)
	}

	if got := suspend(t, s, admin, mallory, ""); got.Code != http.StatusBadRequest {
		t.Fatalf("a suspension without a reason: %d", got.Code)
	}
	got := suspend(t, s, admin, mallory, "Crypto mining")
	if got.Code != http.StatusOK {
		t.Fatalf("suspend: %d %s", got.Code, got.Body)
	}
	if row := decode[api.AdminUser](t, got); row.Status != api.UserSuspended || row.SuspendReason != "Crypto mining" {
		t.Fatalf("suspended row %+v", row)
	}
	if rec, _ := s.store.Sandbox(t.Context(), running.ID); rec.State != api.SandboxStopping || rec.StopReason != suspendStopReason {
		t.Fatalf("the running sandbox is %s (%q)", rec.State, rec.StopReason)
	}

	me := httptest.NewRequest("GET", "/api/v1/me", nil)
	me.AddCookie(cookie)
	if got := serve(s, me); got.Code != http.StatusUnauthorized {
		t.Errorf("dashboard session: %d", got.Code)
	}
	for name, token := range map[string]string{"api token": cliToken, "mcp token": mcpToken, "sandbox token": sandboxToken} {
		if got := call(s, "GET", "/api/v1/sandboxes", token); got.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d", name, got.Code)
		}
	}
	poll := callBody(s, "POST", "/api/v1/auth/device/poll", "", `{"code":"`+device.Code+`"}`)
	if poll.Code == http.StatusOK && strings.Contains(poll.Body.String(), `"token"`) {
		t.Errorf("CLI device sign-in handed out a token: %s", poll.Body)
	}
	if got := postHook(s, hookPath, `{}`, nil); got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), "Crypto mining") {
		t.Errorf("webhook after suspension: %d %s", got.Code, got.Body)
	}
	if _, err := s.runStartJob(t.Context(), []byte(`{"run":"`+pendingRun.ID+`"}`)); err != nil {
		t.Fatal(err)
	}
	if run, _ := s.store.Run(t.Context(), pendingRun.ID); run.Status != api.RunFailed || !strings.Contains(run.Reason, "suspended") {
		t.Errorf("a routine run of a suspended user is %s: %q", run.Status, run.Reason)
	}
	if err := s.authorizeRun(t.Context(), billingStart, mallory.ID, billingSandboxOf(stopped)); err == nil || !strings.Contains(err.Error(), "suspended") {
		t.Errorf("starting a sandbox of a suspended user: %v", err)
	}
	adminStart := callBody(s, "POST", "/api/v1/sandboxes/"+stopped.ID+"/start", userToken(t, s, admin), "")
	if adminStart.Code != http.StatusForbidden {
		t.Errorf("the admin started a suspended user's sandbox: %d %s", adminStart.Code, adminStart.Body)
	}

	if got := callBody(s, "POST", "/api/v1/admin/users/"+mallory.ID+"/unsuspend", userToken(t, s, admin), ""); got.Code != http.StatusOK {
		t.Fatalf("unsuspend: %d %s", got.Code, got.Body)
	}
	if got := call(s, "GET", "/api/v1/sandboxes", cliToken); got.Code != http.StatusUnauthorized {
		t.Errorf("a revoked token came back after unsuspending: %d", got.Code)
	}
	if got := call(s, "GET", "/api/v1/sandboxes", userToken(t, s, mallory)); got.Code != http.StatusOK {
		t.Errorf("a new token after unsuspending: %d", got.Code)
	}

	entries, _ := s.store.Audit(t.Context(), store.AuditQuery{Target: mallory.ID})
	if len(entries) != 2 || entries[0].Action != "user.unsuspend" || entries[1].Action != "user.suspend" || entries[1].Details["reason"] != "Crypto mining" || entries[1].ActorLogin != "boss" || entries[1].TargetLabel != "mallory" {
		t.Fatalf("audit %+v", entries)
	}
}

func TestSuspendedGitHubSignInShowsTheReason(t *testing.T) {
	s := newTestServer(t)
	u := addUser(t, s, "mallory", false)
	if err := s.store.SuspendUser(t.Context(), u.ID, "Phishing pages", time.Now()); err != nil {
		t.Fatal(err)
	}
	u, _ = s.store.User(t.Context(), u.ID)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/auth/github/callback", nil)
	if err := s.startSession(rec, req, u.ID, "github"); err == nil {
		t.Fatal("a suspended user got a session")
	}
	s.suspendedSignIn(rec, req, u)
	if loc := rec.Header().Get("Location"); loc != "/login?error=suspended" {
		t.Fatalf("redirect %q", loc)
	}
	var message string
	for _, c := range rec.Result().Cookies() {
		if c.Name == loginErrorCookie {
			message = c.Value
		}
	}
	if message == "" {
		t.Fatal("no message cookie")
	}
	if !strings.Contains(suspendedMessage(u), "Phishing pages") {
		t.Fatal(suspendedMessage(u))
	}
}

func TestAdminCannotBeSuspendedAndMembersCannotSuspend(t *testing.T) {
	s := newTestServer(t)
	admin := addUser(t, s, "boss", true)
	member := addUser(t, s, "alice", false)
	if got := suspend(t, s, admin, admin, "x"); got.Code != http.StatusBadRequest {
		t.Errorf("suspending the admin: %d", got.Code)
	}
	if got := suspend(t, s, member, admin, "x"); got.Code != http.StatusForbidden {
		t.Errorf("a member suspending: %d", got.Code)
	}
	for _, path := range []string{"/api/v1/admin/overview", "/api/v1/admin/users", "/api/v1/admin/users/" + member.ID, "/api/v1/admin/audit", "/api/v1/admin/flags"} {
		if got := call(s, "GET", path, userToken(t, s, member)); got.Code != http.StatusForbidden {
			t.Errorf("member GET %s: %d", path, got.Code)
		}
	}
}

func TestEveryMutatingAdminRouteIsAudited(t *testing.T) {
	for _, r := range registeredRoutes(t) {
		if r.guard != "adminAuth" && r.guard != "setupOrAdmin" {
			continue
		}
		if strings.HasPrefix(r.pattern, "GET ") {
			continue
		}
		if _, ok := auditedAdminRoutes[r.pattern]; !ok {
			t.Errorf("%s: %q changes something as the admin but has no entry in auditedAdminRoutes", r.at, r.pattern)
		}
	}
}

func TestAdminActionsAreAudited(t *testing.T) {
	s := newTestServer(t)
	connectWorker(t, s, "node1")
	admin := addUser(t, s, "boss", true)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, admin)
	if got := callBody(s, "PATCH", "/api/v1/users/"+alice.ID, token, `{"quota":{"cpus":4,"memoryMB":8192,"diskGB":50}}`); got.Code != http.StatusOK {
		t.Fatalf("quota: %d %s", got.Code, got.Body)
	}
	if got := callBody(s, "PATCH", "/api/v1/users/"+alice.ID, token, `{"quota":{"cpus":-1}}`); got.Code != http.StatusBadRequest {
		t.Fatalf("bad quota: %d", got.Code)
	}
	box := ownedSandbox(t, s, alice, api.SandboxRunning)
	if got := callBody(s, "POST", "/api/v1/sandboxes/"+box.ID+"/stop", token, ""); got.Code >= 300 {
		t.Fatalf("stop: %d %s", got.Code, got.Body)
	}
	mine := ownedSandbox(t, s, admin, api.SandboxRunning)
	callBody(s, "POST", "/api/v1/sandboxes/"+mine.ID+"/stop", token, "")
	if got := callBody(s, "POST", "/api/v1/join-tokens", token, "{}"); got.Code >= 300 {
		t.Fatalf("join token: %d %s", got.Code, got.Body)
	}

	entries, err := s.store.Audit(t.Context(), store.AuditQuery{})
	if err != nil {
		t.Fatal(err)
	}
	actions := []string{}
	for _, e := range entries {
		actions = append(actions, e.Action)
	}
	want := []string{"worker.join_token_create", "sandbox.stop", "user.quota"}
	if strings.Join(actions, ",") != strings.Join(want, ",") {
		t.Fatalf("audited %v, want %v", actions, want)
	}
	quota := entries[2]
	if quota.TargetLabel != "alice" || quota.ActorID != admin.ID || quota.Details["to"] == nil || quota.Details["from"] == nil {
		t.Fatalf("quota entry %+v", quota)
	}
	if stop := entries[1]; stop.TargetID != box.ID || stop.Details["owner"] != "alice" {
		t.Fatalf("stop entry %+v", stop)
	}
	page := decode[api.AuditPage](t, call(s, "GET", "/api/v1/admin/audit?action=user.&limit=5", token))
	if len(page.Entries) != 1 || len(page.Actions) != 3 {
		t.Fatalf("audit page %+v", page)
	}
	if got := call(s, "GET", "/api/v1/admin/audit?since=yesterday", token); got.Code != http.StatusBadRequest {
		t.Fatalf("bad since: %d", got.Code)
	}
}

func TestDeletingAUserNeedsTheirLoginAndRemovesEverything(t *testing.T) {
	s := newTestServer(t)
	admin := addUser(t, s, "boss", true)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, admin)
	aliceToken := userToken(t, s, alice)
	box := ownedSandbox(t, s, alice, api.SandboxStopped)
	callBody(s, "POST", "/api/v1/routines", aliceToken, `{"name":"hook","prompt":"go","action":"start","place":{"kind":"sandbox","sandbox":"`+box.Name+`"},"triggers":[{"kind":"webhook"}]}`)
	if err := s.store.SetEnvVar(t.Context(), alice.ID, "OPENAI_KEY", "sk-1", true); err != nil {
		t.Fatal(err)
	}
	s.recordSignIn(httptest.NewRequest("GET", "/", nil), alice.ID, "github")
	if got := callBody(s, "DELETE", "/api/v1/admin/users/"+alice.ID, token, `{"confirm":"bob"}`); got.Code != http.StatusBadRequest {
		t.Fatalf("wrong confirmation: %d", got.Code)
	}
	if got := callBody(s, "DELETE", "/api/v1/admin/users/"+alice.ID, token, `{"confirm":"@Alice"}`); got.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", got.Code, got.Body)
	}
	if _, err := s.store.User(t.Context(), alice.ID); err == nil {
		t.Error("the user survived")
	}
	if got := call(s, "GET", "/api/v1/sandboxes", aliceToken); got.Code != http.StatusUnauthorized {
		t.Errorf("their token: %d", got.Code)
	}
	if env, _ := s.store.EnvVars(t.Context(), alice.ID); len(env) != 0 {
		t.Errorf("their secrets survived: %v", env)
	}
	if routines, _ := s.store.UserRoutines(t.Context(), alice.ID); len(routines) != 0 {
		t.Errorf("their routines survived: %d", len(routines))
	}
	if ins, _ := s.store.SignIns(t.Context(), alice.ID); len(ins) != 0 {
		t.Errorf("their sign-ins survived")
	}
	if rec, err := s.store.Sandbox(t.Context(), box.ID); err == nil && rec.State != api.SandboxDeleting {
		t.Errorf("their sandbox is %s", rec.State)
	}
	if entries, _ := s.store.Audit(t.Context(), store.AuditQuery{Action: "user.delete"}); len(entries) != 1 || entries[0].TargetLabel != "alice" {
		t.Errorf("audit %+v", entries)
	}
}

func TestAdminUsersPageAndDetail(t *testing.T) {
	s := newTestServer(t)
	admin := addUser(t, s, "boss", true)
	token := userToken(t, s, admin)
	for _, login := range []string{"carol", "dave", "erin"} {
		addUser(t, s, login, false)
	}
	page := decode[api.AdminUserPage](t, call(s, "GET", "/api/v1/admin/users?sort=login&limit=2&offset=1", token))
	if page.Total != 4 || len(page.Users) != 2 || page.Users[0].Login != "carol" || page.Limit != 2 {
		t.Fatalf("page %+v", page)
	}
	if got := call(s, "GET", "/api/v1/admin/users?sort=password", token); got.Code != http.StatusBadRequest {
		t.Fatalf("unknown sort: %d", got.Code)
	}
	if got := call(s, "GET", "/api/v1/admin/users?status=banned", token); got.Code != http.StatusBadRequest {
		t.Fatalf("unknown status: %d", got.Code)
	}
	invited := decode[api.AdminUserPage](t, call(s, "GET", "/api/v1/admin/users?status=invited&q=er", token))
	if invited.Total != 1 || invited.Users[0].Login != "erin" {
		t.Fatalf("invited %+v", invited)
	}
	erin := invited.Users[0]
	ownedSandbox(t, s, erin.User, api.SandboxRunning)
	s.recordSignIn(httptest.NewRequest("GET", "/", nil), erin.ID, "github")
	detail := decode[api.AdminUserDetail](t, call(s, "GET", "/api/v1/admin/users/"+erin.ID, token))
	if detail.Login != "erin" || len(detail.SandboxList) != 1 || detail.SandboxList[0].LastActiveAt == nil || len(detail.HoursByDay) != usageDays || len(detail.SignIns) != 1 || detail.Billing {
		t.Fatalf("detail %+v", detail)
	}
	if got := call(s, "GET", "/api/v1/admin/users/unobody", token); got.Code != http.StatusNotFound {
		t.Fatalf("unknown user: %d", got.Code)
	}
	overview := decode[api.AdminOverview](t, call(s, "GET", "/api/v1/admin/overview", token))
	if overview.Users != 4 || overview.RunningCPUs != 1 || overview.Running != 1 || len(overview.Signups) != usageDays || overview.Signups[usageDays-1].Value != 4 {
		t.Fatalf("overview %+v", overview)
	}
	billing := decode[api.AdminBilling](t, call(s, "GET", "/api/v1/admin/users/"+erin.ID+"/billing", token))
	if billing.Available {
		t.Fatalf("billing without a billing service: %+v", billing)
	}
}

func TestBillingSummaryIsSignedAndFailsSoftly(t *testing.T) {
	var gotPath, gotSignature string
	answer := `{"plan":"100","status":"active","credit":41960000,"wallet":-120000,"trial_used":true,"link":"https://billing.example/admin/users/u1"}`
	fail := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		gotPath, gotSignature = r.URL.Path, r.Header.Get(billingSignatureHeader)
		if verifyBillingSignature([]byte(testBillingSecret), gotSignature, body, time.Now()) != nil || r.Method != "GET" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if fail {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Write([]byte(answer))
	}))
	t.Cleanup(srv.Close)
	s := newBillingServer(t, srv.URL)
	admin := addUser(t, s, "boss", true)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, admin)
	got := decode[api.AdminBilling](t, call(s, "GET", "/api/v1/admin/users/"+alice.ID+"/billing", token))
	if gotPath != "/v1/users/"+alice.ID+"/summary" || !strings.HasPrefix(gotSignature, "t=") {
		t.Fatalf("billing was called at %q with %q", gotPath, gotSignature)
	}
	if !got.Available || got.Summary == nil || got.Summary.Plan != "100" || got.Summary.Credit != 41960000 || got.Summary.Wallet != -120000 || !got.Summary.TrialUsed || got.Summary.Link == "" || got.Error != "" {
		t.Fatalf("summary %+v", got)
	}
	answer = `{"plan":"x","link":"javascript:alert(1)"}`
	got = decode[api.AdminBilling](t, call(s, "GET", "/api/v1/admin/users/"+alice.ID+"/billing", token))
	if got.Summary == nil || got.Summary.Link != "" {
		t.Fatalf("an unsafe link was kept: %+v", got.Summary)
	}
	fail = true
	got = decode[api.AdminBilling](t, call(s, "GET", "/api/v1/admin/users/"+alice.ID+"/billing", token))
	if !got.Available || got.Summary != nil || got.Error != "Billing unavailable" {
		t.Fatalf("failure %+v", got)
	}
	if detail := decode[api.AdminUserDetail](t, call(s, "GET", "/api/v1/admin/users/"+alice.ID, token)); !detail.Billing {
		t.Fatal("the detail does not say billing is on")
	}
}

func TestBillingNeverListsUsageFromBeforeItWasTurnedOn(t *testing.T) {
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
		t.Fatalf("usage is not recorded without billing: %+v", hours)
	}
	plain.Close()
	secretFile := dir + "/billing.secret"
	if err := os.WriteFile(secretFile, []byte(testBillingSecret), 0o600); err != nil {
		t.Fatal(err)
	}
	billed, err := New(Config{BaseURL: "https://ent.example.com", DataDir: dir, Addr: ":0", BillingURL: "https://billing.example", BillingSecretFile: secretFile})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { billed.Close() })
	var page billingUsagePage
	json.Unmarshal(serve(billed, signedBillingRequest("GET", "/api/v1/billing/usage?after=0", "", time.Now())).Body.Bytes(), &page)
	if len(page.Segments) != 0 {
		t.Fatalf("billing sees usage from before it was on: %+v", page.Segments)
	}
	sandboxWithDisk(t, billed, "node1", api.SandboxRunning, 30)
	if err := billed.store.CheckpointUsage(t.Context(), time.Now().Add(5*time.Minute), func(store.SandboxRecord) bool { return false }); err != nil {
		t.Fatal(err)
	}
	json.Unmarshal(serve(billed, signedBillingRequest("GET", "/api/v1/billing/usage?after=0", "", time.Now())).Body.Bytes(), &page)
	if len(page.Segments) != 1 {
		t.Fatalf("segments made with billing on: %+v", page.Segments)
	}
}
