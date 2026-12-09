package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/store"
)

const (
	triggerRunTimeout     = 2 * time.Hour
	triggerSetupTimeout   = 30 * time.Minute
	triggerReadyPoll      = 2 * time.Second
	triggerSessionGrace   = 3 * time.Minute
	triggerSummaryLimit   = 4000
	triggerRunHistory     = 50
	triggerForkSuffixSize = 6
	triggerParallelLimit  = 5
	triggerRunsKept       = 200
	triggerCleanupRetry   = 2 * time.Hour
	triggerDailyWindow    = 24 * time.Hour
)

type triggerDeps struct {
	fork         func(ctx context.Context, src store.SandboxRecord, name string, owner api.User) (store.SandboxRecord, error)
	fromTemplate func(ctx context.Context, tpl store.TemplateRecord, name string, owner api.User) (store.SandboxRecord, error)
	waitSetup    func(ctx context.Context, id string) (store.SandboxRecord, error)
	start        func(ctx context.Context, rec store.SandboxRecord) error
	waitReady    func(ctx context.Context, id string) (store.SandboxRecord, error)
	startSession func(ctx context.Context, rec store.SandboxRecord, req api.NewSession) (api.ClaudeSession, error)
	sessionState func(ctx context.Context, sandboxID, sessionID string) (string, bool, error)
	stop         func(ctx context.Context, sandboxID string) error
	remove       func(ctx context.Context, sandboxID string) error
}

type triggerEngine struct {
	deps     triggerDeps
	fireMu   sync.Mutex
	mu       sync.Mutex
	busy     map[string]bool
	started  map[string]time.Time
	cleanups map[string]pendingCleanup
	wg       sync.WaitGroup
}

type pendingCleanup struct {
	action  string
	runID   string
	sandbox string
	since   time.Time
}

func (s *Server) defaultTriggerDeps() triggerDeps {
	return triggerDeps{
		fork: func(ctx context.Context, src store.SandboxRecord, name string, owner api.User) (store.SandboxRecord, error) {
			return s.forkSandbox(ctx, src, name, owner, "")
		},
		fromTemplate: func(ctx context.Context, tpl store.TemplateRecord, name string, owner api.User) (store.SandboxRecord, error) {
			return s.sandboxFromTemplate(ctx, tpl, api.CreateSandboxRequest{}, name, owner, "")
		},
		waitSetup: s.awaitSetup,
		start: func(ctx context.Context, rec store.SandboxRecord) error {
			_, _, err := s.startSandbox(ctx, rec)
			return err
		},
		waitReady: s.waitSandboxReady,
		startSession: func(ctx context.Context, rec store.SandboxRecord, req api.NewSession) (api.ClaudeSession, error) {
			s.installBatCLIInSandbox(ctx, rec.ID)
			return s.startClaudeSession(ctx, rec, req)
		},
		sessionState: s.sessionLiveState,
		stop: func(ctx context.Context, sandboxID string) error {
			rec, err := s.store.Sandbox(ctx, sandboxID)
			if err != nil {
				return err
			}
			_, _, err = s.stopSandbox(ctx, rec, false)
			return err
		},
		remove: func(ctx context.Context, sandboxID string) error {
			rec, err := s.store.Sandbox(ctx, sandboxID)
			if err != nil {
				return err
			}
			s.removeSandbox(ctx, rec, false)
			return nil
		},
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
			if err := s.configureWhileRunning(ctx, id); err != nil {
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
		case <-time.After(triggerReadyPoll):
		}
	}
}

func (s *Server) installBatCLIInSandbox(ctx context.Context, sandboxID string) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	script := "sudo -n env BAT_URL=" + shellQuote(s.cfg.BaseURL) + " sh -c " + shellQuote(installBatCLIBinary)
	if _, err := s.runInSandbox(ctx, sandboxID, script, io.Discard); err != nil {
		s.log.Warn("could not install the bat CLI for a trigger run", "sandbox", sandboxID, "err", err)
	}
}

func (s *Server) sessionLiveState(ctx context.Context, sandboxID, sessionID string) (string, bool, error) {
	rec, err := s.store.Sandbox(ctx, sandboxID)
	if errors.Is(err, store.ErrNotFound) || err == nil && rec.State != api.SandboxRunning {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	found, err := s.liveStatuses(ctx, sandboxID)
	if err != nil {
		return "", false, err
	}
	for _, live := range found {
		if live.SessionID == sessionID {
			return live.Status, true, nil
		}
	}
	return "", false, nil
}

func newTriggerToken() string {
	return randomURLSafe(32)
}

func triggerForkName(triggerName, runID string) string {
	suffix := "-" + runID[len(runID)-triggerForkSuffixSize:]
	base := strings.TrimRight(triggerName[:min(len(triggerName), 40-len(suffix))], "-")
	return base + suffix
}

func (s *Server) hookURL(token string) string {
	return s.cfg.BaseURL + "/hooks/" + token
}

func (s *Server) sessionURL(sandboxName, sessionID string) string {
	if sandboxName == "" || sessionID == "" {
		return ""
	}
	return s.cfg.BaseURL + "/sandboxes/" + sandboxName + "/sessions/" + sessionID
}

func (s *Server) runView(rec store.TriggerRunRecord) api.TriggerRun {
	run := rec.TriggerRun
	run.SessionURL = s.sessionURL(run.SandboxName, run.SessionID)
	return run
}

func (s *Server) publishRun(ctx context.Context, id string) {
	rec, err := s.store.TriggerRun(ctx, id)
	if err != nil {
		return
	}
	run := s.runView(rec)
	s.events.Publish(api.Event{Type: "trigger.run", TriggerRun: &run, UserID: rec.UserID})
}

func (s *Server) saveRun(ctx context.Context, run api.TriggerRun) {
	if err := s.store.UpdateTriggerRun(ctx, run); err != nil {
		s.log.Warn("could not save trigger run", "run", run.ID, "err", err)
	}
	s.publishRun(ctx, run.ID)
}

var errTriggerDisabled = failWith(http.StatusConflict, "this trigger is disabled")

func (s *Server) fireTrigger(ctx context.Context, t api.Trigger, body []byte, origin string) (api.TriggerRun, error) {
	if !t.Enabled && origin == "" {
		return api.TriggerRun{}, errTriggerDisabled
	}
	ev := parseTriggerEvent(body)
	runID := "run" + randomID(10)
	prompt := triggerPrompt(t.Prompt, ev, runID)
	if len(prompt) > sessionPromptLimit {
		return api.TriggerRun{}, failWith(http.StatusRequestEntityTooLarge, fmt.Sprintf("the prompt with this payload is %d KB; the limit is %d KB", len(prompt)>>10, sessionPromptLimit>>10))
	}
	event := eventSummary(ev)
	if origin != "" {
		event = strings.TrimSuffix(origin+" · "+event, " · ")
	}
	run := store.TriggerRunRecord{
		TriggerRun: api.TriggerRun{ID: runID, TriggerID: t.ID, TriggerName: t.Name, Status: api.TriggerRunQueued, Outcome: api.TriggerOutcomeUnknown, Event: event, CreatedAt: time.Now().UTC()},
		UserID:     t.UserID,
		Payload:    string(ev.raw),
	}
	s.triggers.fireMu.Lock()
	defer s.triggers.fireMu.Unlock()
	active, err := s.store.CountActiveTriggerRuns(ctx, t.ID)
	if err != nil {
		return api.TriggerRun{}, err
	}
	if t.Concurrency == api.TriggerConcurrencyParallel && active >= triggerParallelLimit {
		return api.TriggerRun{}, failWith(http.StatusTooManyRequests, fmt.Sprintf("this trigger already has %d active runs; try again when one finishes", active))
	}
	if t.Concurrency != api.TriggerConcurrencyParallel && active > 0 {
		return s.skipRun(ctx, run, "skipped: a run of this trigger is still active")
	}
	if origin == "" && t.MaxRunsPerDay > 0 {
		reason, err := s.dailyLimitReached(ctx, t, run.CreatedAt)
		if err != nil {
			return api.TriggerRun{}, err
		}
		if reason != "" {
			return s.skipRun(ctx, run, reason)
		}
	}
	if err := s.store.CreateTriggerRun(ctx, run); err != nil {
		return api.TriggerRun{}, err
	}
	if err := s.store.PruneTriggerRuns(ctx, t.ID, triggerRunsKept); err != nil {
		s.log.Warn("could not prune trigger runs", "trigger", t.Name, "err", err)
	}
	s.publishRun(ctx, run.ID)
	s.triggers.wg.Add(1)
	go func() {
		defer s.triggers.wg.Done()
		s.executeRun(t, run.TriggerRun, prompt)
	}()
	return run.TriggerRun, nil
}

func (s *Server) skipRun(ctx context.Context, run store.TriggerRunRecord, reason string) (api.TriggerRun, error) {
	now := time.Now().UTC()
	run.Status, run.FinishedAt = api.TriggerRunSkipped, &now
	run.Error = reason
	run.Payload = ""
	if err := s.store.CreateTriggerRun(ctx, run); err != nil {
		return api.TriggerRun{}, err
	}
	s.publishRun(ctx, run.ID)
	return run.TriggerRun, nil
}

func (s *Server) dailyLimitReached(ctx context.Context, t api.Trigger, now time.Time) (string, error) {
	started, err := s.store.TriggerRunTimesSince(ctx, t.ID, now.Add(-triggerDailyWindow))
	if err != nil || len(started) < t.MaxRunsPerDay {
		return "", err
	}
	used := len(started)
	nextSlot := started[used-t.MaxRunsPerDay].Add(triggerDailyWindow)
	runs := "runs"
	if used == 1 {
		runs = "run"
	}
	return fmt.Sprintf("skipped: this trigger already ran %d %s in the last 24 hours; the next run can start at %s UTC", used, runs, nextSlot.Format("2006-01-02 15:04")), nil
}

func (s *Server) executeRun(t api.Trigger, run api.TriggerRun, prompt string) {
	ctx, cancel := context.WithTimeout(context.Background(), triggerSetupTimeout)
	defer cancel()
	run.Status = api.TriggerRunStarting
	s.saveRun(ctx, run)
	rec, err := s.prepareRunSandbox(ctx, t, &run)
	if err == nil && !s.runActive(ctx, run.ID) {
		s.cleanupRun(ctx, t, run)
		return
	}
	if err == nil {
		var session api.ClaudeSession
		session, err = s.triggers.deps.startSession(ctx, rec, api.NewSession{Prompt: prompt, Cwd: t.Cwd, Model: t.Model})
		if err == nil && !s.runActive(ctx, run.ID) {
			s.cleanupRun(ctx, t, run)
			return
		}
		if err == nil {
			s.triggers.mu.Lock()
			if s.triggers.started == nil {
				s.triggers.started = map[string]time.Time{}
			}
			s.triggers.started[run.ID] = time.Now()
			s.triggers.mu.Unlock()
			run.SessionID = session.ID
			run.Status = api.TriggerRunRunning
			s.saveRun(ctx, run)
			return
		}
	}
	var failed setupFailure
	if errors.As(err, &failed) {
		if err := s.store.SetTriggerRunOutcome(ctx, run.ID, api.TriggerOutcomeFail, clipText(failed.log, triggerSummaryLimit)); err != nil {
			s.log.Warn("could not record the setup failure", "run", run.ID, "err", err)
		}
	}
	s.finishRun(context.Background(), t, run, api.TriggerRunFailed, err.Error())
}

type setupFailure struct {
	sandbox string
	log     string
}

func (e setupFailure) Error() string {
	return "the template's setup command failed in " + e.sandbox
}

func (s *Server) prepareRunSandbox(ctx context.Context, t api.Trigger, run *api.TriggerRun) (store.SandboxRecord, error) {
	if t.Target == api.TriggerTargetTemplate {
		return s.prepareTemplateRun(ctx, t, run)
	}
	target, err := s.store.Sandbox(ctx, t.SandboxID)
	if errors.Is(err, store.ErrNotFound) {
		return target, errors.New("the target sandbox no longer exists")
	}
	if err != nil {
		return target, err
	}
	owner, err := s.store.User(ctx, t.UserID)
	if err != nil {
		return target, fmt.Errorf("trigger owner: %w", err)
	}
	if !s.manages(ctx, principal{user: owner}, target) {
		return target, errors.New("the trigger's owner can no longer manage " + target.Name)
	}
	if t.Target == api.TriggerTargetSandbox {
		run.SandboxID, run.SandboxName = target.ID, target.Name
		s.saveRun(ctx, *run)
		if target.State != api.SandboxRunning {
			if err := s.triggers.deps.start(ctx, target); err != nil {
				return target, err
			}
		}
		return s.triggers.deps.waitReady(ctx, target.ID)
	}
	name := triggerForkName(t.Name, run.ID)
	if taken, _ := s.store.SandboxNameTaken(ctx, name); taken {
		name = s.generateName(ctx)
	}
	fork, err := s.triggers.deps.fork(ctx, target, name, owner)
	if err != nil {
		return fork, err
	}
	run.SandboxID, run.SandboxName = fork.ID, fork.Name
	s.saveRun(ctx, *run)
	return s.triggers.deps.waitReady(ctx, fork.ID)
}

func (s *Server) prepareTemplateRun(ctx context.Context, t api.Trigger, run *api.TriggerRun) (store.SandboxRecord, error) {
	tpl, err := s.store.Template(ctx, t.TemplateID)
	if errors.Is(err, store.ErrNotFound) {
		return store.SandboxRecord{}, errors.New("the template no longer exists")
	}
	if err != nil {
		return store.SandboxRecord{}, err
	}
	owner, err := s.store.User(ctx, t.UserID)
	if err != nil {
		return store.SandboxRecord{}, fmt.Errorf("trigger owner: %w", err)
	}
	if tpl.UserID != owner.ID && !owner.Admin {
		return store.SandboxRecord{}, errors.New("the trigger's owner can no longer use template " + tpl.Name)
	}
	name := triggerForkName(t.Name, run.ID)
	if taken, _ := s.store.SandboxNameTaken(ctx, name); taken {
		name = s.generateName(ctx)
	}
	created, err := s.triggers.deps.fromTemplate(ctx, tpl, name, owner)
	if err != nil {
		return created, err
	}
	run.SandboxID, run.SandboxName, run.TemplateVersion = created.ID, created.Name, created.TemplateVersion
	s.saveRun(ctx, *run)
	if _, err := s.triggers.deps.waitReady(ctx, created.ID); err != nil {
		return created, err
	}
	rec, err := s.triggers.deps.waitSetup(ctx, created.ID)
	if err != nil {
		return rec, err
	}
	if rec.Setup != nil && rec.Setup.State == api.SetupFailed {
		return rec, setupFailure{sandbox: rec.Name, log: rec.Setup.Log}
	}
	return rec, nil
}

func cleanupAction(t api.Trigger, run api.TriggerRun) string {
	if t.Target != api.TriggerTargetFork && t.Target != api.TriggerTargetTemplate || run.SandboxID == "" || run.SandboxID == t.SandboxID {
		return ""
	}
	switch {
	case t.Cleanup == api.TriggerCleanupKeep:
		return ""
	case t.Cleanup == api.TriggerCleanupDelete, run.Status == api.TriggerRunFailed && run.SessionID == "":
		return api.TriggerCleanupDelete
	}
	return api.TriggerCleanupStop
}

func (s *Server) finishRun(ctx context.Context, t api.Trigger, run api.TriggerRun, status api.TriggerRunStatus, errMsg string) {
	now := time.Now().UTC()
	run.Status, run.Error, run.FinishedAt = status, errMsg, &now
	s.saveRun(ctx, run)
	s.triggers.mu.Lock()
	delete(s.triggers.busy, run.ID)
	delete(s.triggers.started, run.ID)
	s.triggers.mu.Unlock()
	s.cleanupRun(ctx, t, run)
}

func (s *Server) runActive(ctx context.Context, runID string) bool {
	rec, err := s.store.TriggerRun(ctx, runID)
	return err == nil && !rec.Status.Done()
}

func (s *Server) cleanupRun(ctx context.Context, t api.Trigger, run api.TriggerRun) {
	action := cleanupAction(t, run)
	if action == "" {
		return
	}
	job := pendingCleanup{action: action, runID: run.ID, sandbox: run.SandboxID, since: time.Now()}
	if err := s.applyCleanup(ctx, job); err != nil {
		s.log.Warn("trigger cleanup failed; retrying", "run", run.ID, "sandbox", run.SandboxName, "err", err)
		s.triggers.mu.Lock()
		if s.triggers.cleanups == nil {
			s.triggers.cleanups = map[string]pendingCleanup{}
		}
		s.triggers.cleanups[job.sandbox] = job
		s.triggers.mu.Unlock()
	}
}

func (s *Server) applyCleanup(ctx context.Context, job pendingCleanup) error {
	var err error
	switch job.action {
	case api.TriggerCleanupStop:
		err = s.triggers.deps.stop(ctx, job.sandbox)
	case api.TriggerCleanupDelete:
		err = s.triggers.deps.remove(ctx, job.sandbox)
	}
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	return err
}

func (s *Server) retryCleanups(ctx context.Context) {
	s.triggers.mu.Lock()
	jobs := make([]pendingCleanup, 0, len(s.triggers.cleanups))
	for _, job := range s.triggers.cleanups {
		jobs = append(jobs, job)
	}
	s.triggers.mu.Unlock()
	for _, job := range jobs {
		err := s.applyCleanup(ctx, job)
		if err != nil && time.Since(job.since) < triggerCleanupRetry {
			continue
		}
		if err != nil {
			s.log.Error("gave up cleaning up after a trigger run", "run", job.runID, "sandbox", job.sandbox, "err", err)
		}
		s.triggers.mu.Lock()
		delete(s.triggers.cleanups, job.sandbox)
		s.triggers.mu.Unlock()
	}
}

type runVerdict int

const (
	runContinues runVerdict = iota
	runFinished
	runTimedOut
	runLost
)

func judgeRun(run api.TriggerRun, status string, live, sawBusy bool, sessionStarted, now time.Time) runVerdict {
	if now.Sub(run.CreatedAt) > triggerRunTimeout {
		return runTimedOut
	}
	if run.Status != api.TriggerRunRunning {
		if now.Sub(run.CreatedAt) > triggerSetupTimeout+time.Minute {
			return runLost
		}
		return runContinues
	}
	settled := sawBusy || now.Sub(sessionStarted) > triggerSessionGrace
	switch {
	case live && status == "idle" && settled:
		return runFinished
	case !live && settled:
		return runFinished
	}
	return runContinues
}

func (s *Server) endActiveRuns(ctx context.Context, t api.Trigger) {
	runs, err := s.store.ActiveTriggerRuns(ctx)
	if err != nil {
		return
	}
	for _, rec := range runs {
		if rec.TriggerID == t.ID {
			s.finishRun(ctx, t, rec.TriggerRun, api.TriggerRunFailed, "the trigger was deleted")
		}
	}
}

func unreportedReason(run api.TriggerRun, live bool) string {
	if run.Outcome == api.TriggerOutcomePass || run.Outcome == api.TriggerOutcomeFail {
		return ""
	}
	if live {
		return "Claude finished without reporting pass or fail"
	}
	return "the Claude session or its sandbox went away before Claude reported pass or fail"
}

func (s *Server) checkTriggerRuns(ctx context.Context) {
	s.retryCleanups(ctx)
	runs, err := s.store.ActiveTriggerRuns(ctx)
	if err != nil {
		return
	}
	for _, rec := range runs {
		run := rec.TriggerRun
		status, live := "", false
		if run.Status == api.TriggerRunRunning {
			status, live, err = s.triggers.deps.sessionState(ctx, run.SandboxID, run.SessionID)
			if err != nil && time.Since(run.CreatedAt) <= triggerRunTimeout {
				continue
			}
		}
		s.triggers.mu.Lock()
		if status == "busy" {
			if s.triggers.busy == nil {
				s.triggers.busy = map[string]bool{}
			}
			s.triggers.busy[run.ID] = true
		}
		sawBusy := s.triggers.busy[run.ID]
		started, known := s.triggers.started[run.ID]
		s.triggers.mu.Unlock()
		if !known {
			started = run.CreatedAt
		}
		verdict := judgeRun(run, status, live, sawBusy, started, time.Now())
		if verdict == runContinues {
			continue
		}
		t, err := s.store.Trigger(ctx, run.TriggerID)
		if err != nil {
			continue
		}
		switch verdict {
		case runFinished:
			s.finishRun(ctx, t, run, api.TriggerRunFinished, unreportedReason(run, live))
		case runTimedOut:
			s.finishRun(ctx, t, run, api.TriggerRunFailed, "timed out after "+triggerRunTimeout.String())
		case runLost:
			s.finishRun(ctx, t, run, api.TriggerRunFailed, "the run stopped while it was starting, most likely because the båt server restarted")
		}
	}
}

func (s *Server) reportTriggerRun(ctx context.Context, sandboxID string, req api.TriggerReport) (api.TriggerRun, error) {
	if req.Outcome != api.TriggerOutcomePass && req.Outcome != api.TriggerOutcomeFail {
		return api.TriggerRun{}, failWith(http.StatusBadRequest, "outcome must be pass or fail")
	}
	var rec store.TriggerRunRecord
	var err error
	if req.Run != "" {
		rec, err = s.store.TriggerRun(ctx, req.Run)
	} else {
		rec, err = s.latestRunIn(ctx, sandboxID)
	}
	if err != nil || rec.SandboxID != sandboxID || rec.Status == api.TriggerRunSkipped {
		return api.TriggerRun{}, failWith(http.StatusNotFound, "no triggered run in this sandbox matches")
	}
	if rec.Status.Done() {
		return api.TriggerRun{}, failWith(http.StatusConflict, "this run has already ended, so its result can no longer change")
	}
	summary := clipText(strings.TrimSpace(req.Summary), triggerSummaryLimit)
	if err := s.store.SetTriggerRunOutcome(ctx, rec.ID, req.Outcome, summary); err != nil {
		return api.TriggerRun{}, err
	}
	s.publishRun(ctx, rec.ID)
	rec.Outcome, rec.Summary = req.Outcome, summary
	return s.runView(rec), nil
}

func (s *Server) latestRunIn(ctx context.Context, sandboxID string) (store.TriggerRunRecord, error) {
	runs, err := s.store.ActiveTriggerRuns(ctx)
	if err != nil {
		return store.TriggerRunRecord{}, err
	}
	for i := len(runs) - 1; i >= 0; i-- {
		if runs[i].SandboxID == sandboxID {
			return runs[i], nil
		}
	}
	return store.TriggerRunRecord{}, store.ErrNotFound
}
