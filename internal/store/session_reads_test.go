package store

import (
	"context"
	"testing"
	"time"
)

func TestSessionReadsOnlyMoveForward(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	key := SessionKey{SandboxID: "sb1", SessionID: "s1"}
	later := time.UnixMilli(1796690000123).UTC()
	if err := st.MarkSessionRead(ctx, "u1", key, later); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkSessionRead(ctx, "u1", key, later.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	reads, err := st.SessionReads(ctx, "u1")
	if err != nil || !reads[key].Equal(later) {
		t.Fatalf("reads %v %v", reads, err)
	}
	if others, _ := st.SessionReads(ctx, "u2"); len(others) != 0 {
		t.Fatalf("reads leaked to another user: %v", others)
	}
	if err := st.DeleteSessionReads(ctx, "sb1", "s1"); err != nil {
		t.Fatal(err)
	}
	if reads, _ := st.SessionReads(ctx, "u1"); len(reads) != 0 {
		t.Fatalf("reads survived delete: %v", reads)
	}
}

func TestSessionReadsGoWithTheirSandboxAndUser(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	now := time.Now()
	st.MarkSessionRead(ctx, "u1", SessionKey{SandboxID: "sb1", SessionID: "s1"}, now)
	st.MarkSessionRead(ctx, "u1", SessionKey{SandboxID: "sb2", SessionID: "s2"}, now)
	st.MarkSessionRead(ctx, "u2", SessionKey{SandboxID: "sb2", SessionID: "s2"}, now)
	if err := st.DeleteSandbox(ctx, "sb1"); err != nil {
		t.Fatal(err)
	}
	if reads, _ := st.SessionReads(ctx, "u1"); len(reads) != 1 {
		t.Fatalf("reads of a deleted sandbox survived: %v", reads)
	}
	if err := st.DeleteUser(ctx, "u1"); err != nil {
		t.Fatal(err)
	}
	if reads, _ := st.SessionReads(ctx, "u1"); len(reads) != 0 {
		t.Fatalf("reads of a deleted user survived: %v", reads)
	}
	if reads, _ := st.SessionReads(ctx, "u2"); len(reads) != 1 {
		t.Fatalf("another user's reads were removed: %v", reads)
	}
}

func TestSessionOpensAreKeptApartFromReads(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	opened := SessionKey{SandboxID: "sb1", SessionID: "s1"}
	readOnly := SessionKey{SandboxID: "sb1", SessionID: "s2"}
	first := time.UnixMilli(1796690000000).UTC()
	if err := st.MarkSessionRead(ctx, "u1", readOnly, first); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkSessionRead(ctx, "u1", opened, first.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkSessionOpened(ctx, "u1", opened, first); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkSessionOpened(ctx, "u1", opened, first.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkSessionRead(ctx, "u1", opened, first.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	opens, err := st.SessionOpens(ctx, "u1")
	if err != nil || len(opens) != 1 || !opens[opened].Equal(first) {
		t.Fatalf("opens %v %v", opens, err)
	}
	reads, _ := st.SessionReads(ctx, "u1")
	if !reads[opened].Equal(first.Add(2 * time.Hour)) {
		t.Fatalf("opening moved the read marker: %v", reads[opened])
	}
	fresh := SessionKey{SandboxID: "sb2", SessionID: "s3"}
	if err := st.MarkSessionOpened(ctx, "u1", fresh, first); err != nil {
		t.Fatal(err)
	}
	if reads, _ := st.SessionReads(ctx, "u1"); !reads[fresh].Equal(first) {
		t.Fatalf("a first open did not count as read: %v", reads[fresh])
	}
	if others, _ := st.SessionOpens(ctx, "u2"); len(others) != 0 {
		t.Fatalf("opens leaked to another user: %v", others)
	}
}
