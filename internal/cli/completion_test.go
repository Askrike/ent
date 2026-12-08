package cli

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/spf13/cobra"

	"github.com/anforsm/bat.dev/internal/api"
)

func loggedOut(t *testing.T) {
	t.Setenv("BAT_CONFIG", filepath.Join(t.TempDir(), "config.json"))
	t.Setenv("BAT_URL", "")
	t.Setenv("BAT_TOKEN", "")
	t.Setenv("BAT_SANDBOX_TOKEN", "")
}

func TestSandboxChoicesSkipsSandboxesAlreadyNamed(t *testing.T) {
	list := []api.Sandbox{
		{ID: "sb1", Name: "salty-sloop", State: api.SandboxRunning},
		{ID: "sb2", Name: "brave-ketch", State: api.SandboxStopped},
		{ID: "sb3", Name: "calm-dory", State: api.SandboxRunning},
	}
	got := sandboxChoices(list, []string{"salty-sloop", "sb3"})
	want := []cobra.Completion{"brave-ketch\tstopped"}
	if !slices.Equal(got, want) {
		t.Fatalf("choices = %q, want %q", got, want)
	}
}

func TestSandboxCompletionOnlyCompletesTheFirstArgument(t *testing.T) {
	loggedOut(t)
	got, directive := completeSandbox(nil, []string{"salty-sloop"}, "")
	if len(got) != 0 || directive != cobra.ShellCompDirectiveNoFileComp {
		t.Fatalf("completeSandbox after the sandbox = %q, %v", got, directive)
	}
	got, directive = completeSandboxThenFiles(nil, []string{"salty-sloop"}, "")
	if len(got) != 0 || directive != cobra.ShellCompDirectiveDefault {
		t.Fatalf("completeSandboxThenFiles after the sandbox = %q, %v", got, directive)
	}
	got, _ = completeSandboxThenOnOff(nil, []string{"salty-sloop"}, "")
	if !slices.Equal(got, []cobra.Completion{"on", "off"}) {
		t.Fatalf("completeSandboxThenOnOff after the sandbox = %q", got)
	}
	got, directive = completeSandbox(nil, nil, "")
	if len(got) != 0 || directive != cobra.ShellCompDirectiveNoFileComp {
		t.Fatalf("completeSandbox when logged out = %q, %v", got, directive)
	}
}
