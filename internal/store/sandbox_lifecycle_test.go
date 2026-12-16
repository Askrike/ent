package store

import (
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
)

func TestStoppedAtAndStopReasonFollowTheState(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	if err := s.CreateSandbox(ctx, SandboxRecord{Sandbox: api.Sandbox{ID: "sb1", Name: "life", State: api.SandboxCreating, CreatedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	get := func() SandboxRecord {
		rec, err := s.Sandbox(ctx, "sb1")
		if err != nil {
			t.Fatal(err)
		}
		return rec
	}
	ip := "10.0.0.2"
	s.SetSandboxState(ctx, "sb1", api.SandboxRunning, &ip, "")
	if rec := get(); rec.StoppedAt != nil || rec.IP != ip || rec.StartedAt == nil {
		t.Fatalf("running: %+v", rec.Sandbox)
	}
	s.SetSandboxState(ctx, "sb1", api.SandboxStopping, nil, "")
	s.SetSandboxStopReason(ctx, "sb1", "Stopped after 1 h idle")
	s.SetSandboxState(ctx, "sb1", api.SandboxStopped, nil, "")
	first := get()
	if first.StoppedAt == nil || first.StopReason != "Stopped after 1 h idle" {
		t.Fatalf("stopped: %+v", first.Sandbox)
	}
	s.db.ExecContext(ctx, `UPDATE sandboxes SET stopped_at = 1000 WHERE id = 'sb1'`)
	s.SetSandboxState(ctx, "sb1", api.SandboxStopped, nil, "")
	if rec := get(); rec.StoppedAt.Unix() != 1000 {
		t.Fatalf("a repeated stopped report moved the clock to %v", rec.StoppedAt)
	}
	s.SetSandboxState(ctx, "sb1", api.SandboxStarting, nil, "")
	if rec := get(); rec.StoppedAt != nil || rec.StopReason != "" {
		t.Fatalf("starting kept the stop: %+v", rec.Sandbox)
	}
	after := 2 * time.Hour
	s.SetSandboxAutoStop(ctx, "sb1", &after)
	if rec := get(); rec.AutoStop == nil || *rec.AutoStop != after {
		t.Fatalf("auto-stop %v", rec.AutoStop)
	}
	s.SetSandboxAutoStop(ctx, "sb1", nil)
	if rec := get(); rec.AutoStop != nil {
		t.Fatalf("auto-stop not cleared: %v", *rec.AutoStop)
	}
	s.MoveSandbox(ctx, "sb1", "n2")
	if rec := get(); rec.StoppedAt == nil {
		t.Fatal("a moved sandbox has no stop time")
	}
}

func TestSandboxActiveAtOnlyMovesForward(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	if err := s.CreateSandbox(ctx, SandboxRecord{Sandbox: api.Sandbox{ID: "sb1", Name: "active", State: api.SandboxRunning, CreatedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	activeAt := func() *time.Time {
		rec, err := s.Sandbox(ctx, "sb1")
		if err != nil {
			t.Fatal(err)
		}
		return rec.ActiveAt
	}
	if at := activeAt(); at != nil {
		t.Fatalf("a new sandbox has activity at %v", at)
	}
	later := time.Unix(2000, 0)
	for _, at := range []time.Time{time.Unix(1000, 0), later, time.Unix(1500, 0)} {
		if err := s.SetSandboxActiveAt(ctx, "sb1", at); err != nil {
			t.Fatal(err)
		}
	}
	if at := activeAt(); at == nil || !at.Equal(later) {
		t.Fatalf("active at %v, want %v", at, later)
	}
}
