package store

import (
	"slices"
	"testing"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
)

func TestSandboxToolsAreSavedPerSandbox(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	rec := SandboxRecord{Sandbox: api.Sandbox{ID: "sb1", Name: "phone", State: api.SandboxCreating, CreatedAt: time.Now()}, DisabledTools: []string{api.ToolAndroid}}
	if err := s.CreateSandbox(ctx, rec); err != nil {
		t.Fatal(err)
	}
	got, err := s.Sandbox(ctx, "sb1")
	if err != nil {
		t.Fatal(err)
	}
	if got.ToolEnabled(api.ToolAndroid) || !got.ToolEnabled(api.ToolBrowser) || got.Tools[api.ToolAndroid] || !got.Tools[api.ToolDesktop] {
		t.Fatalf("created with android off, read back %v / %v", got.DisabledTools, got.Tools)
	}
	if err := s.SetSandboxTools(ctx, "sb1", nil); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Sandbox(ctx, "sb1")
	if len(got.DisabledTools) != 0 || !got.Tools[api.ToolAndroid] {
		t.Fatalf("turning everything back on left %v", got.DisabledTools)
	}
}

func TestAccountToolSwitchesMoveToTheOwnersSandboxes(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	for _, rec := range []SandboxRecord{
		{Sandbox: api.Sandbox{ID: "sb1", Name: "mine", UserID: "u1", State: api.SandboxRunning, CreatedAt: time.Now()}},
		{Sandbox: api.Sandbox{ID: "sb2", Name: "theirs", UserID: "u2", State: api.SandboxRunning, CreatedAt: time.Now()}},
	} {
		if err := s.CreateSandbox(ctx, rec); err != nil {
			t.Fatal(err)
		}
	}
	s.SetSetting(ctx, UserSettingKey("u1", "desktop"), `{"disabled":true}`)
	s.SetSetting(ctx, UserSettingKey("u1", "browser"), `{"disabled":false}`)
	s.SetSetting(ctx, UserSettingKey("u2", "git"), `{"name":"x"}`)
	if err := s.MoveAccountToolsToSandboxes(ctx); err != nil {
		t.Fatal(err)
	}
	mine, _ := s.Sandbox(ctx, "sb1")
	if !slices.Equal(mine.DisabledTools, []string{api.ToolDesktop}) {
		t.Fatalf("u1 had desktop off, its sandbox has %v off", mine.DisabledTools)
	}
	theirs, _ := s.Sandbox(ctx, "sb2")
	if len(theirs.DisabledTools) != 0 {
		t.Fatalf("u2 changed nothing, its sandbox has %v off", theirs.DisabledTools)
	}
	for _, key := range []string{UserSettingKey("u1", "desktop"), UserSettingKey("u1", "browser")} {
		if value, _ := s.Setting(ctx, key); value != "" {
			t.Errorf("%s should be gone after the move, still %q", key, value)
		}
	}
	if value, _ := s.Setting(ctx, UserSettingKey("u2", "git")); value == "" {
		t.Error("an unrelated setting was deleted")
	}
	if err := s.MoveAccountToolsToSandboxes(ctx); err != nil {
		t.Fatalf("running the move again: %v", err)
	}
}
