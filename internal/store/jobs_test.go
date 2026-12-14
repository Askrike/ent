package store

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestJobsLeaseRecoveryAndStaleCompletion(t *testing.T) {
	ctx := context.Background()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	t0 := time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)
	ok, _ := st.EnqueueJob(ctx, "run.start", "run.start:r1", "", t0)
	dup, _ := st.EnqueueJob(ctx, "run.start", "run.start:r1", "", t0)
	if !ok || dup {
		t.Fatalf("enqueue ok=%v dup=%v", ok, dup)
	}
	first, _ := st.ClaimJobs(ctx, t0, 2*time.Minute, 10, nil)
	if len(first) != 1 || first[0].Attempts != 0 {
		t.Fatalf("claim = %+v", first)
	}
	if again, _ := st.ClaimJobs(ctx, t0.Add(time.Minute), 2*time.Minute, 10, nil); len(again) != 0 {
		t.Fatal("a leased job was claimed twice")
	}
	recovered, _ := st.ClaimJobs(ctx, t0.Add(3*time.Minute), 2*time.Minute, 10, nil)
	if len(recovered) != 1 || recovered[0].Attempts != 1 {
		t.Fatalf("expired lease not recovered as an attempt: %+v", recovered)
	}
	if err := st.CompleteJob(ctx, first[0]); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale holder completed: %v", err)
	}
	if err := st.CompleteJob(ctx, recovered[0]); err != nil {
		t.Fatal(err)
	}
}

func TestJobsWaitDoesNotCountAsAttempt(t *testing.T) {
	ctx := context.Background()
	st, _ := Open(t.TempDir())
	defer st.Close()
	t0 := time.Now()
	st.EnqueueJob(ctx, "message.deliver", "m1", "", t0)
	j, _ := st.ClaimJobs(ctx, t0, time.Minute, 1, nil)
	if err := st.WaitJob(ctx, j[0], t0.Add(time.Second), "busy"); err != nil {
		t.Fatal(err)
	}
	j, _ = st.ClaimJobs(ctx, t0.Add(2*time.Second), time.Minute, 1, nil)
	if len(j) != 1 || j[0].Attempts != 0 || j[0].Waits != 1 {
		t.Fatalf("after wait: %+v", j)
	}
	if err := st.FailJob(ctx, j[0], t0.Add(3*time.Second), "x"); err != nil {
		t.Fatal(err)
	}
	j, _ = st.ClaimJobs(ctx, t0.Add(4*time.Second), time.Minute, 1, []string{"message.deliver"})
	if len(j) != 0 {
		t.Fatal("skipped kind was claimed")
	}
	j, _ = st.ClaimJobs(ctx, t0.Add(4*time.Second), time.Minute, 1, nil)
	if len(j) != 1 || j[0].Attempts != 1 {
		t.Fatalf("after fail: %+v", j)
	}
}

func TestJobsConcurrentClaimsNeverDuplicate(t *testing.T) {
	ctx := context.Background()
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
	now := time.Now()
	for i := range 2000 {
		a.EnqueueJob(ctx, "message.deliver", fmt.Sprintf("k%d", i), "", now)
	}
	var mu sync.Mutex
	seen := map[int64]int{}
	var wg sync.WaitGroup
	for _, st := range []*Store{a, b, a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				js, err := st.ClaimJobs(ctx, time.Now(), time.Minute, 16, nil)
				if err != nil {
					t.Error(err)
					return
				}
				if len(js) == 0 {
					return
				}
				mu.Lock()
				for _, j := range js {
					seen[j.ID]++
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	for id, n := range seen {
		if n > 1 {
			t.Fatalf("job %d claimed %d times", id, n)
		}
	}
	if len(seen) != 2000 {
		t.Fatalf("claimed %d of 2000", len(seen))
	}
}
