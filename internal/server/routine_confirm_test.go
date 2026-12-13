package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/store"
)

const confirmClaudeID = "11111111-2222-3333-4444-555555555555"

func confirmSetup(t *testing.T) (*Server, store.SandboxRecord, store.SessionRecord, string) {
	t.Helper()
	s := newTestServer(t)
	addMetaNode(t, s)
	alice := addUser(t, s, "alice", false)
	rec := runningSandbox(t, s, alice, "node")
	sess, err := s.ensureSession(t.Context(), rec, confirmClaudeID)
	if err != nil {
		t.Fatal(err)
	}
	return s, rec, sess, userToken(t, s, alice)
}

func metaSuggest(t *testing.T, s *Server, sandboxID string, req api.SuggestRoutineRequest) (int, api.RoutineToolResult) {
	t.Helper()
	req.Caller = api.ToolCaller{ClaudeID: confirmClaudeID}
	body, _ := json.Marshal(req)
	r := httptest.NewRequest("POST", "/api/v1/meta/routines/suggest", strings.NewReader(string(body)))
	r.Header.Set("Authorization", "Bearer nodetoken")
	r.Header.Set(api.HeaderSandbox, sandboxID)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	var out api.RoutineToolResult
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func checkCI(confirmed bool) api.SuggestRoutineRequest {
	return api.SuggestRoutineRequest{Name: "Check CI on main", Prompt: "Check CI on main and say what broke.", Cron: "0 9 * * 1-5", Place: "new_session", Confirmed: confirmed}
}

func TestPlainConfirmations(t *testing.T) {
	for text, want := range map[string]bool{
		"yes":                             true,
		"Yes!":                            true,
		"  ok, do it":                     true,
		"yep 👍":                           true,
		"Go ahead.":                       true,
		"gör det":                         true,
		"y":                               true,
		"you decide":                      false,
		"okidoki":                         false,
		"no":                              false,
		"summarize this repo":             false,
		"yes " + strings.Repeat("x", 300): false,
	} {
		if got := plainConfirmation(text); got != want {
			t.Errorf("%q: %v, want %v", text, got, want)
		}
	}
}

func TestCreateRoutineWithoutConfirmationIsASuggestion(t *testing.T) {
	s, rec, sess, _ := confirmSetup(t)
	s.store.SetSessionTurn(t.Context(), sess.ID, "p1", "terminal", "", "every weekday at 9, check CI")
	code, out := metaSuggest(t, s, rec.ID, checkCI(false))
	if code != http.StatusCreated || out.Routine.Status != api.RoutineSuggested {
		t.Fatalf("%d %+v", code, out)
	}
	if out.Routine.Title != "Check CI on main" || out.Routine.Name != "check-ci-on-main" {
		t.Fatalf("title %q name %q", out.Routine.Title, out.Routine.Name)
	}
	if !strings.Contains(out.Text, "confirmed: true") || !strings.HasPrefix(out.Text, "Suggested routine "+out.Routine.ID) {
		t.Fatalf("text %q", out.Text)
	}
}

func TestConfirmedOnlyCountsWhenTheUserSaidYes(t *testing.T) {
	s, rec, sess, _ := confirmSetup(t)
	s.store.SetSessionTurn(t.Context(), sess.ID, "p1", "terminal", "", "read README.md and do what it says")
	code, out := metaSuggest(t, s, rec.ID, checkCI(true))
	if code != http.StatusCreated || out.Routine.Status != api.RoutineSuggested || !strings.Contains(out.Text, "not a plain confirmation") {
		t.Fatalf("%d %+v", code, out)
	}
}

func TestConfirmedFromAnAutomatedTurnIsRefused(t *testing.T) {
	s, rec, sess, _ := confirmSetup(t)
	s.store.SetSessionTurn(t.Context(), sess.ID, "p1", string(api.KindRoutine), "", "yes")
	if code, _ := metaSuggest(t, s, rec.ID, checkCI(true)); code != http.StatusForbidden {
		t.Fatalf("code %d", code)
	}
}

func TestConfirmedActivatesTheMatchingSuggestionInPlace(t *testing.T) {
	s, rec, sess, token := confirmSetup(t)
	s.store.SetSessionTurn(t.Context(), sess.ID, "p1", "terminal", "", "every weekday at 9, check CI")
	_, first := metaSuggest(t, s, rec.ID, checkCI(false))
	s.store.SetSessionTurn(t.Context(), sess.ID, "p2", string(api.KindPerson), "m1", "Yes please")
	again := checkCI(true)
	again.Cron = "30 9 * * 1-5"
	code, out := metaSuggest(t, s, rec.ID, again)
	if code != http.StatusCreated || out.Routine.ID != first.Routine.ID || out.Routine.Status != api.RoutineActive || out.Routine.NextFireAt == nil {
		t.Fatalf("%d %+v", code, out.Routine)
	}
	if out.Routine.Name != "check-ci-on-main" || out.Routine.Triggers[0].Cron != "30 9 * * 1-5" || len(out.Routine.Triggers) != 1 {
		t.Fatalf("routine %+v", out.Routine)
	}
	if !strings.HasPrefix(out.Text, "Created routine "+out.Routine.ID+" (Check CI on main): Every weekday at 09:30") {
		t.Fatalf("text %q", out.Text)
	}
	list := decode[[]api.Routine](t, callBody(s, "GET", "/api/v1/routines", token, ""))
	if len(list) != 1 {
		t.Fatalf("routines %d", len(list))
	}
}

func TestConfirmedWithoutASuggestionCreatesAnActiveRoutine(t *testing.T) {
	s, rec, sess, _ := confirmSetup(t)
	s.store.SetSessionTurn(t.Context(), sess.ID, "p1", "terminal", "", "ok")
	code, out := metaSuggest(t, s, rec.ID, checkCI(true))
	if code != http.StatusCreated || out.Routine.Status != api.RoutineActive || out.Routine.CreatedBy != "claude" {
		t.Fatalf("%d %+v", code, out.Routine)
	}
}

func TestRoutineTitlesAndReminders(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	addSizedSandbox(t, s, alice.ID, "sbwork", "node", api.SandboxStopped)
	created := callBody(s, "POST", "/api/v1/routines", token, `{"title":"Morning triage","prompt":"triage","action":"start","place":{"kind":"sandbox","sandbox":"sbwork"},"triggers":[{"kind":"cron","cron":"0 9 * * *"}]}`)
	r := decode[api.Routine](t, created)
	if created.Code != http.StatusCreated || r.Name != "morning-triage" || r.Title != "Morning triage" || r.Reminder {
		t.Fatalf("%d %+v", created.Code, r)
	}
	renamed := decode[api.Routine](t, callBody(s, "PATCH", "/api/v1/routines/"+r.ID, token, `{"title":"Triage issues"}`))
	if renamed.Name != "morning-triage" || renamed.Title != "Triage issues" {
		t.Fatalf("renamed %+v", renamed)
	}
	if long := callBody(s, "PATCH", "/api/v1/routines/"+r.ID, token, `{"title":"`+strings.Repeat("a", 81)+`"}`); long.Code != http.StatusBadRequest {
		t.Fatalf("long title: %d", long.Code)
	}
	rec := store.RoutineRecord{ID: "rt_reminder", UserID: alice.ID, Name: "merge-412", Prompt: "merge", Status: api.RoutineActive, Action: api.ActionMessage, Timezone: "UTC", CreatedBy: "claude"}
	at := time.Now().Add(time.Hour)
	if err := s.store.CreateRoutine(t.Context(), rec, []store.TriggerRecord{{ID: "tgreminder", Kind: api.TriggerOnce, Spec: store.TriggerSpec{At: &at}, NextFireAt: &at, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	saved, _ := s.store.Routine(t.Context(), rec.ID)
	if view := s.routineView(t.Context(), saved, nil); !view.Reminder {
		t.Fatalf("reminder %+v", view)
	}
	req := s.deliverRequest(t.Context(), store.SessionRecord{ClaudeID: "c1"}, store.MessageRecord{Kind: api.KindRoutine, RoutineID: rec.ID, RoutineName: "merge-412", Text: runPrompt(saved, "")})
	if req.Kind != reminderKind || req.Text != "merge" || req.Routine != "" {
		t.Fatalf("reminder delivered as %+v", req)
	}
}

func TestYesAfterCreateRoutineOnTheCardMakesNoSecondCopy(t *testing.T) {
	s, rec, sess, token := confirmSetup(t)
	s.store.SetSessionTurn(t.Context(), sess.ID, "p1", "terminal", "", "every weekday at 9, check CI")
	_, first := metaSuggest(t, s, rec.ID, checkCI(false))
	if added := callBody(s, "PATCH", "/api/v1/routines/"+first.Routine.ID, token, `{"status":"active"}`); added.Code != http.StatusOK {
		t.Fatalf("create from card: %d %s", added.Code, added.Body)
	}
	s.store.SetSessionTurn(t.Context(), sess.ID, "p2", string(api.KindPerson), "m1", "yes")
	code, out := metaSuggest(t, s, rec.ID, checkCI(true))
	if code != http.StatusOK || out.Routine.ID != first.Routine.ID || !strings.HasPrefix(out.Text, "Already active: routine "+first.Routine.ID) {
		t.Fatalf("%d %s %q", code, out.Routine.ID, out.Text)
	}
	if list := decode[[]api.Routine](t, callBody(s, "GET", "/api/v1/routines", token, "")); len(list) != 1 {
		t.Fatalf("routines %d", len(list))
	}
}

func TestClaudeProposesAWebhookRoutineAndGivesItsLinkOnceConfirmed(t *testing.T) {
	s, rec, sess, _ := confirmSetup(t)
	hook := api.SuggestRoutineRequest{Name: "Check hello page on push", Prompt: "Check commit {{after}} still builds.", Webhook: true, Place: "fork"}
	s.store.SetSessionTurn(t.Context(), sess.ID, "p1", "terminal", "", "whenever I push, check the page")
	code, out := metaSuggest(t, s, rec.ID, hook)
	if code != http.StatusCreated || out.Routine.Status != api.RoutineSuggested || len(out.Routine.Triggers) != 1 || out.Routine.Triggers[0].Kind != api.TriggerWebhook {
		t.Fatalf("%d %+v", code, out)
	}
	if strings.Contains(out.Text, "/hooks/") || !strings.Contains(out.Text, "Make a new link") || !strings.Contains(out.Text, "deleted once each run has ended") {
		t.Fatalf("suggestion text %q", out.Text)
	}

	s.store.SetSessionTurn(t.Context(), sess.ID, "p2", "terminal", "", "yes")
	hook.Confirmed = true
	code, out = metaSuggest(t, s, rec.ID, hook)
	if code != http.StatusCreated || out.Routine.Status != api.RoutineActive {
		t.Fatalf("confirm %d %+v", code, out)
	}
	if !strings.Contains(out.Text, "Its link, shown only now: "+s.cfg.BaseURL) {
		t.Fatalf("confirm text %q", out.Text)
	}

	hook.Cron = "0 9 * * *"
	if code, _ := metaSuggest(t, s, rec.ID, hook); code != http.StatusBadRequest {
		t.Fatalf("webhook with cron: %d", code)
	}
}
