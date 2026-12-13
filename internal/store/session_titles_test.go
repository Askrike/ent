package store

import (
	"context"
	"testing"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
)

func TestSessionTitlesAreRememberedForAStoppedSandbox(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	if err := st.CreateUser(ctx, api.User{ID: "u1", Login: "alice"}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateSandbox(ctx, SandboxRecord{Sandbox: api.Sandbox{ID: "sb1", Name: "box", State: api.SandboxStopped, CreatedAt: time.Now(), UserID: "u1"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnsureSession(ctx, SessionRecord{ID: "ses1", ClaudeID: "c1", UserID: "u1", SandboxID: "sb1"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSessionTitles(ctx, "sb1", map[string]string{"c1": "Greeting", "unknown": "Nobody"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSessionTitles(ctx, "sb2", map[string]string{"c1": "Other sandbox"}); err != nil {
		t.Fatal(err)
	}
	sessions, err := st.SandboxSessions(ctx, "sb1")
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].ClaudeID != "c1" || sessions[0].Title != "Greeting" {
		t.Fatalf("sessions %+v", sessions)
	}
}
