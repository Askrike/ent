package cli

import (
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
