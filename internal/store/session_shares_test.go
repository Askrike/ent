package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSessionShares(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	key := SessionKey{SandboxID: "sb1", SessionID: "0123abcd"}
	if _, err := s.SessionShare(ctx, key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unshared session: %v", err)
	}
	first, err := s.PutSessionShare(ctx, SessionShare{ID: "tok1", SandboxID: key.SandboxID, SessionID: key.SessionID, UserID: "u1", Access: "members", CreatedAt: time.Now()})
	if err != nil || first.ID != "tok1" || first.Access != "members" {
		t.Fatalf("first share %+v %v", first, err)
	}
	second, err := s.PutSessionShare(ctx, SessionShare{ID: "tok2", SandboxID: key.SandboxID, SessionID: key.SessionID, UserID: "u2", Access: "public", CreatedAt: time.Now()})
	if err != nil || second.ID != "tok1" || second.Access != "public" || second.UserID != "u1" {
		t.Fatalf("changing access should keep the link: %+v %v", second, err)
	}
	byID, err := s.SessionShareByID(ctx, "tok1")
	if err != nil || byID.SessionID != key.SessionID {
		t.Fatalf("by id %+v %v", byID, err)
	}
	if err := s.DeleteSandbox(ctx, key.SandboxID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionShareByID(ctx, "tok1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("share outlived its sandbox: %v", err)
	}
}
