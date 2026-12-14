package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestFileLinks(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().UTC().Truncate(time.Second)
	stale := FileLink{ID: "old", SandboxID: "sb1", Path: "/tmp/a", CreatedAt: now.Add(-8 * 24 * time.Hour), ExpiresAt: now.Add(-time.Hour)}
	if err := s.PutFileLink(ctx, stale); err != nil {
		t.Fatal(err)
	}
	fresh := FileLink{ID: "new", SandboxID: "sb1", Path: "/home/user/report.pdf", CreatedAt: now, ExpiresAt: now.Add(7 * 24 * time.Hour)}
	if err := s.PutFileLink(ctx, fresh); err != nil {
		t.Fatal(err)
	}
	got, err := s.FileLink(ctx, "new")
	if err != nil || got != fresh {
		t.Fatalf("got %+v %v, want %+v", got, err, fresh)
	}
	if _, err := s.FileLink(ctx, "old"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired links should be swept when a new one is made: %v", err)
	}
	if err := s.DeleteSandbox(ctx, "sb1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FileLink(ctx, "new"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("link outlived its sandbox: %v", err)
	}
}
