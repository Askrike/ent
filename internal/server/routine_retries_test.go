package server

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/store"
)

func newRetryServer(t *testing.T, dir string) *Server {
	t.Helper()
	s, err := New(Config{BaseURL: "https://bat.example.com", DataDir: dir, Addr: ":0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func retryRoutine(t *testing.T, s *Server, userID, name string, policy api.Policy) store.RoutineRecord {
	t.Helper()
	rec := store.RoutineRecord{ID: "rt_" + name, UserID: userID, Name: name, Prompt: "flaky", Status: api.RoutineActive, Action: api.ActionStart,
		Place: api.Place{Kind: "sandbox", Sandbox: "sbnone"}, Policy: defaultPolicy(api.ActionStart, &policy), Timezone: "UTC", CreatedBy: "user"}
	hook := store.TriggerRecord{ID: "tg" + name, Kind: api.TriggerWebhook, SecretHash: "hash-" + name, Enabled: true}
	if err := s.store.CreateRoutine(t.Context(), rec, []store.TriggerRecord{hook}); err != nil {
		t.Fatal(err)
	}
	return rec
}

func failAttempt(t *testing.T, s *Server, runID string) store.RunRecord {
	t.Helper()
	ctx := t.Context()
	s.store.SetRunVerdict(ctx, runID, "fail", "it broke")
	s.runAnswered(ctx, runID, "it broke")
	run, err := s.store.Run(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func fireRetry(t *testing.T, s *Server, prev store.RunRecord) store.RunRecord {
	t.Helper()
	ctx := t.Context()
	if _, err := s.runRetryJob(ctx, []byte(`{"run":"`+prev.ID+`"}`)); err != nil {
		t.Fatal(err)
	}
	prev, _ = s.store.Run(ctx, prev.ID)
	if prev.NextRunID == "" {
		t.Fatalf("no next attempt after %s: %+v", prev.ID, prev)
	}
	next, err := s.store.Run(ctx, prev.NextRunID)
	if err != nil {
		t.Fatal(err)
	}
	return next
}

func retryJobAt(t *testing.T, s *Server, runID string) *time.Time {
	t.Helper()
	at, err := s.store.JobRunAt(t.Context(), store.JobRunRetry+":"+runID)
	if err != nil {
		return nil
	}
	return &at
}

func TestRetryFailPassSequence(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	ctx := t.Context()
	rec := retryRoutine(t, s, alice.ID, "flaky", api.Policy{Tries: 3, RetryAfter: "1h", PauseAfter: 1})
	first, err := s.manualRun(ctx, rec, "")
	if err != nil {
		t.Fatal(err)
	}
	if first.Attempt != 1 || first.Tries != 3 {
		t.Fatalf("first attempt %+v", first)
	}
	failed := failAttempt(t, s, first.ID)
	if failed.Status != api.RunFailed || !failed.RetryPending() {
		t.Fatalf("failed attempt %+v", failed)
	}
	if at := retryJobAt(t, s, first.ID); at == nil || at.Sub(*failed.FinishedAt) < 59*time.Minute {
		t.Fatalf("retry job at %v, finished %v", at, failed.FinishedAt)
	}
	if r, _ := s.store.Routine(ctx, rec.ID); r.Status != api.RoutineActive || r.Failures != 0 {
		t.Fatalf("a failure that will be retried counted: %+v", r)
	}
	second := fireRetry(t, s, failed)
	if second.Attempt != 2 || second.Tries != 3 || second.FirstRunID != first.ID || second.PrevRunID != first.ID || second.Status != api.RunStarting || second.Prompt != failed.Prompt {
		t.Fatalf("second attempt %+v", second)
	}
	if again, _ := s.runRetryJob(ctx, []byte(`{"run":"`+first.ID+`"}`)); again != jobDone() {
		t.Fatal("retry job did not finish")
	}
	if runs, _ := s.store.RoutineRuns(ctx, rec.ID, 10); len(runs) != 2 {
		t.Fatalf("a second retry job run started another attempt: %d runs", len(runs))
	}
	s.store.SetRunVerdict(ctx, second.ID, "pass", "fixed")
	s.runAnswered(ctx, second.ID, "fixed")
	passed, _ := s.store.Run(ctx, second.ID)
	if passed.Status != api.RunSucceeded || passed.RetryPending() {
		t.Fatalf("second attempt %+v", passed)
	}
	view := s.runView(ctx, passed)
	if view.Attempt != 2 || view.Tries != 3 || view.FirstRunID != first.ID || view.RetryAt != nil {
		t.Fatalf("view %+v", view)
	}
	firstRec, _ := s.store.Run(ctx, first.ID)
	if prev := s.runView(ctx, firstRec); prev.NextRunID != second.ID || prev.RetryAt != nil {
		t.Fatalf("first attempt %+v", prev)
	}
}

func TestRetriesStopAfterTheLastTry(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	ctx := t.Context()
	rec := retryRoutine(t, s, alice.ID, "broken", api.Policy{Tries: 3, RetryAfter: "5m", PauseAfter: 1})
	first, _ := s.manualRun(ctx, rec, "")
	run := failAttempt(t, s, first.ID)
	for attempt := 2; attempt <= 3; attempt++ {
		if r, _ := s.store.Routine(ctx, rec.ID); r.Status != api.RoutineActive {
			t.Fatalf("paused before the last attempt: %+v", r)
		}
		next := fireRetry(t, s, run)
		if next.Attempt != attempt {
			t.Fatalf("attempt %d: %+v", attempt, next)
		}
		run = failAttempt(t, s, next.ID)
	}
	if run.RetryPending() || retryJobAt(t, s, run.ID) != nil {
		t.Fatalf("the last attempt scheduled another: %+v", run)
	}
	if r, _ := s.store.Routine(ctx, rec.ID); r.Status != api.RoutinePaused || r.Failures != 1 {
		t.Fatalf("after the last attempt: %+v", r)
	}
	if runs, _ := s.store.RoutineRuns(ctx, rec.ID, 10); len(runs) != 3 {
		t.Fatalf("%d runs", len(runs))
	}
}

func TestSkippedCancelledAndExpiredRunsAreNotRetried(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	ctx := t.Context()
	rec := retryRoutine(t, s, alice.ID, "busy", api.Policy{Tries: 3, RetryAfter: "5m"})
	now := time.Now().UTC()
	slot := func(key string) store.Admission {
		return store.Admission{Run: store.RunRecord{ID: newRunID(), RoutineID: rec.ID, TriggerID: "tgbusy", DedupKey: key, Prompt: "p", ScheduledFor: &now}, Now: now}
	}
	going, _, err := s.admit(ctx, slot("a"))
	if err != nil {
		t.Fatal(err)
	}
	skipped, _, _ := s.admit(ctx, slot("b"))
	if skipped.Status != api.RunSkipped || skipped.RetryPending() || retryJobAt(t, s, skipped.ID) != nil {
		t.Fatalf("skipped run %+v", skipped)
	}
	s.finishRun(ctx, going.ID, store.RunExit{Status: api.RunCancelled, Reason: "cancelled by you"})
	expiring, _, _ := s.admit(ctx, slot("c"))
	s.finishRun(ctx, expiring.ID, store.RunExit{Status: api.RunExpired, Reason: "not delivered in time"})
	for _, id := range []string{going.ID, expiring.ID} {
		if run, _ := s.store.Run(ctx, id); run.RetryPending() || retryJobAt(t, s, id) != nil {
			t.Fatalf("%s was retried: %+v", run.Status, run)
		}
	}

	failing, _, _ := s.admit(ctx, slot("d"))
	failed := failAttempt(t, s, failing.ID)
	if !failed.RetryPending() {
		t.Fatalf("failed run not retried: %+v", failed)
	}
	paused := api.RoutinePaused
	if res := callBody(s, "PATCH", "/api/v1/routines/busy", userToken(t, s, alice), `{"status":"`+string(paused)+`"}`); res.Code != http.StatusOK {
		t.Fatalf("pause: %d %s", res.Code, res.Body.String())
	}
	next := fireRetry(t, s, failed)
	if next.Status != api.RunSkipped || next.Attempt != 2 || next.RetryPending() {
		t.Fatalf("retry of a paused routine %+v", next)
	}
}

func TestStopEverythingDropsPendingRetries(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	ctx := t.Context()
	rec := retryRoutine(t, s, alice.ID, "halt", api.Policy{Tries: 2, RetryAfter: "5m"})
	first, _ := s.manualRun(ctx, rec, "")
	failAttempt(t, s, first.ID)
	if res := callBody(s, "POST", "/api/v1/automation/stop", userToken(t, s, alice), ""); res.Code != http.StatusOK {
		t.Fatalf("stop: %d", res.Code)
	}
	run, _ := s.store.Run(ctx, first.ID)
	if run.RetryPending() || retryJobAt(t, s, first.ID) != nil {
		t.Fatalf("retry survived Stop everything: %+v", run)
	}
}

func TestTimeoutFailsTheRunAndRetries(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	ctx := t.Context()
	rec := retryRoutine(t, s, alice.ID, "slow", api.Policy{Tries: 2, RetryAfter: "5m", Timeout: "1h"})
	first, _ := s.manualRun(ctx, rec, "")
	s.runTimeoutJob(ctx, []byte(`{"run":"`+first.ID+`"}`))
	run, _ := s.store.Run(ctx, first.ID)
	if run.Status != api.RunFailed || run.Reason != "timed out after 1h" || !run.RetryPending() {
		t.Fatalf("timed-out run %+v", run)
	}
}

func TestRetrySurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	s1 := newRetryServer(t, dir)
	alice := addUser(t, s1, "alice", false)
	ctx := context.Background()
	rec := retryRoutine(t, s1, alice.ID, "restart", api.Policy{Tries: 2, RetryAfter: "1m"})
	first, _ := s1.manualRun(ctx, rec, "")
	failAttempt(t, s1, first.ID)
	s1.store.DeleteJob(ctx, store.JobRunStart+":"+first.ID)
	s1.Close()

	s2 := newRetryServer(t, dir)
	if n := s2.jobs.tick(ctx); n != 0 {
		t.Fatalf("the retry ran before its time: %d jobs", n)
	}
	s2.jobs.now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	if n := s2.jobs.tick(ctx); n != 1 {
		t.Fatalf("claimed %d jobs after the restart", n)
	}
	s2.jobs.wg.Wait()
	prev, _ := s2.store.Run(ctx, first.ID)
	if prev.NextRunID == "" {
		t.Fatalf("no retry after the restart: %+v", prev)
	}
	next, _ := s2.store.Run(ctx, prev.NextRunID)
	if next.Attempt != 2 || next.Status != api.RunStarting {
		t.Fatalf("retry after the restart %+v", next)
	}
}

func TestRetryPolicyValidationAndEdit(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	addSizedSandbox(t, s, alice.ID, "sbwork", "node", api.SandboxStopped)
	for _, body := range []string{
		`{"name":"x","prompt":"x","action":"start","place":{"kind":"sandbox","sandbox":"sbwork"},"policy":{"tries":11}}`,
		`{"name":"x","prompt":"x","action":"start","place":{"kind":"sandbox","sandbox":"sbwork"},"policy":{"tries":2,"retryAfter":"10s"}}`,
		`{"name":"x","prompt":"x","action":"start","place":{"kind":"sandbox","sandbox":"sbwork"},"policy":{"tries":2,"retryAfter":"soon"}}`,
	} {
		if res := callBody(s, "POST", "/api/v1/routines", token, body); res.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", body, res.Code)
		}
	}
	created := decode[api.Routine](t, callBody(s, "POST", "/api/v1/routines", token, `{"name":"nightly","prompt":"x","action":"start","place":{"kind":"sandbox","sandbox":"sbwork"},"policy":{"pauseAfterFailures":5}}`))
	if created.Policy.Tries != 1 || created.Policy.RetryAfter != "10m" || created.Policy.PauseAfter != 5 {
		t.Fatalf("defaults %+v", created.Policy)
	}
	edited := decode[api.Routine](t, callBody(s, "PATCH", "/api/v1/routines/nightly", token, `{"policy":{"tries":3,"retryAfter":"1h"}}`))
	if edited.Policy.Tries != 3 || edited.Policy.RetryAfter != "1h" || edited.Policy.PauseAfter != 5 || edited.Policy.Overlap != "skip" {
		t.Fatalf("edited %+v", edited.Policy)
	}
}

func TestOneShotRoutineStaysActiveUntilItsLastAttempt(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	ctx := t.Context()
	at := time.Now().UTC().Add(-time.Minute)
	rec := store.RoutineRecord{ID: "rt_once", UserID: alice.ID, Name: "once", Prompt: "flaky", Status: api.RoutineActive, Action: api.ActionStart,
		Place: api.Place{Kind: "sandbox", Sandbox: "sbnone"}, Policy: defaultPolicy(api.ActionStart, &api.Policy{Tries: 2, RetryAfter: "5m"}), Timezone: "UTC", CreatedBy: "user"}
	if err := s.store.CreateRoutine(ctx, rec, []store.TriggerRecord{{ID: "tgonce", Kind: api.TriggerOnce, Spec: store.TriggerSpec{At: &at}, NextFireAt: &at, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	s.clockTick(ctx, time.Now().UTC())
	runs, _ := s.store.RoutineRuns(ctx, rec.ID, 5)
	if len(runs) != 1 {
		t.Fatalf("%d runs", len(runs))
	}
	failed := failAttempt(t, s, runs[0].ID)
	if r, _ := s.store.Routine(ctx, rec.ID); r.Status != api.RoutineActive {
		t.Fatalf("one-shot ended with a retry pending: %s", r.Status)
	}
	next := fireRetry(t, s, failed)
	if next.Status != api.RunStarting {
		t.Fatalf("retry of a one-shot %+v", next)
	}
	failAttempt(t, s, next.ID)
	if r, _ := s.store.Routine(ctx, rec.ID); r.Status != api.RoutineDone {
		t.Fatalf("one-shot after its last attempt: %s", r.Status)
	}
}

func TestPassedRoutineRunLeavesItsSessionRead(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	ctx := t.Context()
	rec := retryRoutine(t, s, alice.ID, "quiet", api.Policy{})
	run, err := s.manualRun(ctx, rec, "")
	if err != nil {
		t.Fatal(err)
	}
	key := store.SessionKey{SandboxID: "sbquiet", SessionID: "11111111-2222-4333-8444-555555555555"}
	for _, origin := range []string{"dashboard", "routine"} {
		sess := store.SessionRecord{ID: "ses" + origin, ClaudeID: key.SessionID, UserID: alice.ID, SandboxID: key.SandboxID, Origin: origin}
		s.store.SetRunVerdict(ctx, run.ID, "pass", "fine")
		s.runAnswered(ctx, run.ID, "fine")
		s.quietPassedRun(ctx, sess, run.ID)
		reads, _ := s.store.SessionReads(ctx, alice.ID)
		if _, read := reads[key]; read != (origin == "routine") {
			t.Fatalf("origin %s: read %v", origin, read)
		}
	}
}

func TestFailedRunIsPushedOnceNotAlsoAsFinished(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	ctx := t.Context()
	addSizedSandbox(t, s, alice.ID, "sbloud", "node", api.SandboxRunning)
	rec := retryRoutine(t, s, alice.ID, "loud", api.Policy{})
	run, err := s.manualRun(ctx, rec, "")
	if err != nil {
		t.Fatal(err)
	}
	claudeID := "11111111-2222-4333-8444-666666666666"
	sess, err := s.store.EnsureSession(ctx, store.SessionRecord{ID: "sesloud", ClaudeID: claudeID, UserID: alice.ID, SandboxID: "sbloud", Origin: "routine"})
	if err != nil {
		t.Fatal(err)
	}
	msgID, err := s.store.InsertMessageForRun(ctx, run.ID, store.MessageRecord{Message: api.Message{ID: "msgloud", SessionKey: sess.ID, ClaudeID: claudeID, RunID: run.ID, Kind: api.KindRoutine, Text: "go", Mode: api.DeliverQueue, Status: api.MessageDelivered}})
	if err != nil {
		t.Fatal(err)
	}
	s.store.SetSessionTurn(ctx, sess.ID, "p1", string(api.KindRoutine), msgID, "go")
	if s.runPushCovers(ctx, "sbloud", claudeID) {
		t.Fatal("a running run already counted as pushed")
	}
	failAttempt(t, s, run.ID)
	if !s.runPushCovers(ctx, "sbloud", claudeID) {
		t.Fatal("a failed run is pushed twice")
	}
}

func TestFailurePushSaysTheRoutineIsNowPaused(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	ctx := t.Context()
	rec := retryRoutine(t, s, alice.ID, "flaky", api.Policy{PauseAfter: 2})
	var last store.RunRecord
	for i := range 2 {
		run, err := s.manualRun(ctx, rec, "")
		if err != nil {
			t.Fatal(err)
		}
		last = failAttempt(t, s, run.ID)
		if note := s.pausedNote(ctx, last); (i == 1) != (note != "") {
			t.Fatalf("failure %d: note %q", i+1, note)
		}
	}
	if note := s.pausedNote(ctx, last); note != "Paused after 2 failed runs in a row. " {
		t.Fatalf("note %q", note)
	}
}
