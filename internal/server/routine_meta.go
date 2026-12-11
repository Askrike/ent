package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/schedule"
	"github.com/anforsm/bat.dev/internal/store"
)

const (
	claudeOneShotsPerSandbox = 10
	claudeRoutinesPerUser    = 20
	webhookBodyLimit         = 1 << 20
)

func (s *Server) callerSession(ctx context.Context, rec store.SandboxRecord, c api.ToolCaller) (store.SessionRecord, error) {
	if c.PID > 0 {
		if sess, err := s.store.SessionByPID(ctx, rec.ID, c.PID); err == nil && (c.ClaudeID == "" || sess.ClaudeID == c.ClaudeID) {
			return sess, nil
		}
	}
	if c.ClaudeID != "" && sessionIDPattern.MatchString(c.ClaudeID) {
		if sess, err := s.store.SessionByClaude(ctx, rec.ID, c.ClaudeID); err == nil {
			return sess, nil
		}
		return s.ensureSession(ctx, rec, c.ClaudeID)
	}
	return store.SessionRecord{}, failWith(http.StatusBadRequest, "båt could not tell which Claude session this is; try again after your next message")
}

func automatedTurn(sess store.SessionRecord) string {
	switch sess.TurnKind {
	case string(api.KindRoutine):
		return "a routine run"
	case string(api.KindAPI):
		return "an API call"
	case string(api.KindSlack):
		return "a Slack message"
	}
	return ""
}

func (s *Server) checkClaudeMayCreate(ctx context.Context, sess store.SessionRecord) error {
	if from := automatedTurn(sess); from != "" {
		return failWith(http.StatusForbidden, "This turn was started by "+from+", not by the user, so it can't create schedules. Tell the user what you would schedule and let them ask for it.")
	}
	n, err := s.store.CountRoutines(ctx, `WHERE r.user_id = ? AND r.created_by = 'claude' AND r.status IN ('active','paused','suggested')`, sess.UserID)
	if err != nil {
		return err
	}
	if n >= claudeRoutinesPerUser {
		return failWith(http.StatusTooManyRequests, fmt.Sprintf("The user already has %d routines made by Claude. Ask them to remove some in båt's Routines page first.", n))
	}
	return nil
}

func toolText(text string) map[string]string { return map[string]string{"text": text} }

func (s *Server) handleMetaSchedule(w http.ResponseWriter, r *http.Request) {
	var req api.ScheduleRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	rec := metaSandbox(r)
	sess, err := s.callerSession(ctx, rec, req.Caller)
	if err == nil {
		err = s.checkClaudeMayCreate(ctx, sess)
	}
	if err != nil {
		writeFailure(w, err)
		return
	}
	pending, _ := s.store.CountRoutines(ctx, `WHERE r.status = 'active' AND r.created_by = 'claude' AND r.action = 'message' AND r.session_id IN (SELECT id FROM claude_sessions WHERE sandbox_id = ?)`, rec.ID)
	if pending >= claudeOneShotsPerSandbox {
		writeError(w, http.StatusTooManyRequests, "This sandbox already has 10 scheduled messages from Claude waiting. Cancel one with cancel_routine first.")
		return
	}
	owner, err := s.store.User(ctx, rec.UserID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	routine, err := s.scheduleMessage(ctx, scheduleSpec{sandbox: rec, session: sess, user: owner, text: req.Prompt, at: req.At, tz: req.Timezone, createdBy: "claude", createdIn: sess.ID, deliverWithin: req.DeliverWithin, consult: req.Consult, name: req.Name})
	if err != nil {
		writeFailure(w, err)
		return
	}
	loc := routineLocation(routine.Timezone)
	at := *routine.Triggers[0].At
	text := fmt.Sprintf("Scheduled routine %s (%s) for %s. At that time båt will send the prompt to this session as a new message, starting the sandbox and resuming the session if needed. It shows in båt under Routines, where the user can change or cancel it.", routine.ID, routine.Name, schedule.Echo(at, loc))
	writeJSON(w, http.StatusCreated, api.RoutineToolResult{Routine: routine, Text: text})
}

func (s *Server) handleMetaSuggest(w http.ResponseWriter, r *http.Request) {
	var req api.SuggestRoutineRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	rec := metaSandbox(r)
	sess, err := s.callerSession(ctx, rec, req.Caller)
	if err == nil {
		err = s.checkClaudeMayCreate(ctx, sess)
	}
	if err != nil {
		writeFailure(w, err)
		return
	}
	if (req.Cron == "") == (req.Every == "") {
		writeError(w, http.StatusBadRequest, "give exactly one of cron or every")
		return
	}
	now := time.Now().UTC()
	tz := req.Timezone
	if tz == "" {
		tz = s.userLocation(ctx, rec.UserID).String()
	}
	if !validTimezone(tz) {
		writeError(w, http.StatusBadRequest, "unknown time zone")
		return
	}
	loc := routineLocation(tz)
	trigger := api.RoutineTriggerInput{Kind: api.TriggerCron, Cron: req.Cron}
	if req.Every != "" {
		trigger = api.RoutineTriggerInput{Kind: api.TriggerInterval, Every: req.Every}
	}
	built, err := s.buildTriggers([]api.RoutineTriggerInput{trigger}, nil, loc, now, minClaudeRoutinePeriod)
	if err != nil {
		writeFailure(w, err)
		return
	}
	name := strings.ToLower(strings.TrimSpace(req.Name))
	if !validSandboxName(name) {
		name = slugName(req.Prompt)
	}
	routine := store.RoutineRecord{
		ID: newRoutineID(), UserID: rec.UserID, Name: s.uniqueRoutineName(ctx, rec.UserID, name), Prompt: strings.TrimSpace(req.Prompt),
		Status: api.RoutineSuggested, Consult: req.Consult, Timezone: tz, CreatedBy: "claude", CreatedIn: sess.ID,
	}
	if routine.Prompt == "" || len(routine.Prompt) > routinePromptLimit {
		writeError(w, http.StatusBadRequest, "the prompt must be between 1 byte and 100 KB")
		return
	}
	switch req.Place {
	case "this_session":
		routine.Action, routine.SessionID = api.ActionMessage, sess.ID
	case "new_session", "fork":
		routine.Action = api.ActionStart
		routine.Place = api.Place{Kind: "sandbox", Sandbox: rec.ID}
		if req.Place == "fork" {
			routine.Place = api.Place{Kind: "fork", Sandbox: rec.ID, Cleanup: "delete"}
		}
		routine.SessionOpts = api.SessionOpts{Cwd: sess.Cwd}
	default:
		writeError(w, http.StatusBadRequest, "place must be this_session, new_session or fork")
		return
	}
	routine.Policy = defaultPolicy(routine.Action, nil)
	if req.Expires != "" {
		at, err := schedule.ParseAt(req.Expires, now, loc)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		routine.ExpiresAt = &at
	}
	if err := s.store.CreateRoutine(ctx, routine, built.triggers); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.publishRoutine(ctx, routine.ID)
	saved, _ := s.store.Routine(ctx, routine.ID)
	view := s.routineView(ctx, saved, nil)
	text := fmt.Sprintf("Suggested routine %s (%s): %s, %s. Nothing runs yet: the user adds it with one click in båt (Routines, or the card in this session). Tell them it is waiting for them there.", view.ID, view.Name, view.Describe, strings.TrimPrefix(view.Target, "→ "))
	writeJSON(w, http.StatusCreated, api.RoutineToolResult{Routine: view, Text: text})
}

func (s *Server) sandboxRoutines(ctx context.Context, rec store.SandboxRecord) []store.RoutineRecord {
	all, _ := s.store.UserRoutines(ctx, rec.UserID)
	var out []store.RoutineRecord
	for _, r := range all {
		if r.Place.Sandbox == rec.ID {
			out = append(out, r)
			continue
		}
		if r.SessionID != "" {
			if sess, err := s.store.Session(ctx, r.SessionID); err == nil && sess.SandboxID == rec.ID {
				out = append(out, r)
			}
		}
	}
	return out
}

func (s *Server) handleMetaListRoutines(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rec := metaSandbox(r)
	pid, _ := strconv.Atoi(r.URL.Query().Get("pid"))
	sess, _ := s.callerSession(ctx, rec, api.ToolCaller{ClaudeID: r.URL.Query().Get("claudeId"), PID: pid})
	routines := s.sandboxRoutines(ctx, rec)
	if len(routines) == 0 {
		writeJSON(w, http.StatusOK, toolText("No routines or scheduled messages target this sandbox."))
		return
	}
	var b strings.Builder
	for _, rt := range routines {
		view := s.routineView(ctx, rt, nil)
		mark := ""
		if sess.ID != "" && rt.SessionID == sess.ID {
			mark = " [this session]"
		}
		next := ""
		if view.NextFireAt != nil {
			next = ", next " + schedule.Echo(*view.NextFireAt, routineLocation(rt.Timezone))
		}
		fmt.Fprintf(&b, "- %s %s (%s, made by %s): %s %s%s%s\n  %s\n", rt.ID, rt.Name, rt.Status, rt.CreatedBy, view.Describe, view.Target, next, mark, clip(displayText(rt.Prompt), 200))
	}
	writeJSON(w, http.StatusOK, toolText(b.String()))
}

func (s *Server) handleMetaCancelRoutine(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rec := metaSandbox(r)
	routine, err := s.store.Routine(ctx, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		routine, err = s.store.RoutineByName(ctx, rec.UserID, r.PathValue("id"))
	}
	if err != nil || routine.UserID != rec.UserID {
		writeError(w, http.StatusNotFound, "no such routine")
		return
	}
	inSandbox := false
	for _, rt := range s.sandboxRoutines(ctx, rec) {
		inSandbox = inSandbox || rt.ID == routine.ID
	}
	if !inSandbox || routine.CreatedBy != "claude" {
		writeError(w, http.StatusForbidden, "Claude can only cancel routines it created in this sandbox. Ask the user to change this one in båt's Routines page.")
		return
	}
	s.deleteRoutine(ctx, routine)
	writeJSON(w, http.StatusOK, toolText("Cancelled routine "+routine.ID+" ("+routine.Name+")."))
}

func (s *Server) handleMetaReportRun(w http.ResponseWriter, r *http.Request) {
	var req api.RunReport
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	rec := metaSandbox(r)
	sess, err := s.callerSession(ctx, rec, api.ToolCaller{ClaudeID: req.ClaudeID, PID: req.PID})
	if err != nil {
		writeFailure(w, err)
		return
	}
	runs := s.openRunsOf(ctx, sess.ID)
	if len(runs) == 0 {
		writeJSON(w, http.StatusOK, toolText("This turn isn't part of a routine run, so there is nothing to report."))
		return
	}
	run := runs[len(runs)-1]
	if sess.TurnMessageID != "" {
		for _, candidate := range runs {
			if candidate.MessageID == sess.TurnMessageID {
				run = candidate
			}
		}
	}
	outcome := "pass"
	if req.Outcome == "fail" {
		outcome = "fail"
	}
	s.store.SetRunVerdict(ctx, run.ID, outcome, clip(strings.TrimSpace(req.Summary), runSummaryLimit))
	s.publishRun(ctx, run.ID)
	writeJSON(w, http.StatusOK, toolText("Recorded "+outcome+" for run "+run.ID+" of routine "+run.RoutineName+"."))
}

func (s *Server) handleRetiredHook(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusGone, "båt triggers were replaced by routines. Create a routine with a webhook trigger at "+s.cfg.BaseURL+"/routines and use its new URL.")
}

func (s *Server) handleRoutineWebhook(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, err := s.store.TriggerBySecret(ctx, hashToken(r.PathValue("token")))
	if err != nil || t.Kind != api.TriggerWebhook {
		writeError(w, http.StatusNotFound, "unknown webhook")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, webhookBodyLimit+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(body) > webhookBodyLimit {
		writeError(w, http.StatusRequestEntityTooLarge, "the payload is larger than 1 MB")
		return
	}
	rec, err := s.store.Routine(ctx, t.RoutineID)
	if err != nil {
		writeError(w, http.StatusNotFound, "unknown webhook")
		return
	}
	sum := sha256.Sum256(body)
	bodyHash := hex.EncodeToString(sum[:])
	now := time.Now().UTC()
	id := newRunID()
	dedup := "hook:" + id
	if key := strings.TrimSpace(r.Header.Get("Idempotency-Key")); key != "" {
		if len(key) > 200 {
			writeError(w, http.StatusBadRequest, "Idempotency-Key is longer than 200 characters")
			return
		}
		dedup = "idem:" + key
	} else if delivery := strings.TrimSpace(r.Header.Get("X-GitHub-Delivery")); delivery != "" {
		dedup = "idem:" + clip(delivery, 200)
	}
	ev := parseTriggerEvent(body)
	event := payloadBlock(ev)
	prompt := runPrompt(store.RoutineRecord{Prompt: webhookPrompt(rec.Prompt, ev), Consult: rec.Consult}, event)
	run, created, err := s.admit(ctx, store.Admission{Run: store.RunRecord{ID: id, RoutineID: rec.ID, TriggerID: t.ID, DedupKey: dedup, BodyHash: bodyHash, Prompt: prompt, Event: event, ScheduledFor: &now}, Now: now})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !created && run.BodyHash != bodyHash {
		writeError(w, http.StatusUnprocessableEntity, "this Idempotency-Key was already used with a different body")
		return
	}
	if created {
		s.store.AdvanceTrigger(ctx, t.ID, t.NextFireAt, t.NextFireAt, now)
	}
	status := http.StatusAccepted
	if !created {
		status = http.StatusOK
	}
	writeJSON(w, status, api.HookWebhookResponse{Runs: []api.Run{s.runView(ctx, run)}})
}
