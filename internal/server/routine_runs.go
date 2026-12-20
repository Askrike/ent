package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/schedule"
	"github.com/Askrike/ent/internal/store"
)

const (
	jobRunTimeout       = "run.timeout"
	runReadyTimeout     = 10 * time.Minute
	runSummaryLimit     = 4000
	cleanupIdleAfter    = 10 * time.Minute
	consultAnswerWindow = 24 * time.Hour
)

type runPayload struct {
	Run string `json:"run"`
}

func readRunPayload(payload []byte) string {
	var p runPayload
	json.Unmarshal(payload, &p)
	return p.Run
}

func (s *Server) registerRoutineJobs() {
	s.jobs.handle(jobDeliver, 8, s.deliverJob)
	s.jobs.handle(store.JobRunStart, 6, s.runStartJob)
	s.jobs.handle(jobRunTimeout, 4, s.runTimeoutJob)
	s.jobs.handle(store.JobRunCleanup, 4, s.runCleanupJob)
	s.jobs.handle(store.JobRunRetry, 4, s.runRetryJob)
}

func runPrompt(r store.RoutineRecord, event string) string {
	prefix := unattendedPrefix
	if r.Consult {
		prefix = consultPrefix
	}
	prompt := prefix + r.Prompt
	if event != "" {
		prompt += "\n\n" + event
	}
	return prompt
}

func (s *Server) admit(ctx context.Context, a store.Admission) (store.RunRecord, bool, error) {
	run, created, err := s.store.AdmitRun(ctx, a)
	if err != nil || !created {
		return run, created, err
	}
	if a.Missed != nil {
		s.publishRun(ctx, a.Missed.ID)
	}
	s.publishRun(ctx, run.ID)
	s.publishRoutine(ctx, run.RoutineID)
	s.jobs.wake()
	return run, true, nil
}

func (s *Server) hasWebhook(ctx context.Context, rec store.RoutineRecord) bool {
	triggers, _ := s.store.RoutineTriggers(ctx, rec.ID)
	for _, t := range triggers {
		if t.Kind == api.TriggerWebhook || t.Kind == api.TriggerGitHub {
			return true
		}
	}
	return false
}

func (s *Server) lastPayload(ctx context.Context, rec store.RoutineRecord) string {
	if !s.hasWebhook(ctx, rec) {
		return ""
	}
	if run, err := s.store.LastWebhookRun(ctx, rec.ID); err == nil && run.Event != "" {
		return run.Event
	}
	return noPayloadByHand
}

func (s *Server) manualPrompt(ctx context.Context, rec store.RoutineRecord, event string) string {
	if !s.hasWebhook(ctx, rec) {
		return runPrompt(rec, event)
	}
	ev := parseTriggerEvent([]byte(shownPayload(event)))
	prompt := runPrompt(store.RoutineRecord{Prompt: webhookPrompt(rec.Prompt, ev), Consult: rec.Consult}, event)
	if event != noPayloadByHand && event != "" {
		prompt += "\n\n" + replayNote
	}
	return prompt
}

func (s *Server) manualRun(ctx context.Context, rec store.RoutineRecord, event string) (api.Run, error) {
	if rec.Status == api.RoutineSuggested {
		return api.Run{}, failWith(http.StatusConflict, "add this suggested routine before running it")
	}
	now := time.Now().UTC()
	id := newRunID()
	run, _, err := s.admit(ctx, store.Admission{Run: store.RunRecord{ID: id, RoutineID: rec.ID, DedupKey: "manual:" + id, Prompt: s.manualPrompt(ctx, rec, event), Event: event, ScheduledFor: &now}, Manual: true, Now: now})
	if err != nil {
		return api.Run{}, err
	}
	return s.runView(ctx, run), nil
}

func (s *Server) finishRun(ctx context.Context, runID string, exit store.RunExit) {
	run, err := s.store.Run(ctx, runID)
	if err != nil || run.Final() {
		return
	}
	if rec, err := s.store.Routine(ctx, run.RoutineID); err == nil {
		exit.PauseAfter = rec.Policy.PauseAfter
		exit.Tries, exit.RetryAfter = max(rec.Policy.Tries, 1), retryDelay(rec.Policy)
	}
	if exit.Now.IsZero() {
		exit.Now = time.Now().UTC()
	}
	saved, promoted, err := s.store.LeaveActive(ctx, runID, exit)
	if err != nil {
		s.log.Warn("routine run: could not finish", "run", runID, "err", err)
		return
	}
	s.publishRun(ctx, runID)
	if promoted != "" {
		s.publishRun(ctx, promoted)
	}
	s.publishRoutine(ctx, run.RoutineID)
	s.jobs.wake()
	if saved.RetryPending() {
		s.log.Info("routine run: retry scheduled", "run", runID, "routine", run.RoutineID, "attempt", saved.Attempt+1, "at", saved.RetryAt)
		return
	}
	if saved.Status == api.RunFailed || saved.Status == api.RunExpired {
		s.notifyRunProblem(ctx, saved)
	}
}

func (s *Server) runRetryJob(ctx context.Context, payload []byte) (jobOutcome, error) {
	run, err := s.store.Run(ctx, readRunPayload(payload))
	if errors.Is(err, store.ErrNotFound) {
		return jobDone(), nil
	}
	if err != nil {
		return jobDone(), err
	}
	if !run.RetryPending() {
		return jobDone(), nil
	}
	if _, err := s.retryRun(ctx, run, false); err != nil {
		var f statusError
		if errors.As(err, &f) {
			s.store.DropRetry(ctx, run.ID)
			s.publishRun(ctx, run.ID)
			return jobDone(), nil
		}
		return jobDone(), err
	}
	return jobDone(), nil
}

func (s *Server) retryRun(ctx context.Context, prev store.RunRecord, manual bool) (store.RunRecord, error) {
	if _, err := s.store.Routine(ctx, prev.RoutineID); err != nil {
		return store.RunRecord{}, failWith(http.StatusGone, "the routine was deleted")
	}
	now := time.Now().UTC()
	attempt := max(prev.Attempt, 1) + 1
	next := store.RunRecord{
		ID: newRunID(), RoutineID: prev.RoutineID, TriggerID: prev.TriggerID, DedupKey: fmt.Sprintf("retry:%s:%d", prev.Firing(), attempt),
		Prompt: prev.Prompt, Event: prev.Event, ScheduledFor: &now, Attempt: attempt, FirstRunID: prev.Firing(), PrevRunID: prev.ID,
	}
	run, _, err := s.admit(ctx, store.Admission{Run: next, Manual: manual, Now: now})
	if err != nil {
		return run, err
	}
	s.publishRun(ctx, prev.ID)
	return run, nil
}

func (s *Server) notifyRunProblem(ctx context.Context, run store.RunRecord) {
	subs, err := s.store.PushSubscriptions(ctx)
	if err != nil {
		return
	}
	msg := pushMessage{Title: s.runProblemTitle(ctx, run), Body: clip(s.pausedNote(ctx, run)+run.Reason, pushBodyLimit), URL: "/routines/" + run.RoutineID, Tag: "run/" + run.ID}
	for _, sub := range subs {
		if sub.UserID == run.UserID {
			s.deliver(ctx, sub, msg)
		}
	}
}

func (s *Server) pausedNote(ctx context.Context, run store.RunRecord) string {
	routine, err := s.store.Routine(ctx, run.RoutineID)
	if err != nil || routine.Status != api.RoutinePaused || !strings.HasSuffix(routine.StatusReason, "failed runs in a row") {
		return ""
	}
	return "Paused " + routine.StatusReason + ". "
}

func (s *Server) runProblemTitle(ctx context.Context, run store.RunRecord) string {
	label, kind := run.RoutineName, "Routine"
	if routine, err := s.store.Routine(ctx, run.RoutineID); err == nil {
		label = routineLabel(routine)
		if triggers, _ := s.store.RoutineTriggers(ctx, routine.ID); isReminder(routine, triggers) {
			kind = "Reminder"
		}
	}
	if run.Status == api.RunExpired {
		return kind + " not delivered in time: " + label
	}
	return kind + " failed: " + label
}

func (s *Server) runDelivered(ctx context.Context, runID string) {
	ok, _ := s.store.AdvanceRun(ctx, runID, api.RunDelivering, api.RunRunning, "")
	if !ok {
		ok, _ = s.store.AdvanceRun(ctx, runID, api.RunStarting, api.RunRunning, "")
	}
	run, err := s.store.Run(ctx, runID)
	if err != nil {
		return
	}
	if run.Status == api.RunRunning {
		timeout := defaultRunTimeout
		if rec, err := s.store.Routine(ctx, run.RoutineID); err == nil {
			timeout, _ = parseDur(rec.Policy.Timeout, defaultRunTimeout)
		}
		s.jobs.enqueue(ctx, jobRunTimeout, jobRunTimeout+":"+runID, runPayload{Run: runID}, time.Now().Add(timeout))
	}
	if ok || run.Status == api.RunRunning {
		s.publishRun(ctx, runID)
	}
}

func (s *Server) runAnswered(ctx context.Context, runID, reply string) {
	run, err := s.store.Run(ctx, runID)
	if err != nil || run.Final() {
		return
	}
	summary := cmpOr(run.Summary, clip(strings.TrimSpace(reply), runSummaryLimit))
	if rec, err := s.store.Routine(ctx, run.RoutineID); err == nil && rec.Consult && run.SessionID != "" {
		s.store.OpenAnswerWindow(ctx, runID, time.Now().Add(consultAnswerWindow))
	}
	if run.Outcome == "fail" {
		s.finishRun(ctx, runID, store.RunExit{Status: api.RunFailed, Reason: cmpOr(run.Summary, "Claude reported that the run failed"), Summary: summary, AgentFailure: true})
		return
	}
	s.finishRun(ctx, runID, store.RunExit{Status: api.RunSucceeded, Outcome: cmpOr(run.Outcome, "pass"), Summary: summary})
}

func (s *Server) reviseConsultRun(ctx context.Context, sess store.SessionRecord, outcome, summary string) (store.RunRecord, bool) {
	if !humanTurn(sess) {
		return store.RunRecord{}, false
	}
	run, err := s.store.AwaitingAnswer(ctx, sess.ID, time.Now())
	if err != nil {
		return run, false
	}
	saved, err := s.store.ReviseVerdict(ctx, run.ID, outcome, summary)
	if err != nil {
		s.log.Warn("consult run: could not revise the verdict", "run", run.ID, "err", err)
		return run, false
	}
	s.publishRun(ctx, run.ID)
	s.publishRoutine(ctx, run.RoutineID)
	if saved.Status == api.RunFailed && run.Status != api.RunFailed {
		s.notifyRunProblem(ctx, saved)
	}
	return saved, true
}

func humanTurn(sess store.SessionRecord) bool {
	return sess.TurnKind == "terminal" || sess.TurnKind == string(api.KindPerson)
}

func (s *Server) markRunStartedSandbox(ctx context.Context, runID, sandboxID string) {
	run, err := s.store.Run(ctx, runID)
	if err != nil {
		return
	}
	run.SandboxID, run.StartedSandbox = sandboxID, true
	s.store.UpdateRun(ctx, run)
}

func (s *Server) stopRun(ctx context.Context, run store.RunRecord, status api.RunStatus, reason string) {
	if run.MessageID != "" {
		if m, err := s.store.Message(ctx, run.MessageID); err == nil {
			if m.Status == api.MessagePending {
				if ok, _ := s.store.FinishMessage(ctx, m.ID, api.MessageCancelled, reason, api.MessagePending); ok {
					s.publishMessage(ctx, m.ID)
				}
			}
			if m.Status == api.MessageDelivered {
				s.interruptTurn(ctx, m)
				s.store.FinishMessage(ctx, m.ID, api.MessageCancelled, reason, api.MessageDelivered)
				s.publishMessage(ctx, m.ID)
			}
		}
	}
	s.finishRun(ctx, run.ID, store.RunExit{Status: status, Reason: reason})
}

func (s *Server) interruptTurn(ctx context.Context, m store.MessageRecord) {
	sess, err := s.store.Session(ctx, m.SessionKey)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, sessionInputTimeout)
	defer cancel()
	ls, running, err := s.findLiveSession(ctx, sess.SandboxID, sess.ClaudeID)
	if err == nil && !running {
		if _, asking := s.startupQuestionPane(ctx, sess.SandboxID, sess.ClaudeID); asking {
			s.runInSandbox(ctx, sess.SandboxID, stopSessionScript(sess.ClaudeID), io.Discard)
			s.sessionsChanged(sess.SandboxID)
		}
		return
	}
	if err != nil {
		return
	}
	if pane := tmuxPane(ls.Tmux); pane != "" {
		s.runInSandbox(ctx, sess.SandboxID, tmuxKeysScript(pane, []string{"Escape"}), io.Discard)
	}
}

func (s *Server) waitSandboxReady(ctx context.Context, id string) (store.SandboxRecord, error) {
	for {
		rec, err := s.store.Sandbox(ctx, id)
		if err != nil {
			return rec, err
		}
		switch rec.State {
		case api.SandboxRunning:
			if err := s.configureWhileRunning(ctx, id, false); err != nil {
				return rec, err
			}
			return s.store.Sandbox(ctx, id)
		case api.SandboxError:
			return rec, fmt.Errorf("%s failed to start: %s", rec.Name, rec.Error)
		case api.SandboxStopped, api.SandboxStopping, api.SandboxDeleting:
			return rec, errors.New(notRunningMessage(rec.Sandbox))
		}
		select {
		case <-ctx.Done():
			return rec, fmt.Errorf("%s did not start in time", rec.Name)
		case <-time.After(2 * time.Second):
		}
	}
}

func (s *Server) runStartJob(ctx context.Context, payload []byte) (jobOutcome, error) {
	runID := readRunPayload(payload)
	run, err := s.store.Run(ctx, runID)
	if errors.Is(err, store.ErrNotFound) {
		return jobDone(), nil
	}
	if err != nil {
		return jobDone(), err
	}
	if run.Status != api.RunStarting || run.MessageID != "" {
		return jobDone(), nil
	}
	rec, err := s.store.Routine(ctx, run.RoutineID)
	if err != nil {
		s.finishRun(ctx, runID, store.RunExit{Status: api.RunFailed, Reason: "the routine was deleted"})
		return jobDone(), nil
	}
	if owner, suspended := s.ownerSuspended(ctx, rec.UserID); suspended {
		s.finishRun(ctx, runID, store.RunExit{Status: api.RunFailed, Reason: suspendedMessage(owner)})
		return jobDone(), nil
	}
	if run.Prompt == "" {
		run.Prompt = runPrompt(rec, run.Event)
		s.store.UpdateRun(ctx, run)
	}
	switch rec.Action {
	case api.ActionMessage:
		err = s.startMessageRun(ctx, rec, run)
	default:
		err = s.startSessionRun(ctx, rec, run)
	}
	if err != nil {
		var f statusError
		if errors.As(err, &f) {
			s.finishRun(ctx, runID, store.RunExit{Status: api.RunFailed, Reason: f.msg})
			return jobDone(), nil
		}
		return jobDone(), err
	}
	return jobDone(), nil
}

func (s *Server) startMessageRun(ctx context.Context, rec store.RoutineRecord, run store.RunRecord) error {
	sess, err := s.store.Session(ctx, rec.SessionID)
	if err != nil {
		return failWith(http.StatusGone, "the session this routine messages no longer exists")
	}
	triggers, _ := s.store.RoutineTriggers(ctx, rec.ID)
	base := run.CreatedAt
	if run.ScheduledFor != nil {
		base = *run.ScheduledFor
	}
	expires := base.Add(deliverWithin(rec, triggers, time.Now()))
	m := store.MessageRecord{Message: api.Message{
		ID: newMessageID(), SessionKey: sess.ID, ClaudeID: sess.ClaudeID, Source: "routine", Kind: api.KindRoutine, Author: routineLabel(rec),
		Text: run.Prompt, Mode: api.DeliverQueue, RunID: run.ID, ExpiresAt: &expires, CreatedAt: time.Now().UTC(),
	}, UserID: rec.UserID}
	id, err := s.store.InsertMessageForRun(ctx, run.ID, m)
	if err != nil {
		return err
	}
	s.publishRun(ctx, run.ID)
	s.publishMessage(ctx, id)
	s.kickDelivery(ctx, sess.ID)
	return nil
}

func (s *Server) runSandbox(ctx context.Context, rec store.RoutineRecord, run *store.RunRecord) (store.SandboxRecord, error) {
	if run.SandboxID != "" {
		sb, err := s.store.Sandbox(ctx, run.SandboxID)
		if err != nil {
			return sb, failWith(http.StatusGone, "the run's sandbox was deleted")
		}
		return sb, nil
	}
	owner, err := s.store.User(ctx, rec.UserID)
	if err != nil {
		return store.SandboxRecord{}, failWith(http.StatusGone, "the routine's owner no longer exists")
	}
	name := "run-" + strings.TrimPrefix(run.ID, "run")
	var sb store.SandboxRecord
	switch rec.Place.Kind {
	case "sandbox":
		sb, err = s.store.Sandbox(ctx, rec.Place.Sandbox)
		if err != nil {
			return sb, failWith(http.StatusGone, "the routine's sandbox was deleted")
		}
		if sb.State == api.SandboxStopped {
			if _, _, err := s.startSandbox(ctx, sb); err != nil {
				return sb, failWith(http.StatusBadGateway, s.failureFor(ctx, rec.UserID, "could not start "+sb.Name+": ", err))
			}
			run.StartedSandbox = true
		}
	case "fork":
		src, err := s.store.Sandbox(ctx, rec.Place.Sandbox)
		if err != nil {
			return sb, failWith(http.StatusGone, "the sandbox this routine forks was deleted")
		}
		sb, err = s.forkSandbox(ctx, src, name, owner, "")
		if err != nil {
			return sb, failWith(http.StatusBadGateway, s.failureFor(ctx, rec.UserID, "could not fork "+src.Name+": ", err))
		}
		run.CreatedSandbox = true
	case "template":
		tpl, err := s.store.Template(ctx, rec.Place.Template)
		if err != nil {
			return sb, failWith(http.StatusGone, "the routine's template was deleted")
		}
		sb, err = s.sandboxFromTemplate(ctx, tpl, api.CreateSandboxRequest{Size: rec.Place.Size}, name, owner, "")
		if err != nil {
			return sb, failWith(http.StatusBadGateway, s.failureFor(ctx, rec.UserID, "could not create a sandbox from "+tpl.Name+": ", err))
		}
		run.CreatedSandbox = true
	default:
		return sb, failWith(http.StatusBadRequest, "the routine has no place to start sessions")
	}
	run.SandboxID = sb.ID
	if err := s.store.UpdateRun(ctx, *run); err != nil {
		return sb, err
	}
	return sb, nil
}

func (s *Server) startingDetail(sb store.SandboxRecord) string {
	if sb.NodeID != "" && !s.hub.Connected(sb.NodeID) {
		return "waiting for " + sb.Name + "'s worker, which is offline"
	}
	if sb.State == api.SandboxRunning {
		return "starting Claude in " + sb.Name
	}
	return "waiting for " + sb.Name + " to start"
}

func (s *Server) startSessionRun(ctx context.Context, rec store.RoutineRecord, run store.RunRecord) error {
	if rec.Place.Kind != "sandbox" && run.SandboxID == "" {
		s.store.SetRunDetail(ctx, run.ID, "preparing a sandbox")
		s.publishRun(ctx, run.ID)
	}
	sb, err := s.runSandbox(ctx, rec, &run)
	if err != nil {
		return err
	}
	if run.CreatedSandbox {
		if _, err := s.awaitSetup(ctx, sb.ID); err != nil {
			return failWith(http.StatusBadGateway, err.Error())
		}
	}
	s.store.SetRunDetail(ctx, run.ID, s.startingDetail(sb))
	s.publishRun(ctx, run.ID)
	rctx, cancel := context.WithTimeout(ctx, runReadyTimeout)
	sb, err = s.waitSandboxReady(rctx, sb.ID)
	cancel()
	if err != nil {
		return failWith(http.StatusBadGateway, err.Error())
	}
	opts := launchOptions{model: rec.SessionOpts.Model, subagentModel: rec.SessionOpts.SubagentModel, permissionMode: cmpOr(rec.SessionOpts.PermissionMode, "auto"), name: routineLabel(rec)}
	if !rec.Consult {
		opts.disallowed = []string{"AskUserQuestion"}
	}
	session, _, err := s.launchSession(ctx, sb, sessionLaunch{prompt: run.Prompt, cwd: rec.SessionOpts.Cwd, opts: opts, kind: api.KindRoutine, author: routineLabel(rec), runID: run.ID, origin: "routine", originID: rec.ID, originName: routineLabel(rec)})
	if err != nil {
		return err
	}
	s.runDelivered(ctx, run.ID)
	go s.noteStartupQuestion(context.WithoutCancel(ctx), sb.ID, session.ID, run.ID)
	return nil
}

var startupQuestionChecks = []time.Duration{5 * time.Second, 10 * time.Second, 15 * time.Second, 30 * time.Second}

func (s *Server) noteStartupQuestion(ctx context.Context, sandboxID, claudeID, runID string) {
	for _, wait := range startupQuestionChecks {
		time.Sleep(wait)
		run, err := s.store.Run(ctx, runID)
		if err != nil || run.Status != api.RunRunning {
			return
		}
		checkCtx, cancel := context.WithTimeout(ctx, sessionInputTimeout)
		_, asking := s.startupQuestionPane(checkCtx, sandboxID, claudeID)
		cancel()
		if asking {
			s.store.SetRunDetail(ctx, runID, runWaitingForYou)
			s.publishRun(ctx, runID)
			return
		}
	}
}

func (s *Server) runTimeoutJob(ctx context.Context, payload []byte) (jobOutcome, error) {
	runID := readRunPayload(payload)
	run, err := s.store.Run(ctx, runID)
	if err != nil || run.Final() {
		return jobDone(), nil
	}
	timeout := defaultRunTimeout
	if rec, err := s.store.Routine(ctx, run.RoutineID); err == nil {
		timeout, _ = parseDur(rec.Policy.Timeout, defaultRunTimeout)
	}
	s.stopRun(ctx, run, api.RunFailed, "timed out after "+schedule.FormatDuration(timeout))
	return jobDone(), nil
}

func (s *Server) runCleanupJob(ctx context.Context, payload []byte) (jobOutcome, error) {
	runID := readRunPayload(payload)
	run, err := s.store.Run(ctx, runID)
	if err != nil || run.SandboxID == "" {
		return jobDone(), nil
	}
	sb, err := s.store.Sandbox(ctx, run.SandboxID)
	if err != nil {
		return jobDone(), nil
	}
	if others, _ := s.store.SandboxOpenRuns(ctx, sb.ID); len(others) > 0 {
		return jobWait(time.Now().Add(cleanupIdleAfter), "other runs use this sandbox"), nil
	}
	cleanup := "stop"
	if rec, err := s.store.Routine(ctx, run.RoutineID); err == nil && rec.Place.Cleanup != "" {
		cleanup = rec.Place.Cleanup
	}
	if !run.CreatedSandbox {
		cleanup = "stop"
	}
	if cleanup == "keep" {
		return jobDone(), nil
	}
	if run.FinishedAt != nil && time.Since(*run.FinishedAt) < cleanupIdleAfter {
		return jobWait(run.FinishedAt.Add(cleanupIdleAfter), "leaving time to look at the result"), nil
	}
	if sb.State == api.SandboxRunning {
		busy, err := s.sandboxInUse(ctx, sb)
		if err != nil {
			return jobWait(time.Now().Add(cleanupIdleAfter), "could not check whether the sandbox is idle"), nil
		}
		if busy {
			if run.FinishedAt != nil && time.Since(*run.FinishedAt) > 24*time.Hour {
				return jobDone(), nil
			}
			return jobWait(time.Now().Add(cleanupIdleAfter), "someone is using the sandbox"), nil
		}
	}
	switch cleanup {
	case "delete":
		s.removeSandbox(ctx, sb, false)
	default:
		if sb.State == api.SandboxRunning {
			s.stopSandbox(ctx, sb, false)
		}
	}
	return jobDone(), nil
}

func (s *Server) sandboxInUse(ctx context.Context, sb store.SandboxRecord) (bool, error) {
	sessions, err := s.sandboxSessions(ctx, s.sandboxView(sb))
	if err != nil {
		return false, err
	}
	for _, sess := range sessions {
		if sess.Running && (sess.Working || sess.Attached) {
			return true, nil
		}
	}
	if s.hub.OpenStreams(sb.ID) > 0 {
		return true, nil
	}
	if open, _ := s.store.SandboxOpenRuns(ctx, sb.ID); len(open) > 0 {
		return true, nil
	}
	return false, nil
}

type scheduleSpec struct {
	sandbox       store.SandboxRecord
	session       store.SessionRecord
	user          api.User
	text          string
	at            string
	tz            string
	createdBy     string
	createdIn     string
	deliverWithin string
	consult       bool
	name          string
}

func (s *Server) scheduleMessage(ctx context.Context, spec scheduleSpec) (api.Routine, error) {
	text := strings.TrimSpace(spec.text)
	if text == "" {
		return api.Routine{}, failWith(http.StatusBadRequest, "text is required")
	}
	if len(text) > routinePromptLimit {
		return api.Routine{}, failWith(http.StatusBadRequest, "the message is longer than 100 KB")
	}
	user, tz, at := spec.user, spec.tz, spec.at
	loc := s.userLocation(ctx, user.ID)
	if tz != "" {
		if !validTimezone(tz) {
			return api.Routine{}, failWith(http.StatusBadRequest, unknownTimezone(tz))
		}
		loc = routineLocation(tz)
	}
	now := time.Now().UTC()
	when, err := schedule.ParseAt(at, now, loc)
	if err != nil {
		return api.Routine{}, failWith(http.StatusBadRequest, err.Error())
	}
	if when.Before(now.Add(time.Minute)) {
		return api.Routine{}, failWith(http.StatusBadRequest, "pick a time at least a minute from now")
	}
	if when.After(now.AddDate(1, 0, 0)) {
		return api.Routine{}, failWith(http.StatusBadRequest, "pick a time within the next year")
	}
	when = when.UTC()
	name := strings.ToLower(strings.TrimSpace(spec.name))
	if !validSandboxName(name) {
		name = slugName(text)
	}
	policy := defaultPolicy(api.ActionMessage, &api.Policy{DeliverWithin: spec.deliverWithin})
	if err := validatePolicy(policy); err != nil {
		return api.Routine{}, err
	}
	r := store.RoutineRecord{
		ID: newRoutineID(), UserID: user.ID, Name: s.uniqueRoutineName(ctx, user.ID, name), Prompt: text, Status: api.RoutineActive, Consult: spec.consult,
		Action: api.ActionMessage, SessionID: spec.session.ID, Policy: policy, Timezone: loc.String(), CreatedBy: spec.createdBy, CreatedIn: spec.createdIn,
	}
	trigger := store.TriggerRecord{ID: newTriggerID(), Kind: api.TriggerOnce, Spec: store.TriggerSpec{At: &when}, NextFireAt: &when, Enabled: true}
	if err := s.store.CreateRoutine(ctx, r, []store.TriggerRecord{trigger}); err != nil {
		return api.Routine{}, err
	}
	s.clockPoke()
	s.publishRoutine(ctx, r.ID)
	saved, err := s.store.Routine(ctx, r.ID)
	if err != nil {
		return api.Routine{}, err
	}
	return s.routineView(ctx, saved, nil), nil
}
