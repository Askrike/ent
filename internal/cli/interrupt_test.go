package cli

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAPromptGivesUpWhenTheCommandIsInterrupted(t *testing.T) {
	old := interrupted
	t.Cleanup(func() { interrupted = old })
	signal := make(chan struct{})
	interrupted = signal
	never := make(chan struct{})
	t.Cleanup(func() { close(never) })
	go func() {
		time.Sleep(20 * time.Millisecond)
		close(signal)
	}()
	start := time.Now()
	_, err := readInterruptibly(func() (string, error) {
		<-never
		return "", nil
	})
	if !errors.Is(err, context.Canceled) || time.Since(start) > time.Second {
		t.Fatalf("got %v after %s, want context.Canceled at once", err, time.Since(start))
	}
}

func TestAPromptReturnsWhatWasTyped(t *testing.T) {
	old := interrupted
	t.Cleanup(func() { interrupted = old })
	interrupted = nil
	line, err := readInterruptibly(func() (string, error) { return "y\n", nil })
	if err != nil || line != "y\n" {
		t.Fatalf("got %q, %v", line, err)
	}
}
