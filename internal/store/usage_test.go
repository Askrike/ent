package store

import (
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
)

func usageStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	s.RecordUsage(true)
	return s
}

func usageSandbox(t *testing.T, s *Store, id string, state api.SandboxState) {
	t.Helper()
	rec := SandboxRecord{Sandbox: api.Sandbox{ID: id, Name: "n-" + id, NodeID: "node1", State: state, Size: "medium", CPUs: 4, MemoryMB: 8192, DiskGB: 50, UserID: "u1", CreatedAt: time.Now().UTC()}}
	if err := s.CreateSandbox(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
}

func backdateOpenUsage(t *testing.T, s *Store, by time.Duration) {
	t.Helper()
	if _, err := s.db.ExecContext(t.Context(), `UPDATE usage_open SET started_at = started_at - ?`, int64(by.Seconds())); err != nil {
		t.Fatal(err)
	}
}

func segments(t *testing.T, s *Store, after int64) []UsageSegment {
	t.Helper()
	out, err := s.UsageSegments(t.Context(), after, 1000)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func openCount(t *testing.T, s *Store) int {
	t.Helper()
	open, err := s.OpenUsage(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return len(open)
}

func TestUsageOpensWhenASandboxRunsAndClosesWhenItStops(t *testing.T) {
	s := usageStore(t)
	ctx := t.Context()
	usageSandbox(t, s, "sb1", api.SandboxCreating)
	if openCount(t, s) != 0 {
		t.Fatal("a creating sandbox opened a usage segment")
	}
	if err := s.SetSandboxState(ctx, "sb1", api.SandboxRunning, nil, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSandboxState(ctx, "sb1", api.SandboxRunning, nil, ""); err != nil {
		t.Fatal(err)
	}
	if openCount(t, s) != 1 {
		t.Fatal("a running sandbox should have exactly one open segment")
	}
	if len(segments(t, s, 0)) != 0 {
		t.Fatal("an open segment was listed")
	}
	backdateOpenUsage(t, s, time.Hour)
	if err := s.SetSandboxState(ctx, "sb1", api.SandboxStopped, nil, ""); err != nil {
		t.Fatal(err)
	}
	got := segments(t, s, 0)
	if len(got) != 1 || openCount(t, s) != 0 {
		t.Fatalf("after stopping: %d segments, %d open", len(got), openCount(t, s))
	}
	seg := got[0]
	if seg.UserID != "u1" || seg.SandboxID != "sb1" || seg.Size != "medium" || seg.CPUs != 4 || seg.MemoryMB != 8192 || seg.DiskGB != 50 {
		t.Fatalf("segment: %+v", seg)
	}
	if d := seg.End.Sub(seg.Start); d < time.Hour-2*time.Second || d > time.Hour+2*time.Second {
		t.Fatalf("segment lasted %s, want an hour", d)
	}
}

func TestUsageClosesOnErrorsMovesAndDeletes(t *testing.T) {
	s := usageStore(t)
	ctx := t.Context()
	for _, id := range []string{"sba", "sbb", "sbc"} {
		usageSandbox(t, s, id, api.SandboxRunning)
	}
	if openCount(t, s) != 3 {
		t.Fatalf("open: %d", openCount(t, s))
	}
	backdateOpenUsage(t, s, time.Minute)
	if err := s.SetSandboxState(ctx, "sba", api.SandboxError, nil, "crashed"); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.SwapSandboxState(ctx, "sbb", api.SandboxRunning, api.SandboxMoving); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := s.DeleteSandbox(ctx, "sbc"); err != nil {
		t.Fatal(err)
	}
	if openCount(t, s) != 0 || len(segments(t, s, 0)) != 3 {
		t.Fatalf("open %d, segments %d", openCount(t, s), len(segments(t, s, 0)))
	}
}

func TestUsageCheckpointClosesAndReopensSoListedSegmentsAreFinal(t *testing.T) {
	s := usageStore(t)
	ctx := t.Context()
	usageSandbox(t, s, "sb1", api.SandboxRunning)
	usageSandbox(t, s, "sb2", api.SandboxRunning)
	backdateOpenUsage(t, s, 5*time.Minute)
	offline := func(rec SandboxRecord) bool { return rec.ID != "sb2" }
	if err := s.CheckpointUsage(ctx, time.Now(), offline); err != nil {
		t.Fatal(err)
	}
	first := segments(t, s, 0)
	if len(first) != 2 {
		t.Fatalf("checkpoint listed %d segments", len(first))
	}
	open, _ := s.OpenUsage(ctx)
	if len(open) != 1 || open[0].SandboxID != "sb1" {
		t.Fatalf("after the checkpoint open: %+v", open)
	}
	next := first[len(first)-1].ID
	backdateOpenUsage(t, s, 5*time.Minute)
	if err := s.SetSandboxState(ctx, "sb1", api.SandboxStopped, nil, ""); err != nil {
		t.Fatal(err)
	}
	later := segments(t, s, next)
	if len(later) != 1 || later[0].ID <= next || later[0].SandboxID != "sb1" {
		t.Fatalf("after %d: %+v", next, later)
	}
}

func TestUsageClosesWhenAWorkerIsLost(t *testing.T) {
	s := usageStore(t)
	usageSandbox(t, s, "sb1", api.SandboxRunning)
	backdateOpenUsage(t, s, time.Minute)
	if err := s.CloseNodeUsage(t.Context(), "other", time.Now()); err != nil {
		t.Fatal(err)
	}
	if openCount(t, s) != 1 {
		t.Fatal("losing another worker closed this sandbox's segment")
	}
	if err := s.CloseNodeUsage(t.Context(), "node1", time.Now()); err != nil {
		t.Fatal(err)
	}
	if openCount(t, s) != 0 || len(segments(t, s, 0)) != 1 {
		t.Fatal("losing the worker did not close the segment")
	}
}

func TestUsageIsNotRecordedUnlessTurnedOn(t *testing.T) {
	s := usageStore(t)
	s.RecordUsage(false)
	usageSandbox(t, s, "sb1", api.SandboxRunning)
	if openCount(t, s) != 0 {
		t.Fatal("usage recorded while recording is off")
	}
}
