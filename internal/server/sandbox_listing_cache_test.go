package server

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
)

type fakeListing struct {
	calls   atomic.Int32
	release chan struct{}
	fail    atomic.Bool
}

func (f *fakeListing) list(ctx context.Context, sb api.Sandbox) ([]api.ClaudeSession, error) {
	n := f.calls.Add(1)
	if f.release != nil {
		<-f.release
	}
	if f.fail.Load() {
		return nil, errors.New("sandbox unreachable")
	}
	return []api.ClaudeSession{{ID: sb.ID, SandboxName: string(rune('a' + n))}}, nil
}

func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestListingCacheServesCachedListingWithoutWaiting(t *testing.T) {
	fake := &fakeListing{}
	cache := newListingCache(fake.list, sessionListingPolicy)
	sb := api.Sandbox{ID: "sb1"}
	first, err := cache.get(context.Background(), sb)
	if err != nil || len(first) != 1 || first[0].SandboxName != "b" {
		t.Fatalf("first get = %v, %v", first, err)
	}
	fake.release = make(chan struct{})
	cache.entries["sb1"].fetchedAt = time.Now().Add(-sessionListingPolicy.freshFor - time.Second)
	started := time.Now()
	stale, err := cache.get(context.Background(), sb)
	if err != nil || stale[0].SandboxName != "b" {
		t.Fatalf("stale get = %v, %v", stale, err)
	}
	if time.Since(started) > 100*time.Millisecond {
		t.Fatalf("stale get waited %v for a refresh", time.Since(started))
	}
	close(fake.release)
	waitFor(t, "background refresh", func() bool {
		got, _ := cache.get(context.Background(), sb)
		return got[0].SandboxName == "c"
	})
	if calls := fake.calls.Load(); calls != 2 {
		t.Fatalf("listing ran %d times, want 2", calls)
	}
}

func TestListingCacheWaitsForListingStartedAfterAChange(t *testing.T) {
	fake := &fakeListing{}
	cache := newListingCache(fake.list, sessionListingPolicy)
	sb := api.Sandbox{ID: "sb1"}
	if _, err := cache.get(context.Background(), sb); err != nil {
		t.Fatal(err)
	}
	fake.release = make(chan struct{})
	cache.mu.Lock()
	cache.refresh(cache.entries["sb1"])
	cache.mu.Unlock()
	waitFor(t, "refresh to start", func() bool { return fake.calls.Load() == 2 })
	cache.invalidate("sb1")
	got := make(chan []api.ClaudeSession)
	go func() {
		sessions, _ := cache.get(context.Background(), sb)
		got <- sessions
	}()
	fake.release <- struct{}{}
	fake.release <- struct{}{}
	sessions := <-got
	if sessions[0].SandboxName != "d" {
		t.Fatalf("got listing %q, want the one started after the change", sessions[0].SandboxName)
	}
}

func TestListingCacheRefetchesAfterSandboxRestart(t *testing.T) {
	fake := &fakeListing{}
	cache := newListingCache(fake.list, sessionListingPolicy)
	sb := api.Sandbox{ID: "sb1"}
	if _, err := cache.get(context.Background(), sb); err != nil {
		t.Fatal(err)
	}
	booted := time.Now().Add(time.Second)
	sb.StartedAt = &booted
	sessions, err := cache.get(context.Background(), sb)
	if err != nil || sessions[0].SandboxName != "c" {
		t.Fatalf("after restart got %v, %v", sessions, err)
	}
}

func TestListingCacheKeepsLastListingWhenARefreshFails(t *testing.T) {
	fake := &fakeListing{}
	cache := newListingCache(fake.list, sessionListingPolicy)
	sb := api.Sandbox{ID: "sb1"}
	if _, err := cache.get(context.Background(), sb); err != nil {
		t.Fatal(err)
	}
	fake.fail.Store(true)
	cache.invalidate("sb1")
	sessions, err := cache.get(context.Background(), sb)
	if err != nil || len(sessions) != 1 {
		t.Fatalf("got %v, %v, want the last good listing", sessions, err)
	}

	cold := newListingCache(fake.list, sessionListingPolicy)
	if _, err := cold.get(context.Background(), api.Sandbox{ID: "sb2"}); err == nil {
		t.Fatal("cold failing listing returned no error")
	}
}

func TestListingCacheKeepsWatchedEntriesWarmAndForgetsIdleOnes(t *testing.T) {
	fake := &fakeListing{}
	cache := newListingCache(fake.list, sessionListingPolicy)
	for _, id := range []string{"watched", "idle"} {
		if _, err := cache.get(context.Background(), api.Sandbox{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	cache.mu.Lock()
	cache.entries["watched"].fetchedAt = time.Now().Add(-time.Minute)
	cache.entries["idle"].readAt = time.Now().Add(-48 * time.Hour)
	cache.mu.Unlock()
	cache.keepWarm()
	waitFor(t, "warm refresh", func() bool { return fake.calls.Load() == 3 })
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if _, ok := cache.entries["idle"]; ok {
		t.Fatal("idle entry was kept")
	}
}

func TestListingCacheNeverServesAListingOlderThanItsPolicyAllows(t *testing.T) {
	fake := &fakeListing{}
	cache := newListingCache(fake.list, sessionListingPolicy)
	sb := api.Sandbox{ID: "sb1"}
	if _, err := cache.get(context.Background(), sb); err != nil {
		t.Fatal(err)
	}
	fake.release = make(chan struct{})
	cache.mu.Lock()
	cache.entries["sb1"].fetchedAt = time.Now().Add(-sessionListingPolicy.maxStale - time.Second)
	cache.mu.Unlock()
	got := make(chan []api.ClaudeSession)
	go func() {
		sessions, _ := cache.get(context.Background(), sb)
		got <- sessions
	}()
	select {
	case sessions := <-got:
		t.Fatalf("served %v without waiting for a fresh listing", sessions)
	case <-time.After(50 * time.Millisecond):
	}
	close(fake.release)
	if sessions := <-got; sessions[0].SandboxName != "c" {
		t.Fatalf("got listing %q, want the fresh one", sessions[0].SandboxName)
	}
}

func TestListingCacheReportsChangedListingsOnly(t *testing.T) {
	fake := &fakeListing{}
	cache := newListingCache(fake.list, sessionListingPolicy)
	var changes atomic.Int32
	cache.changed = func(sandboxID string, _ []api.ClaudeSession) {
		if sandboxID == "sb1" {
			changes.Add(1)
		}
	}
	sb := api.Sandbox{ID: "sb1"}
	if _, err := cache.get(context.Background(), sb); err != nil {
		t.Fatal(err)
	}
	if got := changes.Load(); got != 0 {
		t.Fatalf("first listing reported %d changes, want 0", got)
	}
	cache.invalidate("sb1")
	waitFor(t, "a changed listing to be reported", func() bool { return changes.Load() == 1 })
	cache.mu.Lock()
	entry := cache.entries["sb1"]
	same := slices.Clone(entry.items)
	cache.mu.Unlock()
	unchanged := newListingCache(func(context.Context, api.Sandbox) ([]api.ClaudeSession, error) { return same, nil }, sessionListingPolicy)
	unchanged.changed = cache.changed
	unchanged.get(context.Background(), sb)
	unchanged.invalidate("sb1")
	waitFor(t, "the unchanged refresh", func() bool {
		unchanged.mu.Lock()
		defer unchanged.mu.Unlock()
		e := unchanged.entries["sb1"]
		return e.loaded == e.generation && e.refreshing == nil
	})
	time.Sleep(20 * time.Millisecond)
	if got := changes.Load(); got != 1 {
		t.Fatalf("an unchanged listing was reported: %d changes", got)
	}
}

func TestListingCacheReportsTheFirstListingOnce(t *testing.T) {
	fake := &fakeListing{}
	cache := newListingCache(fake.list, sessionListingPolicy)
	var loaded atomic.Int32
	cache.loaded = func(sandboxID string, items []api.ClaudeSession) { loaded.Add(1) }
	sb := api.Sandbox{ID: "sb1"}
	if _, err := cache.get(context.Background(), sb); err != nil {
		t.Fatal(err)
	}
	cache.invalidate("sb1")
	waitFor(t, "second listing", func() bool { return fake.calls.Load() == 2 })
	waitFor(t, "first listing reported", func() bool { return loaded.Load() == 1 })
	time.Sleep(20 * time.Millisecond)
	if n := loaded.Load(); n != 1 {
		t.Fatalf("loaded reported %d times", n)
	}
}
