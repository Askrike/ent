package batchannel

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anforsm/bat.dev/internal/claudelive"
)

func TestHookAddsTheClaudePID(t *testing.T) {
	env := testEnv(t, "claude-1")
	for pid, parent := range map[int]int{77: 1, 88: 77, 99: 88} {
		dir := filepath.Join(env.Proc, fmt.Sprint(pid))
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, "stat"), []byte(fmt.Sprintf("%d (x) S %d", pid, parent)), 0o644)
	}
	in := `{"hook_event_name":"Stop","session_id":"claude-1","prompt_id":"p1","last_assistant_message":"done","extra_field":{"kept":true}}`
	var got map[string]json.RawMessage
	var path string
	ForwardHook(strings.NewReader(in), env, 99, func(ctx context.Context, method, p string, body, out any) error {
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("no timeout")
		}
		path = p
		got = body.(map[string]json.RawMessage)
		return nil
	})
	if path != "/v1/hooks" || string(got["bat_claude_pid"]) != "77" || string(got["extra_field"]) != `{"kept":true}` || string(got["prompt_id"]) != `"p1"` {
		t.Fatalf("%s %v", path, got)
	}
}

func TestHookIgnoresGarbage(t *testing.T) {
	called := false
	ForwardHook(strings.NewReader("not json"), claudelive.Env{Home: t.TempDir()}, 1, func(context.Context, string, string, any, any) error {
		called = true
		return nil
	})
	if called {
		t.Fatal("forwarded garbage")
	}
}
