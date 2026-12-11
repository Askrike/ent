package server

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/cronexpr"
	"github.com/anforsm/bat.dev/internal/schedule"
	"github.com/anforsm/bat.dev/internal/store"
)

const (
	clockMaxSleep     = 30 * time.Second
	clockBatch        = 50
	watchdogEvery     = time.Minute
	stuckTriggerAfter = 2 * time.Minute
	stalledQueueAfter = time.Minute
	dedupKeepFor      = 7 * 24 * time.Hour
	housekeepingEvery = time.Hour
	routineRunsToKeep = 500
)

type routineClock struct {
	mu        sync.Mutex
	lastTick  time.Time
	stuck     []string
	poke      chan struct{}
	lastSweep time.Time
}

func newRoutineClock() *routineClock {
	return &routineClock{poke: make(chan struct{}, 1)}
}

func (s *Server) clockPoke() {
	select {
	case s.clock.poke <- struct{}{}:
	default:
	}
}

func (s *Server) runClock(ctx context.Context) {
	s.mailboxRecovery(ctx)
	watchdog := time.NewTicker(watchdogEvery)
	defer watchdog.Stop()
	s.watchdog(ctx)
	for {
		now := time.Now().UTC()
		s.clockTick(ctx, now)
		sleep := clockMaxSleep
		if next, err := s.store.NextTriggerAt(ctx); err == nil && next != nil {
			sleep = min(max(time.Until(*next), 50*time.Millisecond), clockMaxSleep)
		}
		timer := time.NewTimer(sleep)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-s.clock.poke:
		case <-watchdog.C:
			s.watchdog(ctx)
		case <-timer.C:
		}
		timer.Stop()
	}
}

func (s *Server) clockTick(ctx context.Context, now time.Time) {
	s.clock.mu.Lock()
	s.clock.lastTick = now
	s.clock.mu.Unlock()
	due, err := s.store.DueTriggers(ctx, now, clockBatch)
	if err != nil {
		s.log.Warn("routine clock: due triggers", "err", err)
		return
	}
	for _, t := range due {
		if err := s.fireTrigger(ctx, t, now); err != nil {
			s.log.Warn("routine clock: trigger", "trigger", t.ID, "routine", t.RoutineID, "err", err)
		}
	}
	if len(due) == clockBatch {
		s.clockPoke()
	}
}

func triggerStep(t store.TriggerRecord, loc *time.Location) func(time.Time) time.Time {
	switch t.Kind {
	case api.TriggerCron:
		expr, err := cronexpr.Parse(t.Spec.Cron)
		if err != nil {
			return nil
		}
		return func(at time.Time) time.Time { return expr.NextIn(at, loc) }
	case api.TriggerInterval:
		d, err := schedule.ParseEvery(t.Spec.Every)
		if err != nil || d <= 0 {
			return nil
		}
		return func(at time.Time) time.Time { return at.Add(d) }
	}
	return nil
}

func (s *Server) fireTrigger(ctx context.Context, t store.TriggerRecord, now time.Time) error {
	rec, err := s.store.Routine(ctx, t.RoutineID)
	if err != nil {
		_, err := s.store.AdvanceTrigger(ctx, t.ID, t.NextFireAt, nil, now)
		return err
	}
	loc := routineLocation(rec.Timezone)
	if rec.Status == api.RoutineActive && rec.ExpiresAt != nil && !now.Before(*rec.ExpiresAt) {
		s.store.SetRoutineStatus(ctx, rec.ID, api.RoutineExpired, "")
		s.publishRoutine(ctx, rec.ID)
		rec.Status = api.RoutineExpired
	}
	if t.Kind == api.TriggerOnce {
		if rec.Status == api.RoutineActive {
			slot := *t.NextFireAt
			if _, _, err := s.admit(ctx, store.Admission{Run: store.RunRecord{ID: newRunID(), RoutineID: rec.ID, TriggerID: t.ID, DedupKey: slot.UTC().Format(time.RFC3339), ScheduledFor: &slot, Prompt: runPrompt(rec, "")}, Now: now}); err != nil {
				return err
			}
		}
		_, err := s.store.AdvanceTrigger(ctx, t.ID, t.NextFireAt, nil, now)
		return err
	}
	step := triggerStep(t, loc)
	if step == nil {
		_, err := s.store.AdvanceTrigger(ctx, t.ID, t.NextFireAt, nil, now)
		return err
	}
	if rec.Status != api.RoutineActive {
		var next *time.Time
		if rec.Status == api.RoutinePaused || rec.Status == api.RoutineSuggested {
			n := step(now).UTC()
			next = &n
		}
		_, err := s.store.AdvanceTrigger(ctx, t.ID, t.NextFireAt, next, now)
		return err
	}
	window, _ := parseDur(rec.Policy.CatchupWindow, defaultCatchupWindow)
	plan := schedule.PlanDue(*t.NextFireAt, now, step, schedule.Catchup(rec.Policy.Catchup), window)
	var missed *store.RunRecord
	if plan.MissedCount > 0 {
		last := plan.LastMissed.UTC()
		count := fmt.Sprint(plan.MissedCount)
		if plan.MissedTruncated {
			count = "over " + count
		}
		missed = &store.RunRecord{ID: newRunID(), RoutineID: rec.ID, TriggerID: t.ID, DedupKey: "missed:" + last.Format(time.RFC3339), ScheduledFor: &last, Reason: count + " scheduled runs were missed while båt was down"}
		if plan.MissedCount == 1 {
			missed.Reason = "missed while båt was down"
		}
	}
	for i, slot := range plan.Fire {
		slot := slot.UTC()
		a := store.Admission{Run: store.RunRecord{ID: newRunID(), RoutineID: rec.ID, TriggerID: t.ID, DedupKey: slot.Format(time.RFC3339), ScheduledFor: &slot, Prompt: runPrompt(rec, "")}, Now: now}
		if i == 0 {
			a.Missed = missed
		}
		if _, _, err := s.admit(ctx, a); err != nil {
			return err
		}
	}
	if len(plan.Fire) == 0 && missed != nil {
		missed.CreatedAt = now
		if err := s.store.InsertMissedRun(ctx, *missed); err != nil {
			return err
		}
		s.publishRun(ctx, missed.ID)
		s.publishRoutine(ctx, rec.ID)
	}
	var next *time.Time
	if !plan.Next.IsZero() {
		n := plan.Next.UTC()
		next = &n
	}
	_, err = s.store.AdvanceTrigger(ctx, t.ID, t.NextFireAt, next, now)
	return err
}

func (s *Server) watchdog(ctx context.Context) {
	now := time.Now().UTC()
	stuck, _ := s.store.StuckTriggers(ctx, now.Add(-stuckTriggerAfter))
	var names []string
	for _, t := range stuck {
		names = append(names, t.RoutineID+"/"+t.ID)
	}
	s.clock.mu.Lock()
	s.clock.stuck = names
	sweep := now.Sub(s.clock.lastSweep) > housekeepingEvery
	if sweep {
		s.clock.lastSweep = now
	}
	s.clock.mu.Unlock()
	if len(names) > 0 {
		s.log.Warn("routine clock: triggers are overdue", "triggers", names)
		s.clockPoke()
	}
	if routines, err := s.store.StalledQueuedRoutines(ctx, now.Add(-stalledQueueAfter)); err == nil {
		for _, id := range routines {
			if promoted, err := s.store.PromoteQueued(ctx, id, now); err == nil && promoted != "" {
				s.publishRun(ctx, promoted)
				s.jobs.wake()
			}
		}
	}
	if expired, err := s.store.ExpiredMessages(ctx, now); err == nil {
		for _, m := range expired {
			s.expireMessage(ctx, m)
		}
	}
	if active, err := s.store.Routines(ctx, `WHERE r.status = 'active' AND r.expires_at IS NOT NULL AND r.expires_at <= ?`, now.Unix()); err == nil {
		for _, rec := range active {
			s.store.SetRoutineStatus(ctx, rec.ID, api.RoutineExpired, "")
			s.publishRoutine(ctx, rec.ID)
		}
	}
	if sweep {
		s.store.DedupSweep(ctx, now.Add(-dedupKeepFor))
		if all, err := s.store.Routines(ctx, ""); err == nil {
			for _, rec := range all {
				s.store.PruneRuns(ctx, rec.ID, routineRunsToKeep)
			}
		}
	}
}
