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

func TestRoutineCRUDAndValidation(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	addSizedSandbox(t, s, alice.ID, "sbwork", "node", api.SandboxStopped)

	for body, want := range map[string]int{
		`{"prompt":"x","action":"start","place":{"kind":"sandbox","sandbox":"sbwork"},"triggers":[{"kind":"cron","cron":"* * * * *"}]}`:          http.StatusBadRequest,
		`{"prompt":"x","action":"start","place":{"kind":"sandbox","sandbox":"nope"},"triggers":[{"kind":"cron","cron":"0 9 * * *"}]}`:            http.StatusBadRequest,
		`{"prompt":"x","action":"start","place":{"kind":"sandbox","sandbox":"sbwork"},"triggers":[{"kind":"cron","cron":"0 9 31 2 *"}]}`:         http.StatusBadRequest,
		`{"prompt":"","action":"start","place":{"kind":"sandbox","sandbox":"sbwork"}}`:                                                           http.StatusBadRequest,
		`{"prompt":"x","action":"start","place":{"kind":"sandbox","sandbox":"sbwork"},"triggers":[{"kind":"once","at":"2001-01-01T00:00:00Z"}]}`: http.StatusBadRequest,
	} {
		if got := callBody(s, "POST", "/api/v1/routines", token, body); got.Code != want {
			t.Errorf("%s: %d %s", body, got.Code, got.Body.String())
		}
	}
	res := callBody(s, "POST", "/api/v1/routines", token, `{"name":"nightly","prompt":"check CI","action":"start","place":{"kind":"sandbox","sandbox":"sbwork"},"timezone":"Europe/Stockholm","triggers":[{"kind":"cron","cron":"0 9 * * 1-5"},{"kind":"webhook"}]}`)
	if res.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", res.Code, res.Body.String())
	}
	r := decode[api.Routine](t, res)
	if !strings.HasPrefix(r.ID, "rt_") || r.Status != api.RoutineActive || r.NextFireAt == nil || len(r.Triggers) != 2 || r.Triggers[1].URL == "" || r.Policy.Overlap != "skip" {
		t.Fatalf("routine %+v", r)
	}
	if r.Describe != "Every weekday at 09:00 CET and when its link is called" {
		t.Fatalf("describe %q", r.Describe)
	}
	if dup := callBody(s, "POST", "/api/v1/routines", token, `{"name":"nightly","prompt":"x","action":"start","place":{"kind":"sandbox","sandbox":"sbwork"}}`); dup.Code != http.StatusConflict {
		t.Fatalf("duplicate name: %d", dup.Code)
	}
	bob := addUser(t, s, "bob", false)
	if got := callBody(s, "GET", "/api/v1/routines/nightly", userToken(t, s, bob), ""); got.Code != http.StatusNotFound {
		t.Fatalf("another user sees the routine: %d", got.Code)
	}
	paused := decode[api.Routine](t, callBody(s, "PATCH", "/api/v1/routines/nightly", token, `{"status":"paused"}`))
	if paused.Status != api.RoutinePaused || paused.NextFireAt != nil || paused.Triggers[1].URL != "" {
		t.Fatalf("paused %+v", paused)
	}

	hookURL := r.Triggers[1].URL
	path := strings.TrimPrefix(hookURL, s.cfg.BaseURL)
	skipped := decode[api.HookWebhookResponse](t, callBody(s, "POST", path, "", `{"ref":"main"}`))
	if len(skipped.Runs) != 1 || skipped.Runs[0].Status != api.RunSkipped || !strings.Contains(skipped.Runs[0].Reason, "paused") {
		t.Fatalf("webhook on a paused routine: %+v", skipped)
	}
	if got := callBody(s, "GET", path, "", ""); got.Code != http.StatusMethodNotAllowed || !strings.Contains(got.Body.String(), `routine "Nightly"`) || !strings.Contains(got.Body.String(), "curl -X POST '"+hookURL+"'") {
		t.Fatalf("opened in a browser: %d %s", got.Code, got.Body.String())
	}
	if got := callBody(s, "GET", "/hooks/r/whr_nope", "", ""); got.Code != http.StatusNotFound {
		t.Fatalf("unknown webhook opened: %d", got.Code)
	}
	if got := callBody(s, "POST", "/hooks/r/whr_nope", "", "{}"); got.Code != http.StatusNotFound {
		t.Fatalf("unknown webhook: %d", got.Code)
	}
	if got := callBody(s, "POST", "/hooks/oldtoken", "", "{}"); got.Code != http.StatusGone {
		t.Fatalf("retired trigger URL: %d", got.Code)
	}
	if got := callBody(s, "DELETE", "/api/v1/routines/nightly", token, ""); got.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", got.Code)
	}
}

func TestWebhookIdempotency(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	addSizedSandbox(t, s, alice.ID, "sbwork", "node", api.SandboxStopped)
	r := decode[api.Routine](t, callBody(s, "POST", "/api/v1/routines", token, `{"name":"hook","prompt":"look at {{ref}}","action":"start","place":{"kind":"sandbox","sandbox":"sbwork"},"policy":{"overlap":"parallel"},"triggers":[{"kind":"webhook"}]}`))
	path := strings.TrimPrefix(r.Triggers[0].URL, s.cfg.BaseURL)
	send := func(body, key string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("Idempotency-Key", key)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	first := send(`{"ref":"main"}`, "k1")
	again := send(`{"ref":"main"}`, "k1")
	if first.Code != http.StatusAccepted || again.Code != http.StatusOK {
		t.Fatalf("codes %d %d", first.Code, again.Code)
	}
	a, b := decode[api.HookWebhookResponse](t, first), decode[api.HookWebhookResponse](t, again)
	if a.Runs[0].ID != b.Runs[0].ID {
		t.Fatal("the same key started two runs")
	}
	if a.Runs[0].Prompt != "" || a.Runs[0].Event != "" || a.Runs[0].RoutineName != "" || a.Runs[0].URL == "" {
		t.Fatalf("the caller of a webhook saw more than the run's id and status: %+v", a.Runs[0])
	}
	if stored, err := s.store.Run(t.Context(), a.Runs[0].ID); err != nil || !strings.Contains(stored.Prompt, "look at main") {
		t.Fatalf("prompt %q %v", stored.Prompt, err)
	}
	if got := send(`{"ref":"dev"}`, "k1"); got.Code != http.StatusUnprocessableEntity {
		t.Fatalf("reused key with another body: %d", got.Code)
	}
}

func TestClockFiresDueCronSlotsOnceAndRecordsMissedRuns(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Minute)
	due := now.Add(-3 * time.Hour)
	rec := store.RoutineRecord{ID: "rt_clock", UserID: alice.ID, Name: "clock", Prompt: "tick", Status: api.RoutineActive, Action: api.ActionStart,
		Place: api.Place{Kind: "sandbox", Sandbox: "sbnone"}, Policy: defaultPolicy(api.ActionStart, nil), Timezone: "UTC", CreatedBy: "user"}
	trig := store.TriggerRecord{ID: "tgclock", Kind: api.TriggerInterval, Spec: store.TriggerSpec{Every: "1h"}, NextFireAt: &due, Enabled: true}
	if err := s.store.CreateRoutine(ctx, rec, []store.TriggerRecord{trig}); err != nil {
		t.Fatal(err)
	}
	s.clockTick(ctx, now)
	s.clockTick(ctx, now)
	runs, _ := s.store.RoutineRuns(ctx, rec.ID, 10)
	var started, missed int
	for _, r := range runs {
		switch r.Status {
		case api.RunMissed:
			missed++
		case api.RunStarting:
			started++
		}
	}
	if started != 1 || missed != 1 {
		t.Fatalf("started %d missed %d: %+v", started, missed, runs)
	}
	next, _ := s.store.Trigger(ctx, "tgclock")
	if next.NextFireAt == nil || !next.NextFireAt.After(now) {
		t.Fatalf("next %v", next.NextFireAt)
	}
}

func TestChannelEventsCarryTheSender(t *testing.T) {
	text := "<channel source=\"plugin:ent:ent\" msg_id=\"msg1\" kind=\"person\" sender=\"alice\">\nhello\n</channel>"
	body, from, ok := channelMessage(text)
	if !ok || body != "hello" || from.Sender != "alice" || from.MessageID != "msg1" {
		t.Fatalf("%q %+v %v", body, from, ok)
	}
}

func TestSlugNamesEndOnAWord(t *testing.T) {
	if got := slugName("Scheduled reminder: the user asked for PELICAN"); got != "scheduled-reminder-the-user" {
		t.Fatalf("got %q", got)
	}
	if got := slugName("!!!"); got != "routine" {
		t.Fatalf("got %q", got)
	}
}

func TestDeletingASandboxPausesItsRoutines(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	ctx := t.Context()
	doomed := addSandbox(t, s, alice.ID, "sbdoomed", "")
	addSandbox(t, s, alice.ID, "sbkept", "")
	routine := func(id, sandbox string) store.RoutineRecord {
		return store.RoutineRecord{ID: id, UserID: alice.ID, Name: id, Prompt: "tick", Status: api.RoutineActive, Action: api.ActionStart,
			Place: api.Place{Kind: "sandbox", Sandbox: sandbox}, Policy: defaultPolicy(api.ActionStart, nil), Timezone: "UTC", CreatedBy: "user"}
	}
	sess, err := s.store.EnsureSession(ctx, store.SessionRecord{ID: "sesdoomed", ClaudeID: "11111111-2222-4333-8444-777777777777", UserID: alice.ID, SandboxID: "sbdoomed"})
	if err != nil {
		t.Fatal(err)
	}
	nudge := store.RoutineRecord{ID: "rt_nudge", UserID: alice.ID, Name: "rt_nudge", Prompt: "tick", Status: api.RoutineActive, Action: api.ActionMessage, SessionID: sess.ID,
		Policy: defaultPolicy(api.ActionMessage, nil), Timezone: "UTC", CreatedBy: "user"}
	for _, rec := range []store.RoutineRecord{routine("rt_doomed", "sbdoomed"), routine("rt_kept", "sbkept"), nudge} {
		if err := s.store.CreateRoutine(ctx, rec, nil); err != nil {
			t.Fatal(err)
		}
	}
	if !s.removeSandbox(ctx, doomed, true) {
		t.Fatal("sandbox on an unknown node was not removed at once")
	}
	paused, _ := s.store.Routine(ctx, "rt_doomed")
	if paused.Status != api.RoutinePaused || !strings.Contains(paused.StatusReason, "nsbdoomed was deleted") {
		t.Fatalf("routine of the deleted sandbox: %s %q", paused.Status, paused.StatusReason)
	}
	if messaging, _ := s.store.Routine(ctx, "rt_nudge"); messaging.Status != api.RoutinePaused || !strings.Contains(messaging.StatusReason, "Choose another session") {
		t.Fatalf("routine messaging a session there: %s %q", messaging.Status, messaging.StatusReason)
	}
	if kept, _ := s.store.Routine(ctx, "rt_kept"); kept.Status != api.RoutineActive {
		t.Fatalf("routine of another sandbox: %s", kept.Status)
	}
}

func TestEditingAFinishedOnceRoutineKeepsItsPastTime(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	addSizedSandbox(t, s, alice.ID, "sbwork", "node", api.SandboxStopped)
	ctx := t.Context()
	past := time.Now().Add(-2 * time.Hour).UTC().Truncate(time.Second)
	rec := store.RoutineRecord{ID: "rt_done", UserID: alice.ID, Name: "done", Prompt: "ok", Status: api.RoutineDone, Action: api.ActionStart,
		Place: api.Place{Kind: "sandbox", Sandbox: "sbwork"}, Policy: defaultPolicy(api.ActionStart, nil), Timezone: "UTC", CreatedBy: "user"}
	fired := past
	once := store.TriggerRecord{ID: "tgdone", Kind: api.TriggerOnce, Spec: store.TriggerSpec{At: &past}, Enabled: false, LastFireAt: &fired}
	if err := s.store.CreateRoutine(ctx, rec, []store.TriggerRecord{once}); err != nil {
		t.Fatal(err)
	}
	body := `{"prompt":"ok again","triggers":[{"kind":"once","at":"` + past.Format(time.RFC3339) + `"}]}`
	res := callBody(s, "PATCH", "/api/v1/routines/done", token, body)
	if res.Code != http.StatusOK {
		t.Fatalf("edit: %d %s", res.Code, res.Body.String())
	}
	r := decode[api.Routine](t, res)
	if r.Prompt != "ok again" || r.Status != api.RoutineDone || r.NextFireAt != nil || len(r.Triggers) != 1 || r.Triggers[0].ID != "tgdone" {
		t.Fatalf("edited %+v", r)
	}
	moved := `{"triggers":[{"kind":"once","at":"` + past.Add(-time.Hour).Format(time.RFC3339) + `"}]}`
	if res := callBody(s, "PATCH", "/api/v1/routines/done", token, moved); res.Code != http.StatusBadRequest || !strings.Contains(res.Body.String(), "already passed") {
		t.Fatalf("moved into the past: %d %s", res.Code, res.Body.String())
	}
}

func TestRoutineWithAnUnknownTimeZoneNamesItAndAnExample(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	addSizedSandbox(t, s, alice.ID, "sbwork", "node", api.SandboxStopped)
	res := callBody(s, "POST", "/api/v1/routines", userToken(t, s, alice), `{"prompt":"x","action":"start","place":{"kind":"sandbox","sandbox":"sbwork"},"timezone":"Mars/Base","triggers":[{"kind":"cron","cron":"0 9 * * *"}]}`)
	if res.Code != http.StatusBadRequest || !strings.Contains(res.Body.String(), `unknown time zone \"Mars/Base\": use an IANA name such as Europe/Stockholm`) {
		t.Fatalf("%d %s", res.Code, res.Body.String())
	}
}

func TestRunThatMessagesASessionNamesThatSessionsSandbox(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	ctx := t.Context()
	addSandbox(t, s, alice.ID, "sbchat", "")
	sess, err := s.store.EnsureSession(ctx, store.SessionRecord{ID: "seschat", ClaudeID: "11111111-2222-4333-8444-888888888888", UserID: alice.ID, SandboxID: "sbchat"})
	if err != nil {
		t.Fatal(err)
	}
	rec := store.RoutineRecord{ID: "rt_ping", UserID: alice.ID, Name: "ping", Prompt: "ping", Status: api.RoutineActive, Action: api.ActionMessage, SessionID: sess.ID,
		Policy: defaultPolicy(api.ActionMessage, nil), Timezone: "UTC", CreatedBy: "user"}
	if err := s.store.CreateRoutine(ctx, rec, nil); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, _, err := s.store.AdmitRun(ctx, store.Admission{Run: store.RunRecord{ID: "runping", RoutineID: rec.ID, TriggerID: "manual", DedupKey: "kping", Prompt: "ping", SessionID: sess.ID, ScheduledFor: &now}, Manual: true, Now: now}); err != nil {
		t.Fatal(err)
	}
	res := call(s, "GET", "/api/v1/routines/rt_ping/runs", userToken(t, s, alice))
	runs := decode[[]api.Run](t, res)
	if len(runs) != 1 || runs[0].Session == nil || runs[0].Session.SandboxID != "sbchat" || runs[0].Session.ClaudeID != sess.ClaudeID {
		t.Fatalf("runs %+v", runs)
	}
}
