package claudelive

import (
	"os/exec"
	"testing"
)

func TestInForegroundPassesOnTheExitStatus(t *testing.T) {
	out, err := exec.Command("bash", "-c", InForeground("(exit 3)")).CombinedOutput()
	exitErr, ok := err.(*exec.ExitError)
	if !ok || exitErr.ExitCode() != 3 {
		t.Fatalf("got %v, output %q", err, out)
	}
}
