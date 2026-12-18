package acp

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestSubscriptionEnvKeepsTheAPIKeyFromClaudeButNotFromItsTools(t *testing.T) {
	p := Paths{Home: t.TempDir()}
	env := []string{"PATH=/usr/bin", "ANTHROPIC_API_KEY=sk-ant-api03-it's-a-key"}
	got := p.subscriptionEnv(env, true)
	if slices.ContainsFunc(got, func(kv string) bool { return strings.HasPrefix(kv, "ANTHROPIC_API_KEY=") }) {
		t.Fatalf("with a Claude account, Claude must not see the key, or it bills it instead of the subscription: %v", got)
	}
	if !slices.Contains(got, "CLAUDE_ENV_FILE="+p.ToolEnvFile()) || !slices.Contains(got, "PATH=/usr/bin") {
		t.Fatalf("got %v", got)
	}
	info, err := os.Stat(p.ToolEnvFile())
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the key file is private to the user: %v %v", info, err)
	}
	out, err := exec.Command("bash", "-c", `. "$0"; printf %s "$ANTHROPIC_API_KEY"`, p.ToolEnvFile()).Output()
	if err != nil || string(out) != "sk-ant-api03-it's-a-key" {
		t.Fatalf("Bash commands still get the key: %q %v", out, err)
	}
}

func TestSubscriptionEnvChainsAnEnvFileTheUserSet(t *testing.T) {
	p := Paths{Home: t.TempDir()}
	own := p.Home + "/mine.sh"
	os.WriteFile(own, []byte("export MINE=yes\n"), 0o600)
	got := p.subscriptionEnv([]string{"CLAUDE_ENV_FILE=" + own, "ANTHROPIC_API_KEY=sk-key"}, true)
	if !slices.Equal(got, []string{"CLAUDE_ENV_FILE=" + p.ToolEnvFile()}) {
		t.Fatalf("got %v", got)
	}
	out, _ := exec.Command("bash", "-c", `. "$0"; printf %s-%s "$MINE" "$ANTHROPIC_API_KEY"`, p.ToolEnvFile()).Output()
	if string(out) != "yes-sk-key" {
		t.Fatalf("got %q", out)
	}
}

func TestSubscriptionEnvLeavesTheKeyWhenItIsTheOnlySignIn(t *testing.T) {
	p := Paths{Home: t.TempDir()}
	env := []string{"ANTHROPIC_API_KEY=sk-key"}
	if got := p.subscriptionEnv(env, false); !slices.Equal(got, env) {
		t.Fatalf("got %v", got)
	}
	if got := p.subscriptionEnv([]string{"PATH=/bin"}, true); !slices.Equal(got, []string{"PATH=/bin"}) {
		t.Fatalf("no key, nothing to do: got %v", got)
	}
	if _, err := os.Stat(p.ToolEnvFile()); err == nil {
		t.Fatal("no key file is written when nothing is moved")
	}
}
