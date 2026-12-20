package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

func metaPost(t *testing.T, s *Server, sandboxID, path string, req any) (int, string) {
	t.Helper()
	body, _ := json.Marshal(req)
	r := httptest.NewRequest("POST", path, strings.NewReader(string(body)))
	r.Header.Set("Authorization", "Bearer nodetoken")
	r.Header.Set(api.HeaderSandbox, sandboxID)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func metaSchedule(t *testing.T, s *Server, sandboxID string) (int, string) {
	t.Helper()
	return metaPost(t, s, sandboxID, "/api/v1/meta/routines/schedule", api.ScheduleRequest{Caller: api.ToolCaller{ClaudeID: confirmClaudeID}, Prompt: "Check whether the deploy finished.", At: "in 2h"})
}

func metaReport(t *testing.T, s *Server, sandboxID, outcome, summary string) string {
	t.Helper()
	code, body := metaPost(t, s, sandboxID, "/api/v1/meta/runs/report", api.RunReport{ClaudeID: confirmClaudeID, Outcome: outcome, Summary: summary})
	if code != http.StatusOK {
		t.Fatalf("report_run: %d %s", code, body)
	}
	return body
}

func reminderTurn(t *testing.T, s *Server, sess store.SessionRecord) {
	t.Helper()
	ctx := t.Context()
	at := time.Now().Add(-time.Minute)
	rec := store.RoutineRecord{ID: "rt_remind", UserID: sess.UserID, Name: "remind", Prompt: "check", Status: api.RoutineActive, Action: api.ActionMessage, SessionID: sess.ID, Timezone: "UTC", CreatedBy: "claude"}
	if err := s.store.CreateRoutine(ctx, rec, []store.TriggerRecord{{ID: "tgremind", Kind: api.TriggerOnce, Spec: store.TriggerSpec{At: &at}, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	run, err := s.manualRun(ctx, rec, "")
	if err != nil {
		t.Fatal(err)
	}
	msgID, err := s.store.InsertMessageForRun(ctx, run.ID, store.MessageRecord{Message: api.Message{ID: "msgremind", SessionKey: sess.ID, ClaudeID: sess.ClaudeID, RunID: run.ID, Kind: api.KindRoutine, Text: "check", Mode: api.DeliverQueue, Status: api.MessageDelivered}})
	if err != nil {
		t.Fatal(err)
	}
	s.store.SetSessionTurn(ctx, sess.ID, "p1", string(api.KindRoutine), msgID, "")
}

func TestScheduleIsAllowedInARoutineRunButNotFromAReminder(t *testing.T) {
	s, rec, sess, _ := confirmSetup(t)
	s.store.SetSessionTurn(t.Context(), sess.ID, "p1", string(api.KindRoutine), "", "")
	if code, body := metaSchedule(t, s, rec.ID); code != http.StatusCreated {
		t.Fatalf("routine run: %d %s", code, body)
	}
	if code, _ := metaSuggest(t, s, rec.ID, checkCI(false)); code != http.StatusForbidden {
		t.Fatalf("create_routine in a routine run: %d", code)
	}
	s.store.SetSessionTurn(t.Context(), sess.ID, "p2", string(api.KindAPI), "", "")
	if code, body := metaSchedule(t, s, rec.ID); code != http.StatusForbidden || !strings.Contains(body, "an API call") {
		t.Fatalf("API turn: %d %s", code, body)
	}
	reminderTurn(t, s, sess)
	if code, body := metaSchedule(t, s, rec.ID); code != http.StatusForbidden || !strings.Contains(body, "a reminder") {
		t.Fatalf("reminder turn: %d %s", code, body)
	}
}

func TestRoutineRunSchedulesAreCappedPerSession(t *testing.T) {
	s, rec, sess, _ := confirmSetup(t)
	s.store.SetSessionTurn(t.Context(), sess.ID, "p1", string(api.KindRoutine), "", "")
	for i := range routineTurnSchedules {
		if code, body := metaSchedule(t, s, rec.ID); code != http.StatusCreated {
			t.Fatalf("schedule %d: %d %s", i+1, code, body)
		}
	}
	code, body := metaSchedule(t, s, rec.ID)
	if code != http.StatusTooManyRequests || !strings.Contains(body, "cancel_routine") {
		t.Fatalf("over the cap: %d %s", code, body)
	}
	s.store.SetSessionTurn(t.Context(), sess.ID, "p2", "terminal", "", "remind me later")
	if code, body := metaSchedule(t, s, rec.ID); code != http.StatusCreated {
		t.Fatalf("the user's own turn is not capped per session: %d %s", code, body)
	}
}

func TestScheduleIsRefusedInARunWhoseSandboxIsDeleted(t *testing.T) {
	s, rec, sess, _ := confirmSetup(t)
	ctx := t.Context()
	routine := store.RoutineRecord{ID: "rt_forky", UserID: sess.UserID, Name: "forky", Prompt: "go", Status: api.RoutineActive, Action: api.ActionStart,
		Place: api.Place{Kind: "fork", Sandbox: rec.ID, Cleanup: "delete"}, Policy: defaultPolicy(api.ActionStart, nil), Timezone: "UTC", CreatedBy: "user"}
	if err := s.store.CreateRoutine(ctx, routine, nil); err != nil {
		t.Fatal(err)
	}
	run := startedRun(t, s, routine, sess)
	run.CreatedSandbox, run.SandboxID = true, rec.ID
	s.store.UpdateRun(ctx, run)
	if code, body := metaSchedule(t, s, rec.ID); code != http.StatusForbidden || !strings.Contains(body, "deleted after the run") {
		t.Fatalf("%d %s", code, body)
	}
}

func startedRun(t *testing.T, s *Server, rec store.RoutineRecord, sess store.SessionRecord) store.RunRecord {
	t.Helper()
	ctx := t.Context()
	view, err := s.manualRun(ctx, rec, "")
	if err != nil {
		t.Fatal(err)
	}
	msgID, err := s.store.InsertMessageForRun(ctx, view.ID, store.MessageRecord{Message: api.Message{ID: "msg" + view.ID, SessionKey: sess.ID, ClaudeID: sess.ClaudeID, RunID: view.ID, Kind: api.KindRoutine, Text: "go", Mode: api.DeliverQueue, Status: api.MessageDelivered}})
	if err != nil {
		t.Fatal(err)
	}
	s.store.SetSessionTurn(ctx, sess.ID, "p-"+view.ID, string(api.KindRoutine), msgID, "")
	run, err := s.store.Run(ctx, view.ID)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func consultRoutine(t *testing.T, s *Server, userID, sandboxID string, consult bool) store.RoutineRecord {
	t.Helper()
	rec := store.RoutineRecord{ID: "rt_ask", UserID: userID, Name: "ask", Prompt: "merge the PR", Status: api.RoutineActive, Action: api.ActionStart, Consult: consult,
		Place: api.Place{Kind: "sandbox", Sandbox: sandboxID}, Policy: defaultPolicy(api.ActionStart, nil), Timezone: "UTC", CreatedBy: "user"}
	if err := s.store.CreateRoutine(t.Context(), rec, nil); err != nil {
		t.Fatal(err)
	}
	return rec
}

func userAnswers(t *testing.T, s *Server, sess store.SessionRecord, text string) store.SessionRecord {
	t.Helper()
	s.store.SetSessionTurn(t.Context(), sess.ID, "p-answer", "terminal", "", text)
	return currentSession(t, s, sess)
}

func currentSession(t *testing.T, s *Server, sess store.SessionRecord) store.SessionRecord {
	t.Helper()
	saved, err := s.store.Session(t.Context(), sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func TestConsultRunVerdictCanBeReplacedAfterTheUserAnswers(t *testing.T) {
	s, rec, sess, _ := confirmSetup(t)
	ctx := t.Context()
	routine := consultRoutine(t, s, sess.UserID, rec.ID, true)
	run := startedRun(t, s, routine, sess)
	metaReport(t, s, rec.ID, "fail", "Waiting for you to say whether to merge.")
	s.onTurnStopped(ctx, currentSession(t, s, sess), api.HookEvent{PromptID: "p-" + run.ID, LastAssistantMessage: "Shall I merge?"})
	first, _ := s.store.Run(ctx, run.ID)
	if first.Status != api.RunFailed {
		t.Fatalf("first turn: %s", first.Status)
	}
	if body := metaReport(t, s, rec.ID, "pass", "too early"); !strings.Contains(body, "nothing to report") {
		t.Fatalf("a report before the user answered: %s", body)
	}
	answered := userAnswers(t, s, sess, "yes, merge it")
	if body := metaReport(t, s, rec.ID, "pass", "Merged the PR."); !strings.Contains(body, "replacing the verdict") {
		t.Fatalf("report after the answer: %s", body)
	}
	revised, _ := s.store.Run(ctx, run.ID)
	if revised.Status != api.RunSucceeded || revised.Outcome != "pass" || revised.Summary != "Merged the PR." || revised.Reason != "" || revised.AgentFailure {
		t.Fatalf("revised %+v", revised)
	}
	if saved, _ := s.store.Routine(ctx, routine.ID); saved.Failures != 0 {
		t.Fatalf("failures %d", saved.Failures)
	}
	s.onTurnStopped(ctx, answered, api.HookEvent{PromptID: "p-answer", LastAssistantMessage: "Merged."})
	if body := metaReport(t, s, rec.ID, "fail", "later"); !strings.Contains(body, "nothing to report") {
		t.Fatalf("report after the answer turn ended: %s", body)
	}
	if final, _ := s.store.Run(ctx, run.ID); final.Outcome != "pass" {
		t.Fatalf("final %+v", final)
	}
}

func TestConsultAnswerWindowExpiresAndUnattendedRunsStayClosed(t *testing.T) {
	s, rec, sess, _ := confirmSetup(t)
	ctx := t.Context()
	routine := consultRoutine(t, s, sess.UserID, rec.ID, false)
	run := startedRun(t, s, routine, sess)
	s.onTurnStopped(ctx, currentSession(t, s, sess), api.HookEvent{PromptID: "p-" + run.ID, LastAssistantMessage: "done"})
	userAnswers(t, s, sess, "thanks")
	if body := metaReport(t, s, rec.ID, "fail", "x"); !strings.Contains(body, "nothing to report") {
		t.Fatalf("unattended run reopened: %s", body)
	}
	s.store.OpenAnswerWindow(ctx, run.ID, time.Now().Add(-time.Minute))
	if body := metaReport(t, s, rec.ID, "fail", "x"); !strings.Contains(body, "nothing to report") {
		t.Fatalf("expired window: %s", body)
	}
}

func TestRunNowOnAWebhookRoutineReplaysTheLastPayload(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	addSizedSandbox(t, s, alice.ID, "sbwork", "node", api.SandboxStopped)
	r := decode[api.Routine](t, callBody(s, "POST", "/api/v1/routines", token, `{"name":"hook","prompt":"look at {{ref}}","action":"start","place":{"kind":"sandbox","sandbox":"sbwork"},"policy":{"overlap":"parallel"},"triggers":[{"kind":"webhook"}]}`))
	byHand := decode[api.Run](t, callBody(s, "POST", "/api/v1/routines/"+r.ID+"/run", token, ""))
	if strings.Contains(byHand.Prompt, "{{") || !strings.Contains(byHand.Prompt, "look at") || !strings.Contains(byHand.Prompt, "has not been called yet") || byHand.Event != "" {
		t.Fatalf("never called: prompt %q event %q", byHand.Prompt, byHand.Event)
	}
	path := strings.TrimPrefix(r.Triggers[0].URL, s.cfg.BaseURL)
	req := httptest.NewRequest("POST", path, strings.NewReader(`{"ref":"main"}`))
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusAccepted {
		t.Fatalf("webhook %d", w.Code)
	}
	replay := decode[api.Run](t, callBody(s, "POST", "/api/v1/routines/"+r.ID+"/run", token, ""))
	if !strings.Contains(replay.Prompt, "look at main") || !strings.Contains(replay.Prompt, "replays the last payload") || replay.Event != `{"ref":"main"}` || !replay.Manual {
		t.Fatalf("replay: prompt %q event %q", replay.Prompt, replay.Event)
	}
	again := decode[api.Run](t, callBody(s, "POST", "/api/v1/runs/"+replay.ID+"/retry", token, ""))
	if !strings.Contains(again.Prompt, "look at main") {
		t.Fatalf("retry: prompt %q", again.Prompt)
	}
}

func TestReportedSummaryOutlivesTheFinalReply(t *testing.T) {
	for _, outcome := range []string{"pass", "fail", ""} {
		s, rec, sess, _ := confirmSetup(t)
		ctx := t.Context()
		run := startedRun(t, s, consultRoutine(t, s, sess.UserID, rec.ID, false), sess)
		if outcome != "" {
			metaReport(t, s, rec.ID, outcome, "Checked the deploy.")
		}
		s.onTurnStopped(ctx, currentSession(t, s, sess), api.HookEvent{PromptID: "p-" + run.ID, LastAssistantMessage: "Done. I recorded the run as " + outcome + "."})
		saved, _ := s.store.Run(ctx, run.ID)
		want := "Checked the deploy."
		if outcome == "" {
			want = "Done. I recorded the run as ."
		}
		if saved.Summary != want || !saved.Final() {
			t.Fatalf("%q: status %s summary %q", outcome, saved.Status, saved.Summary)
		}
	}
}

func TestConsultRunThatAsksStaysUnread(t *testing.T) {
	for _, consult := range []bool{true, false} {
		s, rec, sess, _ := confirmSetup(t)
		ctx := t.Context()
		run := startedRun(t, s, consultRoutine(t, s, sess.UserID, rec.ID, consult), sess)
		sess.Origin = "routine"
		s.runAnswered(ctx, run.ID, "Shall I merge?")
		s.quietPassedRun(ctx, sess, run.ID)
		reads, _ := s.store.SessionReads(ctx, sess.UserID)
		if _, read := reads[store.SessionKey{SandboxID: sess.SandboxID, SessionID: sess.ClaudeID}]; read == consult {
			t.Fatalf("consult %v: read %v", consult, read)
		}
	}
}

func TestARunStopsSayingWaitingForYouOnceItsPromptIsSubmitted(t *testing.T) {
	s, rec, sess, _ := confirmSetup(t)
	ctx := t.Context()
	reminderTurn(t, s, sess)
	runs, err := s.store.SessionOpenRuns(ctx, sess.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("open runs %v %v", runs, err)
	}
	s.store.SetRunDetail(ctx, runs[0].ID, runWaitingForYou)
	s.handleHookEvent(ctx, rec, api.HookEvent{Event: "UserPromptSubmit", SessionID: sess.ClaudeID, PromptID: "p2", Prompt: "go on"})
	run, err := s.store.Run(ctx, runs[0].ID)
	if err != nil || run.StateDetail != "" {
		t.Fatalf("detail %q %v", run.StateDetail, err)
	}
}
