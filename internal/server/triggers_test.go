package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/store"
)

func callBody(s *Server, method, path, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	return v
}

type fakeTriggerWorld struct {
	mu       sync.Mutex
	s        *Server
	forkErr  error
	stopErrs []error
	ready    chan struct{}
	sessions map[string]string
	stopped  []string
	removed  []string
	prompts  []string
	started  []string
}

func (f *fakeTriggerWorld) install(t *testing.T) {
	f.sessions = map[string]string{}
	f.s.triggers.deps = triggerDeps{
		fork: func(ctx context.Context, src store.SandboxRecord, name string, owner api.User) (store.SandboxRecord, error) {
			if f.forkErr != nil {
				return store.SandboxRecord{}, f.forkErr
			}
			rec := store.SandboxRecord{Sandbox: api.Sandbox{ID: "sb" + randomID(10), Name: name, NodeID: src.NodeID, State: api.SandboxCreating, Size: "small", UserID: owner.ID, CreatedAt: time.Now().UTC()}}
			if err := f.s.store.CreateSandbox(ctx, rec); err != nil {
				return rec, err
			}
			return rec, nil
		},
		start: func(ctx context.Context, rec store.SandboxRecord) error {
			f.mu.Lock()
			f.started = append(f.started, rec.ID)
			f.mu.Unlock()
			return nil
		},
		waitReady: func(ctx context.Context, id string) (store.SandboxRecord, error) {
			if f.ready != nil {
				<-f.ready
			}
			return f.s.store.Sandbox(ctx, id)
		},
		startSession: func(ctx context.Context, rec store.SandboxRecord, req api.NewSession) (api.ClaudeSession, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.prompts = append(f.prompts, req.Prompt)
			return api.ClaudeSession{ID: newSessionID(), SandboxID: rec.ID}, nil
		},
		sessionState: func(ctx context.Context, sandboxID, sessionID string) (string, bool, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			status, ok := f.sessions[sessionID]
			return status, ok, nil
		},
		stop: func(ctx context.Context, id string) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.stopped = append(f.stopped, id)
			if len(f.stopErrs) > 0 {
				err := f.stopErrs[0]
				f.stopErrs = f.stopErrs[1:]
				return err
			}
			return nil
		},
		remove: func(ctx context.Context, id string) error {
			f.mu.Lock()
			f.removed = append(f.removed, id)
			f.mu.Unlock()
			return nil
		},
	}
}

func (f *fakeTriggerWorld) setSession(id, status string) {
	f.mu.Lock()
	f.sessions[id] = status
	f.mu.Unlock()
}

func newTriggerWorld(t *testing.T) (*Server, *fakeTriggerWorld) {
	s := newTestServer(t)
	f := &fakeTriggerWorld{s: s}
	f.install(t)
	return s, f
}

func createTrigger(t *testing.T, s *Server, token, body string) api.Trigger {
	t.Helper()
	res := callBody(s, "POST", "/api/v1/triggers", token, body)
	if res.Code != http.StatusCreated {
		t.Fatalf("create trigger: %d %s", res.Code, res.Body.String())
	}
	return decode[api.Trigger](t, res)
}

func hookToken(t *testing.T, s *Server, url string) string {
	t.Helper()
	token, ok := strings.CutPrefix(url, s.cfg.BaseURL+"/hooks/")
	if !ok || len(token) < 43 {
		t.Fatalf("unexpected hook URL %q", url)
	}
	return token
}

func runOf(t *testing.T, s *Server, id string) store.TriggerRunRecord {
	t.Helper()
	rec, err := s.store.TriggerRun(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func TestTriggersAreScopedToTheirOwner(t *testing.T) {
	s, _ := newTriggerWorld(t)
	alice := addUser(t, s, "alice", false)
	bob := addUser(t, s, "bob", false)
	admin := addUser(t, s, "root", true)
	aliceToken, bobToken := userToken(t, s, alice), userToken(t, s, bob)
	addSandbox(t, s, alice.ID, "sbgolden", "")
	tr := createTrigger(t, s, aliceToken, `{"name":"QA","sandbox":"nsbgolden","prompt":"test {{sha}}"}`)
	if tr.Name != "qa" || tr.Target != api.TriggerTargetFork || tr.Cleanup != api.TriggerCleanupStop || tr.Concurrency != api.TriggerConcurrencySkip || !tr.Enabled {
		t.Fatalf("defaults not applied: %+v", tr)
	}
	hookToken(t, s, tr.URL)
	if got := callBody(s, "GET", "/api/v1/triggers/qa", aliceToken, ""); got.Code != http.StatusOK || decode[api.Trigger](t, got).URL != "" {
		t.Fatalf("owner get by name: %d %s", got.Code, got.Body.String())
	}
	if list := decode[[]api.Trigger](t, callBody(s, "GET", "/api/v1/triggers", bobToken, "")); len(list) != 0 {
		t.Fatalf("bob sees %d triggers", len(list))
	}
	if list := decode[[]api.Trigger](t, callBody(s, "GET", "/api/v1/triggers", userToken(t, s, admin), "")); len(list) != 1 {
		t.Fatalf("admin sees %d triggers", len(list))
	}
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/api/v1/triggers/" + tr.ID, ""},
		{"GET", "/api/v1/triggers/qa", ""},
		{"PATCH", "/api/v1/triggers/" + tr.ID, `{"enabled":false}`},
		{"DELETE", "/api/v1/triggers/" + tr.ID, ""},
		{"POST", "/api/v1/triggers/" + tr.ID + "/rotate", ""},
		{"POST", "/api/v1/triggers/" + tr.ID + "/run", ""},
		{"GET", "/api/v1/triggers/" + tr.ID + "/runs", ""},
	} {
		if got := callBody(s, c.method, c.path, bobToken, c.body); got.Code != http.StatusNotFound {
			t.Errorf("bob %s %s: got %d", c.method, c.path, got.Code)
		}
	}
	if got := callBody(s, "POST", "/api/v1/triggers", bobToken, `{"name":"steal","sandbox":"sbgolden","prompt":"x"}`); got.Code != http.StatusNotFound {
		t.Fatalf("bob made a trigger on alice's sandbox: %d", got.Code)
	}
	if got := callBody(s, "POST", "/api/v1/triggers", aliceToken, `{"name":"qa","sandbox":"sbgolden","prompt":"x"}`); got.Code != http.StatusConflict {
		t.Fatalf("duplicate name: %d", got.Code)
	}
	for _, body := range []string{
		`{"name":"1234","sandbox":"sbgolden","prompt":"x"}`,
		`{"name":"ok","sandbox":"sbgolden","prompt":"  "}`,
		`{"name":"ok","sandbox":"sbgolden","prompt":"x","cleanup":"explode"}`,
		`{"name":"ok","sandbox":"sbgolden","prompt":"x","target":"cloud"}`,
		`{"name":"ok","sandbox":"sbgolden","prompt":"x","concurrency":"many"}`,
		`{"name":"ok","prompt":"x"}`,
	} {
		if got := callBody(s, "POST", "/api/v1/triggers", aliceToken, body); got.Code != http.StatusBadRequest {
			t.Errorf("%s: got %d", body, got.Code)
		}
	}
	if got := callBody(s, "GET", "/api/v1/triggers", "", ""); got.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous list: %d", got.Code)
	}
}

func TestHookForksRunsAndCleansUp(t *testing.T) {
	s, f := newTriggerWorld(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	golden := addSandbox(t, s, alice.ID, "sbgolden", "")
	tr := createTrigger(t, s, token, `{"name":"qa","sandbox":"sbgolden","prompt":"test {{sha}} on {{ref}}"}`)
	hook := "/hooks/" + hookToken(t, s, tr.URL)

	if got := callBody(s, "POST", "/hooks/wrong-token", "", `{}`); got.Code != http.StatusNotFound {
		t.Fatalf("bad token: %d", got.Code)
	}
	if got := callBody(s, "POST", hook, "", strings.Repeat("x", hookBodyLimit+1)); got.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body: %d", got.Code)
	}
	res := callBody(s, "POST", hook, "", `{"sha":"abc123","ref":"refs/heads/main"}`)
	if res.Code != http.StatusAccepted {
		t.Fatalf("fire: %d %s", res.Code, res.Body.String())
	}
	fired := decode[api.TriggerFired](t, res)
	if fired.Run == "" || fired.StatusURL != tr.URL+"/runs/"+fired.Run {
		t.Fatalf("fired %+v", fired)
	}
	skipped := callBody(s, "POST", hook, "", `{}`)
	if skipped.Code != http.StatusOK || !decode[api.TriggerFired](t, skipped).Skipped {
		t.Fatalf("second event while running: %d %s", skipped.Code, skipped.Body.String())
	}
	s.triggers.wg.Wait()

	run := runOf(t, s, fired.Run)
	if run.Status != api.TriggerRunRunning || run.SandboxID == golden.ID || !strings.HasPrefix(run.SandboxName, "qa-") || run.SessionID == "" {
		t.Fatalf("run after start: %+v", run.TriggerRun)
	}
	if !strings.HasPrefix(f.prompts[0], "test abc123 on refs/heads/main") || !strings.Contains(f.prompts[0], "--run "+run.ID) {
		t.Fatalf("prompt: %s", f.prompts[0])
	}
	if run.Event != "ref=refs/heads/main sha=abc123" {
		t.Fatalf("event summary %q", run.Event)
	}

	status := decode[api.TriggerRun](t, callBody(s, "GET", hook+"/runs/"+run.ID, "", ""))
	if status.SessionURL != s.cfg.BaseURL+"/sandboxes/"+run.SandboxName+"/sessions/"+run.SessionID {
		t.Fatalf("status session URL %q", status.SessionURL)
	}
	other := createTrigger(t, s, token, `{"name":"other","sandbox":"sbgolden","prompt":"x"}`)
	if got := callBody(s, "GET", "/hooks/"+hookToken(t, s, other.URL)+"/runs/"+run.ID, "", ""); got.Code != http.StatusNotFound {
		t.Fatalf("another trigger's token read this run: %d", got.Code)
	}

	if _, err := s.reportTriggerRun(t.Context(), golden.ID, api.TriggerReport{Run: run.ID, Outcome: api.TriggerOutcomePass}); err == nil {
		t.Fatal("a different sandbox reported on this run")
	}
	if _, err := s.reportTriggerRun(t.Context(), run.SandboxID, api.TriggerReport{Outcome: "maybe"}); err == nil {
		t.Fatal("invalid outcome accepted")
	}
	if _, err := s.reportTriggerRun(t.Context(), run.SandboxID, api.TriggerReport{Outcome: api.TriggerOutcomeFail, Summary: "login page 500s"}); err != nil {
		t.Fatal(err)
	}

	f.setSession(run.SessionID, "busy")
	s.checkTriggerRuns(t.Context())
	if got := runOf(t, s, run.ID); got.Status != api.TriggerRunRunning {
		t.Fatalf("busy run became %s", got.Status)
	}
	f.setSession(run.SessionID, "waiting")
	s.checkTriggerRuns(t.Context())
	if got := runOf(t, s, run.ID); got.Status != api.TriggerRunRunning {
		t.Fatalf("waiting run became %s", got.Status)
	}
	f.setSession(run.SessionID, "idle")
	s.checkTriggerRuns(t.Context())
	done := runOf(t, s, run.ID)
	if done.Status != api.TriggerRunFinished || done.Outcome != api.TriggerOutcomeFail || done.Summary != "login page 500s" || done.FinishedAt == nil {
		t.Fatalf("finished run: %+v", done.TriggerRun)
	}
	if len(f.stopped) != 1 || f.stopped[0] != run.SandboxID || len(f.removed) != 0 {
		t.Fatalf("cleanup stopped %v removed %v", f.stopped, f.removed)
	}

	runs := decode[[]api.TriggerRun](t, callBody(s, "GET", "/api/v1/triggers/qa/runs", token, ""))
	if len(runs) != 2 || runs[0].Status != api.TriggerRunSkipped || runs[1].ID != run.ID {
		t.Fatalf("runs %+v", runs)
	}

	rotated := decode[api.Trigger](t, callBody(s, "POST", "/api/v1/triggers/qa/rotate", token, ""))
	if got := callBody(s, "POST", hook, "", `{}`); got.Code != http.StatusNotFound {
		t.Fatalf("old hook after rotate: %d", got.Code)
	}
	newHook := "/hooks/" + hookToken(t, s, rotated.URL)
	callBody(s, "PATCH", "/api/v1/triggers/qa", token, `{"enabled":false}`)
	if got := callBody(s, "POST", newHook, "", `{}`); got.Code != http.StatusConflict {
		t.Fatalf("disabled hook: %d", got.Code)
	}
	if got := callBody(s, "POST", "/api/v1/triggers/qa/run", token, `{}`); got.Code == http.StatusConflict {
		t.Fatalf("a manual run of a disabled trigger was refused")
	}
}

func TestSandboxTargetIsStartedAndNeverCleanedUp(t *testing.T) {
	s, f := newTriggerWorld(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	target := addSandbox(t, s, alice.ID, "sbwork", "")
	createTrigger(t, s, token, `{"name":"nightly","target":"sandbox","sandbox":"sbwork","prompt":"go","cleanup":"delete","concurrency":"parallel"}`)
	first := decode[api.TriggerRun](t, callBody(s, "POST", "/api/v1/triggers/nightly/run", token, `not json`))
	second := callBody(s, "POST", "/api/v1/triggers/nightly/run", token, ``)
	if second.Code != http.StatusAccepted {
		t.Fatalf("parallel run: %d", second.Code)
	}
	s.triggers.wg.Wait()
	run := runOf(t, s, first.ID)
	if run.SandboxID != target.ID || run.Status != api.TriggerRunRunning || !strings.HasPrefix(run.Event, "manual run by alice") {
		t.Fatalf("run %+v", run.TriggerRun)
	}
	if len(f.started) != 2 {
		t.Fatalf("stopped target was started %d times", len(f.started))
	}
	f.setSession(run.SessionID, "busy")
	s.checkTriggerRuns(t.Context())
	delete(f.sessions, run.SessionID)
	s.checkTriggerRuns(t.Context())
	if got := runOf(t, s, run.ID); got.Status != api.TriggerRunFinished || got.Outcome != api.TriggerOutcomeUnknown {
		t.Fatalf("ended session: %+v", got.TriggerRun)
	}
	if len(f.stopped)+len(f.removed) != 0 {
		t.Fatalf("a sandbox target was cleaned up: stopped %v removed %v", f.stopped, f.removed)
	}
}

func TestRunFailsWithTheForkError(t *testing.T) {
	s, f := newTriggerWorld(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	addSandbox(t, s, alice.ID, "sbgolden", "")
	createTrigger(t, s, token, `{"name":"qa","sandbox":"sbgolden","prompt":"go"}`)
	f.forkErr = quotaError{"over quota: this needs 4 vCPU"}
	fired := decode[api.TriggerRun](t, callBody(s, "POST", "/api/v1/triggers/qa/run", token, `{}`))
	s.triggers.wg.Wait()
	run := runOf(t, s, fired.ID)
	if run.Status != api.TriggerRunFailed || run.Error != "over quota: this needs 4 vCPU" || run.FinishedAt == nil {
		t.Fatalf("run %+v", run.TriggerRun)
	}
	if len(f.stopped) != 0 {
		t.Fatal("cleanup ran without a fork")
	}
	f.forkErr = nil
	if got := callBody(s, "POST", "/api/v1/triggers/qa/run", token, `{}`); got.Code != http.StatusAccepted {
		t.Fatalf("a failed run blocked the next one: %d", got.Code)
	}
	s.triggers.wg.Wait()
}

func TestMetaReportComesFromTheRunsSandbox(t *testing.T) {
	s, _ := newTriggerWorld(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	if err := s.store.CreateNode(t.Context(), api.Node{ID: "node", Name: "w1", CreatedAt: time.Now()}, hashToken("nodetoken")); err != nil {
		t.Fatal(err)
	}
	addSandbox(t, s, alice.ID, "sbgolden", "")
	createTrigger(t, s, token, `{"name":"qa","sandbox":"sbgolden","prompt":"go"}`)
	fired := decode[api.TriggerRun](t, callBody(s, "POST", "/api/v1/triggers/qa/run", token, `{}`))
	s.triggers.wg.Wait()
	run := runOf(t, s, fired.ID)
	report := func(sandbox, body string) int {
		req := httptest.NewRequest("POST", "/api/v1/meta/trigger-report", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer nodetoken")
		req.Header.Set(api.HeaderSandbox, sandbox)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	if got := report("sbgolden", `{"run":"`+run.ID+`","outcome":"pass","summary":"x"}`); got != http.StatusNotFound {
		t.Fatalf("report from another sandbox: %d", got)
	}
	if got := report(run.SandboxID, `{"outcome":"pass","summary":"all flows work"}`); got != http.StatusOK {
		t.Fatalf("report: %d", got)
	}
	if got := runOf(t, s, run.ID); got.Outcome != api.TriggerOutcomePass || got.Summary != "all flows work" {
		t.Fatalf("run %+v", got.TriggerRun)
	}
	s.finishRun(t.Context(), api.Trigger{}, runOf(t, s, run.ID).TriggerRun, api.TriggerRunFailed, "timed out")
	if got := report(run.SandboxID, `{"run":"`+run.ID+`","outcome":"pass","summary":"late"}`); got != http.StatusConflict {
		t.Fatalf("report on an ended run: %d", got)
	}
}

func TestJudgeRun(t *testing.T) {
	now := time.Now()
	running := api.TriggerRun{Status: api.TriggerRunRunning, CreatedAt: now.Add(-10 * time.Minute)}
	justStarted := now.Add(-30 * time.Second)
	cases := []struct {
		name    string
		run     api.TriggerRun
		status  string
		live    bool
		sawBusy bool
		started time.Time
		want    runVerdict
	}{
		{"busy", running, "busy", true, true, justStarted, runContinues},
		{"waiting for the user", running, "waiting", true, true, justStarted, runContinues},
		{"idle after busy", running, "idle", true, true, justStarted, runFinished},
		{"idle before it ever worked", running, "idle", true, false, justStarted, runContinues},
		{"idle long after start", running, "idle", true, false, now.Add(-time.Hour), runFinished},
		{"not yet live", running, "", false, false, justStarted, runContinues},
		{"session ended", running, "", false, true, justStarted, runFinished},
		{"too old", api.TriggerRun{Status: api.TriggerRunRunning, CreatedAt: now.Add(-3 * time.Hour)}, "busy", true, true, justStarted, runTimedOut},
		{"starting", api.TriggerRun{Status: api.TriggerRunStarting, CreatedAt: now.Add(-5 * time.Minute)}, "", false, false, justStarted, runContinues},
		{"lost while starting", api.TriggerRun{Status: api.TriggerRunStarting, CreatedAt: now.Add(-40 * time.Minute)}, "", false, false, justStarted, runLost},
	}
	for _, c := range cases {
		if got := judgeRun(c.run, c.status, c.live, c.sawBusy, c.started, now); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}

func TestCleanupAction(t *testing.T) {
	fork := api.Trigger{Target: api.TriggerTargetFork, SandboxID: "sbgolden"}
	ran := api.TriggerRun{SandboxID: "sbfork"}
	for cleanup, want := range map[string]string{"": "stop", "stop": "stop", "delete": "delete", "keep": ""} {
		fork.Cleanup = cleanup
		if got := cleanupAction(fork, ran); got != want {
			t.Errorf("fork cleanup %q: got %q, want %q", cleanup, got, want)
		}
	}
	fork.Cleanup = "stop"
	if got := cleanupAction(fork, api.TriggerRun{SandboxID: "sbfork", Status: api.TriggerRunFailed}); got != "delete" {
		t.Errorf("a fork that failed before Claude started would be %q, not deleted", got)
	}
	if got := cleanupAction(fork, api.TriggerRun{SandboxID: "sbfork", Status: api.TriggerRunFailed, SessionID: "s1"}); got != "stop" {
		t.Errorf("a fork where Claude ran would be %q, not stopped", got)
	}
	fork.Cleanup = "delete"
	if got := cleanupAction(fork, api.TriggerRun{SandboxID: "sbgolden"}); got != "" {
		t.Errorf("the golden sandbox would be %s", got)
	}
	if got := cleanupAction(fork, api.TriggerRun{}); got != "" {
		t.Errorf("a run without a sandbox would be %s", got)
	}
	target := api.Trigger{Target: api.TriggerTargetSandbox, SandboxID: "sbwork", Cleanup: "delete"}
	if got := cleanupAction(target, api.TriggerRun{SandboxID: "sbwork"}); got != "" {
		t.Errorf("a sandbox target would be %s", got)
	}
}

func TestDeletingATriggerEndsItsActiveRuns(t *testing.T) {
	s, f := newTriggerWorld(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	addSandbox(t, s, alice.ID, "sbgolden", "")
	createTrigger(t, s, token, `{"name":"qa","sandbox":"sbgolden","prompt":"go","cleanup":"delete"}`)
	fired := decode[api.TriggerRun](t, callBody(s, "POST", "/api/v1/triggers/qa/run", token, `{}`))
	s.triggers.wg.Wait()
	run := runOf(t, s, fired.ID)
	if got := callBody(s, "DELETE", "/api/v1/triggers/qa", token, ""); got.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", got.Code)
	}
	if len(f.removed) != 1 || f.removed[0] != run.SandboxID {
		t.Fatalf("the active run's fork was left behind: removed %v", f.removed)
	}
}

func TestUnreportedRunsSayWhy(t *testing.T) {
	if got := unreportedReason(api.TriggerRun{Outcome: api.TriggerOutcomePass}, false); got != "" {
		t.Fatalf("a reported run got %q", got)
	}
	if unreportedReason(api.TriggerRun{Outcome: api.TriggerOutcomeUnknown}, true) == unreportedReason(api.TriggerRun{}, false) {
		t.Fatal("an idle session and a vanished one read the same")
	}
}

func TestDeletingATriggerMidSetupCleansUpTheFork(t *testing.T) {
	s, f := newTriggerWorld(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	addSandbox(t, s, alice.ID, "sbgolden", "")
	createTrigger(t, s, token, `{"name":"qa","sandbox":"sbgolden","prompt":"go","cleanup":"delete"}`)
	f.ready = make(chan struct{})
	fired := decode[api.TriggerRun](t, callBody(s, "POST", "/api/v1/triggers/qa/run", token, `{}`))
	deadline := time.Now().Add(5 * time.Second)
	for runOf(t, s, fired.ID).SandboxID == "" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	fork := runOf(t, s, fired.ID).SandboxID
	if got := callBody(s, "DELETE", "/api/v1/triggers/qa", token, ""); got.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", got.Code)
	}
	close(f.ready)
	s.triggers.wg.Wait()
	if len(f.prompts) != 0 {
		t.Fatal("Claude started in a fork whose trigger was deleted")
	}
	if !slices.Contains(f.removed, fork) {
		t.Fatalf("fork %s left behind; removed %v", fork, f.removed)
	}
}

func TestFailedCleanupIsRetried(t *testing.T) {
	s, f := newTriggerWorld(t)
	f.stopErrs = []error{errors.New("sandbox is creating")}
	tr := api.Trigger{ID: "trg", Target: api.TriggerTargetFork, SandboxID: "sbgolden", Cleanup: api.TriggerCleanupStop}
	s.cleanupRun(t.Context(), tr, api.TriggerRun{ID: "run1", SandboxID: "sbfork"})
	if len(s.triggers.cleanups) != 1 {
		t.Fatalf("a failed stop was not queued: %v", s.triggers.cleanups)
	}
	s.retryCleanups(t.Context())
	if len(s.triggers.cleanups) != 0 || len(f.stopped) != 2 {
		t.Fatalf("retry: pending %v, stopped %v", s.triggers.cleanups, f.stopped)
	}
}

func TestParallelRunsAreCapped(t *testing.T) {
	s, _ := newTriggerWorld(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	addSandbox(t, s, alice.ID, "sbgolden", "")
	tr := createTrigger(t, s, token, `{"name":"qa","sandbox":"sbgolden","prompt":"go","concurrency":"parallel"}`)
	hook := "/hooks/" + hookToken(t, s, tr.URL)
	for i := range triggerParallelLimit {
		if got := callBody(s, "POST", hook, "", `{}`); got.Code != http.StatusAccepted {
			t.Fatalf("run %d: %d %s", i, got.Code, got.Body.String())
		}
	}
	s.triggers.wg.Wait()
	if got := callBody(s, "POST", hook, "", `{}`); got.Code != http.StatusTooManyRequests {
		t.Fatalf("run over the cap: %d %s", got.Code, got.Body.String())
	}
}

func TestHookStatusShowsOnlyTheVerdict(t *testing.T) {
	s, _ := newTriggerWorld(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	addSandbox(t, s, alice.ID, "sbgolden", "")
	tr := createTrigger(t, s, token, `{"name":"qa","sandbox":"sbgolden","prompt":"go"}`)
	hook := "/hooks/" + hookToken(t, s, tr.URL)
	fired := decode[api.TriggerFired](t, callBody(s, "POST", hook, "", `{"sha":"abc"}`))
	s.triggers.wg.Wait()
	public := callBody(s, "GET", hook+"/runs/"+fired.Run, "", "")
	if public.Code != http.StatusOK {
		t.Fatalf("status: %d", public.Code)
	}
	var fields map[string]any
	json.Unmarshal(public.Body.Bytes(), &fields)
	for _, hidden := range []string{"sandboxId", "sandboxName", "sessionId", "triggerId", "triggerName", "event"} {
		if value, ok := fields[hidden]; ok && value != "" {
			t.Errorf("the public status shows %s", hidden)
		}
	}
	if fields["status"] != "running" || fields["sessionUrl"] == nil {
		t.Fatalf("public status %s", public.Body.String())
	}
}

func TestDailyLimitSkipsHooksButNotManualRuns(t *testing.T) {
	s, _ := newTriggerWorld(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	addSandbox(t, s, alice.ID, "sbgolden", "")
	tr := createTrigger(t, s, token, `{"name":"flows","sandbox":"sbgolden","prompt":"go","concurrency":"parallel","maxRunsPerDay":2}`)
	if tr.MaxRunsPerDay != 2 {
		t.Fatalf("maxRunsPerDay = %d", tr.MaxRunsPerDay)
	}
	hook := "/hooks/" + hookToken(t, s, tr.URL)
	for i := range 2 {
		if got := callBody(s, "POST", hook, "", `{}`); got.Code != http.StatusAccepted {
			t.Fatalf("run %d: %d %s", i, got.Code, got.Body.String())
		}
	}
	over := callBody(s, "POST", hook, "", `{}`)
	fired := decode[api.TriggerFired](t, over)
	if over.Code != http.StatusOK || !fired.Skipped {
		t.Fatalf("run over the daily limit: %d %s", over.Code, over.Body.String())
	}
	if reason := runOf(t, s, fired.Run).Error; !strings.Contains(reason, "already ran 2 runs in the last 24 hours") {
		t.Fatalf("skip reason = %q", reason)
	}
	if got := callBody(s, "POST", "/api/v1/triggers/flows/run", token, `{}`); got.Code != http.StatusAccepted {
		t.Fatalf("manual run over the limit: %d %s", got.Code, got.Body.String())
	}
	s.triggers.wg.Wait()
	reason, err := s.dailyLimitReached(t.Context(), tr, time.Now().UTC())
	if err != nil || !strings.Contains(reason, "already ran 3 runs") {
		t.Fatalf("with a manual run counted: %q %v", reason, err)
	}
	if reason, err := s.dailyLimitReached(t.Context(), tr, time.Now().UTC().Add(triggerDailyWindow+time.Minute)); err != nil || reason != "" {
		t.Fatalf("a day later: %q %v", reason, err)
	}
}

func TestMaxRunsPerDayIsValidatedAndEditable(t *testing.T) {
	s, _ := newTriggerWorld(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	addSandbox(t, s, alice.ID, "sbgolden", "")
	for _, limit := range []string{"-1", "101"} {
		res := callBody(s, "POST", "/api/v1/triggers", token, `{"name":"flows","sandbox":"sbgolden","prompt":"go","maxRunsPerDay":`+limit+`}`)
		if res.Code != http.StatusBadRequest {
			t.Fatalf("maxRunsPerDay %s: %d %s", limit, res.Code, res.Body.String())
		}
	}
	tr := createTrigger(t, s, token, `{"name":"flows","sandbox":"sbgolden","prompt":"go"}`)
	if tr.MaxRunsPerDay != 0 {
		t.Fatalf("default maxRunsPerDay = %d", tr.MaxRunsPerDay)
	}
	res := callBody(s, "PATCH", "/api/v1/triggers/flows", token, `{"maxRunsPerDay":5}`)
	if res.Code != http.StatusOK || decode[api.Trigger](t, res).MaxRunsPerDay != 5 {
		t.Fatalf("patch: %d %s", res.Code, res.Body.String())
	}
	got := callBody(s, "GET", "/api/v1/triggers/flows", token, "")
	if decode[api.Trigger](t, got).MaxRunsPerDay != 5 {
		t.Fatalf("stored maxRunsPerDay: %s", got.Body.String())
	}
}
