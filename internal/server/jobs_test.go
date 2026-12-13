package server

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anforsm/bat.dev/internal/store"
)

func TestJobRunnerCompletesRetriesAndWaits(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	r := newJobRunner(st)
	var done, flaky, waited atomic.Int32
	r.handle("ok", 0, func(ctx context.Context, payload []byte) (jobOutcome, error) {
		done.Add(1)
		return jobDone(), nil
	})
	r.handle("flaky", 0, func(ctx context.Context, payload []byte) (jobOutcome, error) {
		if flaky.Add(1) == 1 {
			return jobDone(), errors.New("worker offline")
		}
		return jobDone(), nil
	})
	r.handle("waits", 0, func(ctx context.Context, payload []byte) (jobOutcome, error) {
		if waited.Add(1) == 1 {
			return jobWait(time.Now().Add(50*time.Millisecond), "claude is busy"), nil
		}
		return jobDone(), nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.loop(ctx)
	now := time.Now()
	r.enqueue(ctx, "ok", "ok:1", map[string]string{"a": "b"}, now)
	r.enqueue(ctx, "ok", "ok:1", nil, now)
	r.enqueue(ctx, "flaky", "flaky:1", nil, now)
	r.enqueue(ctx, "waits", "waits:1", nil, now)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && (done.Load() < 1 || waited.Load() < 2 || flaky.Load() < 1) {
		time.Sleep(20 * time.Millisecond)
	}
	if done.Load() != 1 || waited.Load() != 2 {
		t.Fatalf("done=%d waited=%d", done.Load(), waited.Load())
	}
	stats, _ := st.JobStats(ctx, time.Now().Add(time.Hour))
	for time.Now().Before(deadline) && (stats.Total != 1 || stats.MostAttempts != 1) {
		time.Sleep(20 * time.Millisecond)
		stats, _ = st.JobStats(ctx, time.Now().Add(time.Hour))
	}
	if stats.Total != 1 || stats.MostAttempts != 1 {
		t.Fatalf("only the flaky job should remain, with one attempt: %+v", stats)
	}
}

func TestJobBackoffIsBounded(t *testing.T) {
	if jobBackoff(1) != jobBackoffBase || jobBackoff(50) != jobBackoffCeiling {
		t.Fatalf("backoff 1=%s 50=%s", jobBackoff(1), jobBackoff(50))
	}
}
