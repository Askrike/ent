package server

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/anforsm/bat.dev/internal/store"
)

const (
	jobLease          = 2 * time.Minute
	jobHeartbeat      = 30 * time.Second
	jobWorkers        = 16
	jobIdleTick       = time.Second
	jobBackoffBase    = 15 * time.Second
	jobBackoffCeiling = 15 * time.Minute
)

type jobOutcome struct {
	waitUntil time.Time
	reason    string
}

func jobDone() jobOutcome { return jobOutcome{} }

func jobWait(until time.Time, reason string) jobOutcome {
	return jobOutcome{waitUntil: until, reason: reason}
}

type jobHandler struct {
	limit int
	run   func(ctx context.Context, payload []byte) (jobOutcome, error)
}

type jobRunner struct {
	store    *store.Store
	handlers map[string]jobHandler
	poke     chan struct{}
	now      func() time.Time
	mu       sync.Mutex
	running  map[string]int
	total    int
	wg       sync.WaitGroup
	onError  func(kind, key string, attempts int, err error)
}

func newJobRunner(st *store.Store) *jobRunner {
	return &jobRunner{
		store:    st,
		handlers: map[string]jobHandler{},
		poke:     make(chan struct{}, 1),
		now:      time.Now,
		running:  map[string]int{},
	}
}

func (r *jobRunner) handle(kind string, limit int, run func(ctx context.Context, payload []byte) (jobOutcome, error)) {
	r.handlers[kind] = jobHandler{limit: limit, run: run}
}

func (r *jobRunner) wake() {
	select {
	case r.poke <- struct{}{}:
	default:
	}
}

func (r *jobRunner) enqueue(ctx context.Context, kind, key string, payload any, at time.Time) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if _, err := r.store.EnqueueJob(ctx, kind, key, string(raw), at); err != nil {
		return err
	}
	if !at.After(r.now()) {
		r.wake()
	}
	return nil
}

func jobBackoff(attempts int) time.Duration {
	d := jobBackoffBase << min(max(attempts-1, 0), 10)
	return min(d, jobBackoffCeiling)
}

func (r *jobRunner) saturated() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for kind, h := range r.handlers {
		if h.limit > 0 && r.running[kind] >= h.limit {
			out = append(out, kind)
		}
	}
	return out
}

func (r *jobRunner) free() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return jobWorkers - r.total
}

func (r *jobRunner) tick(ctx context.Context) int {
	free := r.free()
	if free <= 0 {
		return 0
	}
	jobs, err := r.store.ClaimJobs(ctx, r.now(), jobLease, free, r.saturated())
	if err != nil {
		return 0
	}
	for _, j := range jobs {
		h, ok := r.handlers[j.Kind]
		if !ok {
			r.store.FailJob(ctx, j, r.now().Add(time.Hour), "no handler for "+j.Kind)
			continue
		}
		r.mu.Lock()
		r.running[j.Kind]++
		r.total++
		r.mu.Unlock()
		r.wg.Add(1)
		go func(j store.Job) {
			defer r.wg.Done()
			defer func() {
				r.mu.Lock()
				r.running[j.Kind]--
				r.total--
				r.mu.Unlock()
				r.wake()
			}()
			r.execute(ctx, h, j)
		}(j)
	}
	return len(jobs)
}

func (r *jobRunner) execute(ctx context.Context, h jobHandler, j store.Job) {
	jctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var leaseMu sync.Mutex
	go func() {
		t := time.NewTicker(jobHeartbeat)
		defer t.Stop()
		for {
			select {
			case <-jctx.Done():
				return
			case <-t.C:
				leaseMu.Lock()
				err := r.store.ExtendJobLease(ctx, &j, r.now().Add(jobLease))
				leaseMu.Unlock()
				if errors.Is(err, store.ErrLeaseLost) {
					cancel()
					return
				}
			}
		}
	}()
	out, err := h.run(jctx, []byte(j.Payload))
	cancel()
	leaseMu.Lock()
	defer leaseMu.Unlock()
	switch {
	case err != nil:
		if r.onError != nil {
			r.onError(j.Kind, j.Key, j.Attempts+1, err)
		}
		r.store.FailJob(ctx, j, r.now().Add(jobBackoff(j.Attempts+1)), err.Error())
	case !out.waitUntil.IsZero():
		r.store.WaitJob(ctx, j, out.waitUntil, out.reason)
	default:
		r.store.CompleteJob(ctx, j)
	}
}

func (r *jobRunner) loop(ctx context.Context) {
	t := time.NewTicker(jobIdleTick)
	defer t.Stop()
	for {
		for r.tick(ctx) > 0 {
		}
		select {
		case <-ctx.Done():
			r.wg.Wait()
			return
		case <-r.poke:
		case <-t.C:
		}
	}
}
