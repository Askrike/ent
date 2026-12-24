package cli

import (
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/api"
)

func TestOnlyBootingStatesWaitBeforeExec(t *testing.T) {
	for _, state := range []api.SandboxState{api.SandboxPending, api.SandboxCreating, api.SandboxStarting} {
		if !booting(state) {
			t.Fatalf("%s should wait", state)
		}
	}
	for _, state := range []api.SandboxState{api.SandboxRunning, api.SandboxStopped, api.SandboxStopping, api.SandboxError, api.SandboxDeleting} {
		if booting(state) {
			t.Fatalf("%s should not wait", state)
		}
	}
}

func TestAutoStopSentenceReadsAsASentenceWhenOff(t *testing.T) {
	got := autoStopSentence(api.Sandbox{AutoStopFrom: api.AutoStopFromServer})
	if !strings.HasPrefix(got, "never stops by itself") || strings.Contains(got, "never stops by itself never") || !strings.Contains(got, "server default") {
		t.Fatalf("got %q", got)
	}
	if got := autoStopSentence(api.Sandbox{AutoStopSeconds: 300}); !strings.HasPrefix(got, "stops after 5 min idle") {
		t.Fatalf("got %q", got)
	}
}
