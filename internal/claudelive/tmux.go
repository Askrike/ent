package claudelive

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

type Terminal interface {
	Capture(ctx context.Context, pane string) (string, error)
	Attached(ctx context.Context, session string) (bool, error)
	Paste(ctx context.Context, pane, text string) error
	Escape(ctx context.Context, pane string) error
}

type Tmux struct{}

func (Tmux) run(ctx context.Context, stdin string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "tmux", args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("tmux %s: %v: %s", args[0], err, strings.TrimSpace(errOut.String()))
	}
	return out.String(), nil
}

func (t Tmux) Capture(ctx context.Context, pane string) (string, error) {
	return t.run(ctx, "", "capture-pane", "-e", "-p", "-t", pane)
}

func (t Tmux) Attached(ctx context.Context, session string) (bool, error) {
	out, err := t.run(ctx, "", "list-clients", "-t", session)
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != "", nil
}

func (t Tmux) Paste(ctx context.Context, pane, text string) error {
	buffer := pasteBufferName()
	if _, err := t.run(ctx, text, "load-buffer", "-b", buffer, "-"); err != nil {
		return err
	}
	if _, err := t.run(ctx, "", "paste-buffer", "-p", "-d", "-b", buffer, "-t", pane); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(400 * time.Millisecond):
	}
	_, err := t.run(ctx, "", "send-keys", "-t", pane, "Enter")
	return err
}

func (t Tmux) Escape(ctx context.Context, pane string) error {
	_, err := t.run(ctx, "", "send-keys", "-t", pane, "Escape")
	return err
}

func pasteBufferName() string {
	raw := make([]byte, 8)
	rand.Read(raw)
	return "ent-deliver-" + hex.EncodeToString(raw)
}
