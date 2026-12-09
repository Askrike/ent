package server

import (
	"context"
	"errors"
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

func TestSessionCacheServesCachedListingWithoutWaiting(t *testing.T) {
	var cache sessionCache
	fake := &fakeListing{}
	sb := api.Sandbox{ID: "sb1"}
	first, err := cache.get(context.Background(), sb, fake.list)
	if err != nil || len(first) != 1 || first[0].SandboxName != "b" {
		t.Fatalf("first get = %v, %v", first, err)
	}
	fake.release = make(chan struct{})
	cache.entries["sb1"].fetchedAt = time.Now().Add(-time.Minute)
	started := time.Now()
	stale, err := cache.get(context.Background(), sb, fake.list)
	if err != nil || stale[0].SandboxName != "b" {
		t.Fatalf("stale get = %v, %v", stale, err)
	}
	if time.Since(started) > 100*time.Millisecond {
		t.Fatalf("stale get waited %v for a refresh", time.Since(started))
	}
	close(fake.release)
	waitFor(t, "background refresh", func() bool {
		got, _ := cache.get(context.Background(), sb, fake.list)
		return got[0].SandboxName == "c"
	})
	if calls := fake.calls.Load(); calls != 2 {
		t.Fatalf("listing ran %d times, want 2", calls)
	}
}

func TestSessionCacheWaitsForListingStartedAfterAChange(t *testing.T) {
	var cache sessionCache
	fake := &fakeListing{}
	sb := api.Sandbox{ID: "sb1"}
	if _, err := cache.get(context.Background(), sb, fake.list); err != nil {
		t.Fatal(err)
	}
	fake.release = make(chan struct{})
	cache.mu.Lock()
	cache.refresh(cache.entries["sb1"], fake.list)
	cache.mu.Unlock()
	waitFor(t, "refresh to start", func() bool { return fake.calls.Load() == 2 })
	cache.invalidate("sb1", fake.list)
	got := make(chan []api.ClaudeSession)
	go func() {
		sessions, _ := cache.get(context.Background(), sb, fake.list)
		got <- sessions
	}()
	fake.release <- struct{}{}
	fake.release <- struct{}{}
	sessions := <-got
	if sessions[0].SandboxName != "d" {
		t.Fatalf("got listing %q, want the one started after the change", sessions[0].SandboxName)
	}
}

func TestSessionCacheRefetchesAfterSandboxRestart(t *testing.T) {
	var cache sessionCache
	fake := &fakeListing{}
	sb := api.Sandbox{ID: "sb1"}
	if _, err := cache.get(context.Background(), sb, fake.list); err != nil {
		t.Fatal(err)
	}
	booted := time.Now().Add(time.Second)
	sb.StartedAt = &booted
	sessions, err := cache.get(context.Background(), sb, fake.list)
	if err != nil || sessions[0].SandboxName != "c" {
		t.Fatalf("after restart got %v, %v", sessions, err)
	}
}

func TestSessionCacheKeepsLastListingWhenARefreshFails(t *testing.T) {
	var cache sessionCache
	fake := &fakeListing{}
	sb := api.Sandbox{ID: "sb1"}
	if _, err := cache.get(context.Background(), sb, fake.list); err != nil {
		t.Fatal(err)
	}
	fake.fail.Store(true)
	cache.invalidate("sb1", fake.list)
	sessions, err := cache.get(context.Background(), sb, fake.list)
	if err != nil || len(sessions) != 1 {
		t.Fatalf("got %v, %v, want the last good listing", sessions, err)
	}

	var cold sessionCache
	if _, err := cold.get(context.Background(), api.Sandbox{ID: "sb2"}, fake.list); err == nil {
		t.Fatal("cold failing listing returned no error")
	}
}

func TestSessionCacheKeepsWatchedEntriesWarmAndForgetsIdleOnes(t *testing.T) {
	var cache sessionCache
	fake := &fakeListing{}
	for _, id := range []string{"watched", "idle"} {
		if _, err := cache.get(context.Background(), api.Sandbox{ID: id}, fake.list); err != nil {
			t.Fatal(err)
		}
	}
	cache.mu.Lock()
	cache.entries["watched"].fetchedAt = time.Now().Add(-time.Minute)
	cache.entries["idle"].readAt = time.Now().Add(-48 * time.Hour)
	cache.mu.Unlock()
	cache.keepWarm(fake.list)
	waitFor(t, "warm refresh", func() bool { return fake.calls.Load() == 3 })
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if _, ok := cache.entries["idle"]; ok {
		t.Fatal("idle entry was kept")
	}
}

func TestSessionCacheGivesAnUnwatchedListingAMomentToRefresh(t *testing.T) {
	var cache sessionCache
	fake := &fakeListing{}
	sb := api.Sandbox{ID: "sb1"}
	if _, err := cache.get(context.Background(), sb, fake.list); err != nil {
		t.Fatal(err)
	}
	cache.mu.Lock()
	cache.entries["sb1"].fetchedAt = time.Now().Add(-time.Hour)
	cache.entries["sb1"].readAt = time.Now().Add(-time.Hour)
	cache.mu.Unlock()
	quick, err := cache.get(context.Background(), sb, fake.list)
	if err != nil || quick[0].SandboxName != "c" {
		t.Fatalf("quick refresh got %v, %v, want the refreshed listing", quick, err)
	}

	fake.release = make(chan struct{})
	defer close(fake.release)
	cache.mu.Lock()
	cache.entries["sb1"].fetchedAt = time.Now().Add(-time.Hour)
	cache.entries["sb1"].readAt = time.Now().Add(-time.Hour)
	cache.mu.Unlock()
	started := time.Now()
	slow, err := cache.get(context.Background(), sb, fake.list)
	if err != nil || slow[0].SandboxName != "c" {
		t.Fatalf("slow refresh got %v, %v, want the cached listing", slow, err)
	}
	if waited := time.Since(started); waited < sessionCacheColdWait || waited > sessionCacheColdWait+200*time.Millisecond {
		t.Fatalf("waited %v for a slow refresh, want about %v", waited, sessionCacheColdWait)
	}
}
