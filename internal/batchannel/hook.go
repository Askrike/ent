package batchannel

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/anforsm/bat.dev/internal/claudelive"
	"github.com/anforsm/bat.dev/internal/metadata"
)

const HookTimeout = 3 * time.Second

type Poster func(ctx context.Context, method, path string, body, out any) error

func HookEvent(stdin io.Reader, env claudelive.Env, parent int) (map[string]json.RawMessage, bool) {
	raw, err := io.ReadAll(io.LimitReader(stdin, 16<<20))
	if err != nil {
		return nil, false
	}
	var event map[string]json.RawMessage
	if json.Unmarshal(raw, &event) != nil || event == nil {
		return nil, false
	}
	if pid := env.ClaudeAncestor(parent); pid > 0 {
		event["bat_claude_pid"], _ = json.Marshal(pid)
	}
	return event, true
}

func ForwardHook(stdin io.Reader, env claudelive.Env, parent int, post Poster) {
	event, ok := HookEvent(stdin, env, parent)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), HookTimeout)
	defer cancel()
	post(ctx, http.MethodPost, "/v1/hooks", event, nil)
}

func RunHook(stdin io.Reader, parent int) {
	ForwardHook(stdin, claudelive.DefaultEnv(), parent, metadata.RequestContext)
}
