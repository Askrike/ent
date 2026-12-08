package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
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

func testTrigger(id, userID, name string) api.Trigger {
	return api.Trigger{ID: id, UserID: userID, Name: name, Source: api.TriggerSourceWebhook, Target: api.TriggerTargetFork, SandboxID: "sbgolden", Prompt: "test {{sha}}", Cleanup: api.TriggerCleanupStop, Concurrency: api.TriggerConcurrencySkip, Enabled: true, CreatedAt: time.Now().UTC()}
}

func TestTriggerCrud(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	if err := st.CreateTrigger(ctx, testTrigger("tr1", "u1", "qa"), "hash1"); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateTrigger(ctx, testTrigger("tr2", "u1", "qa"), "hash2"); err == nil {
		t.Fatal("a second trigger with the same name for the same user was accepted")
	}
	if err := st.CreateTrigger(ctx, testTrigger("tr3", "u2", "qa"), "hash3"); err != nil {
		t.Fatalf("another user could not reuse the name: %v", err)
	}
	got, err := st.TriggerByTokenHash(ctx, "hash1")
	if err != nil || got.ID != "tr1" || !got.Enabled || got.Prompt != "test {{sha}}" {
		t.Fatalf("by hash: %+v %v", got, err)
	}
	if _, err := st.TriggerByTokenHash(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown hash: %v", err)
	}
	if got, err := st.TriggerByName(ctx, "u2", "qa"); err != nil || got.ID != "tr3" {
		t.Fatalf("by name: %+v %v", got, err)
	}
	got.Enabled = false
	got.Prompt = "changed"
	got.ID = "tr1"
	if err := st.UpdateTrigger(ctx, got); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.Trigger(ctx, "tr1"); got.Enabled || got.Prompt != "changed" {
		t.Fatalf("update lost: %+v", got)
	}
	if err := st.SetTriggerToken(ctx, "tr1", "rotated"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.TriggerByTokenHash(ctx, "hash1"); !errors.Is(err, ErrNotFound) {
		t.Fatal("the old token still works after rotation")
	}
	if mine, _ := st.ListTriggers(ctx, "u1"); len(mine) != 1 {
		t.Fatalf("u1 sees %d triggers", len(mine))
	}
	if all, _ := st.ListTriggers(ctx, ""); len(all) != 2 {
		t.Fatalf("all: %d", len(all))
	}
}

func TestTriggerRunsAreNewestFirstAndCountActive(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	st.CreateTrigger(ctx, testTrigger("tr1", "u1", "qa"), "hash1")
	base := time.Now().UTC().Truncate(time.Second)
	for i, status := range []api.TriggerRunStatus{api.TriggerRunFinished, api.TriggerRunRunning, api.TriggerRunSkipped} {
		run := TriggerRunRecord{TriggerRun: api.TriggerRun{ID: "run" + string(rune('a'+i)), TriggerID: "tr1", Status: status, CreatedAt: base.Add(time.Duration(i) * time.Second)}, Payload: strings.Repeat("x", TriggerPayloadLimit+10)}
		if err := st.CreateTriggerRun(ctx, run); err != nil {
			t.Fatal(err)
		}
	}
	runs, err := st.TriggerRuns(ctx, "tr1", 50)
	if err != nil || len(runs) != 3 || runs[0].ID != "runc" || runs[0].TriggerName != "qa" || runs[0].UserID != "u1" {
		t.Fatalf("runs %+v %v", runs, err)
	}
	if len(runs[0].Payload) != TriggerPayloadLimit {
		t.Fatalf("payload kept %d bytes", len(runs[0].Payload))
	}
	if runs[0].Outcome != api.TriggerOutcomeUnknown {
		t.Fatalf("default outcome %q", runs[0].Outcome)
	}
	if n, _ := st.CountActiveTriggerRuns(ctx, "tr1"); n != 1 {
		t.Fatalf("active %d", n)
	}
	if tr, _ := st.Trigger(ctx, "tr1"); tr.LastRunAt == nil || !tr.LastRunAt.Equal(base.Add(2*time.Second)) {
		t.Fatalf("last run at %v", tr.LastRunAt)
	}
	run := runs[1].TriggerRun
	now := time.Now().UTC()
	if err := st.SetTriggerRunOutcome(ctx, run.ID, api.TriggerOutcomePass, "all good"); err != nil {
		t.Fatal(err)
	}
	run.Status, run.FinishedAt = api.TriggerRunFinished, &now
	if err := st.UpdateTriggerRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	if active, _ := st.ActiveTriggerRuns(ctx); len(active) != 0 {
		t.Fatalf("active after finish: %+v", active)
	}
	if got, _ := st.TriggerRun(ctx, run.ID); got.Outcome != api.TriggerOutcomePass || got.Summary != "all good" || got.FinishedAt == nil {
		t.Fatalf("update lost: %+v", got)
	}
}

func TestTriggersGoWithTheirUser(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	st.CreateTrigger(ctx, testTrigger("tr1", "u1", "qa"), "hash1")
	st.CreateTrigger(ctx, testTrigger("tr2", "u2", "qa"), "hash2")
	st.CreateTriggerRun(ctx, TriggerRunRecord{TriggerRun: api.TriggerRun{ID: "run1", TriggerID: "tr1", Status: api.TriggerRunRunning, CreatedAt: time.Now()}})
	st.CreateTriggerRun(ctx, TriggerRunRecord{TriggerRun: api.TriggerRun{ID: "run2", TriggerID: "tr2", Status: api.TriggerRunRunning, CreatedAt: time.Now()}})
	if err := st.DeleteUser(ctx, "u1"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Trigger(ctx, "tr1"); !errors.Is(err, ErrNotFound) {
		t.Fatal("trigger of a deleted user survived")
	}
	if _, err := st.TriggerRun(ctx, "run1"); !errors.Is(err, ErrNotFound) {
		t.Fatal("run of a deleted user survived")
	}
	if _, err := st.TriggerRun(ctx, "run2"); err != nil {
		t.Fatal("another user's run was removed")
	}
	if err := st.DeleteTrigger(ctx, "tr2"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.TriggerRun(ctx, "run2"); !errors.Is(err, ErrNotFound) {
		t.Fatal("run of a deleted trigger survived")
	}
	if err := st.DeleteTrigger(ctx, "tr2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleting twice: %v", err)
	}
}
