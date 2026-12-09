package cli

import (
	"errors"
	"fmt"
	"testing"

	"github.com/anforsm/bat.dev/internal/resume"
)

func TestStreamLostOnlyForExpiredSessions(t *testing.T) {
	if !streamLost(resume.ErrExpired) || !streamLost(fmt.Errorf("read: %w", resume.ErrExpired)) || !streamLost(errors.New("session expired")) {
		t.Fatal("an expired session should count as a lost stream")
	}
	if streamLost(nil) || streamLost(errors.New("sandbox is stopped")) {
		t.Fatal("other errors must not trigger a reattach")
	}
}
