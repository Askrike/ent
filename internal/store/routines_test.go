package store

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func testRoutine(t *testing.T, st *Store, id, overlap string, maxRuns int, triggers ...TriggerRecord) {
	t.Helper()
	if len(triggers) == 0 {
		triggers = []TriggerRecord{{ID: id + "-t", Kind: api.TriggerCron, Spec: TriggerSpec{Cron: "0 * * * *"}, Enabled: true}}
	}
	r := RoutineRecord{ID: id, UserID: "u1", Name: id, Prompt: "p", Status: api.RoutineActive, Action: api.ActionStart, Policy: api.Policy{Overlap: overlap, MaxRunsPerDay: maxRuns}, Timezone: "UTC", CreatedBy: "user"}
	if err := st.CreateRoutine(context.Background(), r, triggers); err != nil {
		t.Fatal(err)
	}
}

func admit(t *testing.T, st *Store, routine, key string, now time.Time) RunRecord {
	t.Helper()
	run, _, err := st.AdmitRun(context.Background(), Admission{Run: RunRecord{ID: routine + "-" + key, RoutineID: routine, TriggerID: routine + "-t", DedupKey: key, Prompt: "p"}, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func TestAdmissionSkipQueueAndParallel(t *testing.T) {
	st := openTestStore(t)
	now := time.Now().UTC()
	testRoutine(t, st, "skip", "skip", 0)
	testRoutine(t, st, "queue", "queue", 0)
	testRoutine(t, st, "par", "parallel", 0)
	if r := admit(t, st, "skip", "a", now); r.Status != api.RunStarting {
		t.Fatalf("first run %s", r.Status)
	}
	if r := admit(t, st, "skip", "b", now); r.Status != api.RunSkipped || r.Reason != "the previous run is still going" {
		t.Fatalf("overlapping run %s %q", r.Status, r.Reason)
	}
	if again := admit(t, st, "skip", "a", now); again.ID != "skip-a" || again.Status != api.RunStarting {
		t.Fatalf("same dedup key made a new run: %+v", again)
	}
	admit(t, st, "queue", "a", now)
	q1 := admit(t, st, "queue", "b", now)
	q2 := admit(t, st, "queue", "c", now)
	if q1.Status != api.RunQueued || q2.Status != api.RunQueued {
		t.Fatalf("queue: %s %s", q1.Status, q2.Status)
	}
	if replaced, _ := st.Run(context.Background(), q1.ID); replaced.Status != api.RunSkipped || replaced.Reason != "replaced by a newer run" {
		t.Fatalf("older queued run not replaced: %+v", replaced)
	}
	_, promoted, err := st.LeaveActive(context.Background(), "queue-a", RunExit{Status: api.RunSucceeded, Now: now})
	if err != nil || promoted != q2.ID {
		t.Fatalf("promoted %q, %v", promoted, err)
	}
	for i := range parallelRunLimit {
		if r := admit(t, st, "par", fmt.Sprint(i), now); r.Status != api.RunStarting {
			t.Fatalf("parallel run %d: %s", i, r.Status)
		}
	}
	if r := admit(t, st, "par", "x", now); r.Status != api.RunSkipped {
		t.Fatalf("sixth parallel run %s", r.Status)
	}
	stats, _ := st.JobStats(context.Background(), now)
	if stats.Total != 1+2+parallelRunLimit {
		t.Fatalf("run.start jobs = %d", stats.Total)
	}
}

func TestAdmissionDailyCapAndPause(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	testRoutine(t, st, "cap", "parallel", 2)
	admit(t, st, "cap", "a", now)
	admit(t, st, "cap", "b", now)
	if r := admit(t, st, "cap", "c", now); r.Status != api.RunSkipped || r.Reason != "daily cap of 2 runs reached" {
		t.Fatalf("cap: %s %q", r.Status, r.Reason)
	}
	manual, _, _ := st.AdmitRun(ctx, Admission{Run: RunRecord{ID: "m", RoutineID: "cap", TriggerID: "manual", DedupKey: "manual:1", Prompt: "p"}, Manual: true, Now: now})
	if manual.Status != api.RunStarting {
		t.Fatalf("manual run over the cap: %s", manual.Status)
	}
	st.SetRoutineStatus(ctx, "cap", api.RoutinePaused, "")
	if r := admit(t, st, "cap", "d", now.Add(25*time.Hour)); r.Status != api.RunSkipped || r.Reason != "the routine is paused" {
		t.Fatalf("paused: %s %q", r.Status, r.Reason)
	}
}

func TestLeaveActiveEndsOneShotsAndPausesAfterFailures(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	at := now.Add(-time.Minute)
	testRoutine(t, st, "once", "skip", 0, TriggerRecord{ID: "once-t", Kind: api.TriggerOnce, Spec: TriggerSpec{At: &at}, NextFireAt: &at, Enabled: true})
	admit(t, st, "once", "slot", now)
	st.AdvanceTrigger(ctx, "once-t", &at, nil, now)
	if _, _, err := st.LeaveActive(ctx, "once-slot", RunExit{Status: api.RunSucceeded, Summary: "done", Now: now}); err != nil {
		t.Fatal(err)
	}
	if r, _ := st.Routine(ctx, "once"); r.Status != api.RoutineDone {
		t.Fatalf("one-shot routine is %s", r.Status)
	}
	if again, _, _ := st.LeaveActive(ctx, "once-slot", RunExit{Status: api.RunFailed, Now: now}); again.Status != api.RunSucceeded {
		t.Fatal("a finished run left active twice")
	}
	testRoutine(t, st, "flaky", "skip", 0)
	for i := range 3 {
		admit(t, st, "flaky", fmt.Sprint(i), now)
		st.LeaveActive(ctx, fmt.Sprintf("flaky-%d", i), RunExit{Status: api.RunFailed, AgentFailure: true, PauseAfter: 3, Now: now})
	}
	if r, _ := st.Routine(ctx, "flaky"); r.Status != api.RoutinePaused || r.StatusReason == "" {
		t.Fatalf("flaky routine is %s %q", r.Status, r.StatusReason)
	}
}

func TestConcurrentAdmissionStartsOneRun(t *testing.T) {
	dir := t.TempDir()
	a, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	testRoutine(t, a, "race", "skip", 0)
	now := time.Now().UTC()
	var wg sync.WaitGroup
	var mu sync.Mutex
	started := 0
	for i := range 40 {
		st := a
		if i%2 == 1 {
			st = b
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, _, err := st.AdmitRun(context.Background(), Admission{Run: RunRecord{ID: fmt.Sprint("r", i), RoutineID: "race", TriggerID: "race-t", DedupKey: fmt.Sprint(i), Prompt: "p"}, Now: now})
			if err != nil {
				t.Error(err)
				return
			}
			if r.Status == api.RunStarting {
				mu.Lock()
				started++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if started != 1 {
		t.Fatalf("%d runs started under skip", started)
	}
}

func TestRunByHandLeavesRoutineWithoutTriggersActive(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	testRoutine(t, st, "manual", "skip", 0)
	if _, _, err := st.AdmitRun(ctx, Admission{Run: RunRecord{ID: "manual-run", RoutineID: "manual", DedupKey: "hand", Prompt: "p"}, Manual: true, Now: now}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.LeaveActive(ctx, "manual-run", RunExit{Status: api.RunSucceeded, Summary: "ok", Now: now}); err != nil {
		t.Fatal(err)
	}
	if r, _ := st.Routine(ctx, "manual"); r.Status != api.RoutineActive {
		t.Fatalf("a routine run by hand ended up %s", r.Status)
	}
}

func TestLastRunIgnoresSkippedRunsWhileThereAreOthers(t *testing.T) {
	st := openTestStore(t)
	now := time.Now().UTC()
	testRoutine(t, st, "last", "skip", 0)
	admit(t, st, "last", "a", now)
	admit(t, st, "last", "b", now.Add(time.Second))
	if last, err := st.LastRun(context.Background(), "last"); err != nil || last.ID != "last-a" {
		t.Fatalf("last run %+v, %v", last, err)
	}
}

func TestDeliveredFirstMessageClearsTheStartingDetail(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	if err := st.CreateUser(ctx, api.User{ID: "u1", Login: "alice"}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateSandbox(ctx, SandboxRecord{Sandbox: api.Sandbox{ID: "sb1", Name: "work", State: api.SandboxRunning, CreatedAt: time.Now(), UserID: "u1"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnsureSession(ctx, SessionRecord{ID: "sess1", ClaudeID: "c1", UserID: "u1", SandboxID: "sb1"}); err != nil {
		t.Fatal(err)
	}
	testRoutine(t, st, "rt", "skip", 0)
	run, _, err := st.AdmitRun(ctx, Admission{Run: RunRecord{ID: "run1", RoutineID: "rt", TriggerID: "manual", DedupKey: "manual:1", Prompt: "p"}, Manual: true, Now: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetRunDetail(ctx, run.ID, "starting Claude in work"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	m := MessageRecord{Message: api.Message{ID: "msg1", SessionKey: "sess1", ClaudeID: "c1", Source: "routine", Kind: api.KindRoutine, Text: "p", Mode: api.DeliverQueue, RunID: run.ID, Status: api.MessageDelivered, CreatedAt: now, DeliveredAt: &now}, UserID: "u1"}
	if _, err := st.InsertMessageForRun(ctx, run.ID, m); err != nil {
		t.Fatal(err)
	}
	saved, _ := st.Run(ctx, run.ID)
	if saved.Status != api.RunRunning || saved.StateDetail != "" || saved.SessionID != "sess1" {
		t.Fatalf("status %s detail %q session %q", saved.Status, saved.StateDetail, saved.SessionID)
	}
}

func TestRoutinesCreatedInTheSameSecondListNewestFirst(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 21, 1, 54, 33, 0, time.UTC)
	for _, id := range []string{"zeta", "alpha", "mid", "beta"} {
		r := RoutineRecord{ID: id, UserID: "u1", Name: id, Prompt: "p", Status: api.RoutineActive, Action: api.ActionStart, Timezone: "UTC", CreatedBy: "user", CreatedAt: at}
		if err := st.CreateRoutine(ctx, r, nil); err != nil {
			t.Fatal(err)
		}
	}
	for range 5 {
		list, err := st.UserRoutines(ctx, "u1")
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, r := range list {
			names = append(names, r.Name)
		}
		if strings.Join(names, ",") != "beta,mid,alpha,zeta" {
			t.Fatalf("routines listed as %v", names)
		}
	}
}
