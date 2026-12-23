package cli

import "testing"

func TestIsThisSandboxOnlyInsideASandboxAndOnlyForItsOwnNameOrID(t *testing.T) {
	t.Setenv("ENT_SANDBOX_TOKEN", "")
	t.Setenv("ENT_SANDBOX_NAME", "web")
	t.Setenv("ENT_SANDBOX_ID", "sb123")
	if isThisSandbox("web") {
		t.Fatal("without a sandbox token the CLI is on someone's computer, not in the sandbox")
	}
	t.Setenv("ENT_SANDBOX_TOKEN", "token")
	for name, want := range map[string]bool{"web": true, "sb123": true, "other": false, "": false} {
		if got := isThisSandbox(name); got != want {
			t.Errorf("isThisSandbox(%q) = %v, want %v", name, got, want)
		}
	}
}
