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
)

type triggerDeps struct {
	fork         func(ctx context.Context, src store.SandboxRecord, name string, owner api.User) (store.SandboxRecord, error)
	start        func(ctx context.Context, rec store.SandboxRecord) error
	waitReady    func(ctx context.Context, id string) (store.SandboxRecord, error)
	startSession func(ctx context.Context, rec store.SandboxRecord, req api.NewSession) (api.ClaudeSession, error)
	sessionState func(ctx context.Context, sandboxID, sessionID string) (string, bool, error)
	stop         func(ctx context.Context, sandboxID string) error
	remove       func(ctx context.Context, sandboxID string) error
}

type triggerEngine struct {
	deps    triggerDeps
	fireMu  sync.Mutex
	mu      sync.Mutex
	busy    map[string]bool
	started map[string]time.Time
	wg      sync.WaitGroup
}

func (s *Server) defaultTriggerDeps() triggerDeps {
	return triggerDeps{
		fork: func(ctx context.Context, src store.SandboxRecord, name string, owner api.User) (store.SandboxRecord, error) {
			return s.forkSandbox(ctx, src, name, owner, "")
		},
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
	event := eventSummary(ev)
	if origin != "" {
		event = strings.TrimSuffix(origin+" · "+event, " · ")
	}
	run := store.TriggerRunRecord{
		TriggerRun: api.TriggerRun{ID: "run" + randomID(10), TriggerID: t.ID, TriggerName: t.Name, Status: api.TriggerRunQueued, Outcome: api.TriggerOutcomeUnknown, Event: event, CreatedAt: time.Now().UTC()},
		UserID:     t.UserID,
		Payload:    string(ev.raw),
	}
	s.triggers.fireMu.Lock()
	defer s.triggers.fireMu.Unlock()
	if t.Concurrency != api.TriggerConcurrencyParallel {
		active, err := s.store.CountActiveTriggerRuns(ctx, t.ID)
		if err != nil {
			return api.TriggerRun{}, err
		}
		if active > 0 {
			now := time.Now().UTC()
			run.Status, run.FinishedAt = api.TriggerRunSkipped, &now
			run.Error = "skipped: a run of this trigger is still active"
			if err := s.store.CreateTriggerRun(ctx, run); err != nil {
				return api.TriggerRun{}, err
			}
			s.publishRun(ctx, run.ID)
			return run.TriggerRun, nil
		}
	}
	if err := s.store.CreateTriggerRun(ctx, run); err != nil {
		return api.TriggerRun{}, err
	}
	s.publishRun(ctx, run.ID)
	s.triggers.wg.Add(1)
	go func() {
		defer s.triggers.wg.Done()
		s.executeRun(t, run.TriggerRun, triggerPrompt(t.Prompt, ev, run.ID))
	}()
	return run.TriggerRun, nil
}

func (s *Server) executeRun(t api.Trigger, run api.TriggerRun, prompt string) {
	ctx, cancel := context.WithTimeout(context.Background(), triggerSetupTimeout)
	defer cancel()
	run.Status = api.TriggerRunStarting
	s.saveRun(ctx, run)
	rec, err := s.prepareRunSandbox(ctx, t, &run)
	if err == nil {
		var session api.ClaudeSession
		session, err = s.triggers.deps.startSession(ctx, rec, api.NewSession{Prompt: prompt, Cwd: t.Cwd, Model: t.Model})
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
	s.finishRun(context.Background(), t, run, api.TriggerRunFailed, err.Error())
}

func (s *Server) prepareRunSandbox(ctx context.Context, t api.Trigger, run *api.TriggerRun) (store.SandboxRecord, error) {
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

func cleanupAction(t api.Trigger, run api.TriggerRun) string {
	if t.Target != api.TriggerTargetFork || run.SandboxID == "" || run.SandboxID == t.SandboxID {
		return ""
	}
	switch t.Cleanup {
	case api.TriggerCleanupKeep:
		return ""
	case api.TriggerCleanupDelete:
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
	var err error
	switch cleanupAction(t, run) {
	case api.TriggerCleanupStop:
		err = s.triggers.deps.stop(ctx, run.SandboxID)
	case api.TriggerCleanupDelete:
		err = s.triggers.deps.remove(ctx, run.SandboxID)
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.log.Warn("trigger cleanup failed", "run", run.ID, "sandbox", run.SandboxName, "err", err)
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
			t = api.Trigger{ID: run.TriggerID}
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
