package store

import (
	"context"
	"testing"
)

func TestSessionParentKeepsTheFirstRecord(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	child := SessionKey{SandboxID: "sb2", SessionID: "child"}
	first := SessionKey{SandboxID: "sb1", SessionID: "parent"}
	if err := st.SetSessionParent(ctx, child, first); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSessionParent(ctx, child, SessionKey{SandboxID: "sb1", SessionID: "other"}); err != nil {
		t.Fatal(err)
	}
	parents, err := st.SessionParents(ctx, []string{"sb2", "sb3"})
	if err != nil || parents[child] != first || len(parents) != 1 {
		t.Fatalf("parents %v %v", parents, err)
	}
	if none, _ := st.SessionParents(ctx, []string{"sb1"}); len(none) != 0 {
		t.Fatalf("parents listed under the parent's sandbox: %v", none)
	}
	if err := st.DeleteSessionParent(ctx, child); err != nil {
		t.Fatal(err)
	}
	if parents, _ := st.SessionParents(ctx, []string{"sb2"}); len(parents) != 0 {
		t.Fatalf("parent survived delete: %v", parents)
	}
}
