package server

import (
	"strings"
	"testing"
)

func TestSessionFolder(t *testing.T) {
	for in, want := range map[string]string{"": "/home/user", "~": "/home/user", "~/app": "/home/user/app", "app/web": "/home/user/app/web", "/srv/x/../y": "/srv/y"} {
		got, err := sessionFolder(in)
		if err != nil || got != want {
			t.Fatalf("sessionFolder(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := sessionFolder("/tmp/a\nb"); err == nil {
		t.Fatal("newline accepted")
	}
}

func TestNewSessionID(t *testing.T) {
	id := newSessionID()
	if !sessionIDPattern.MatchString(id) || len(id) != 36 || id[14] != '4' {
		t.Fatalf("bad id %q", id)
	}
}

func TestSessionStartScriptModel(t *testing.T) {
	with := sessionStartScript("abcdef12-0000-4000-8000-000000000000", "/home/user", "hi", launchOptions{model: "opus"}, []byte("{}"))
	if !strings.Contains(with, "exec claude --model opus --session-id abcdef12") {
		t.Fatal("model flag missing")
	}
	without := sessionStartScript("abcdef12-0000-4000-8000-000000000000", "/home/user", "hi", launchOptions{}, []byte("{}"))
	if strings.Contains(without, "--model") {
		t.Fatal("unexpected model flag")
	}
	if !strings.Contains(with, `"$prompt" $(bat-agent channel-flag 2>/dev/null)`) {
		t.Fatal("the channel flag must come last, after the prompt")
	}
}

func TestValidModel(t *testing.T) {
	for model, want := range map[string]bool{"": true, "opus": true, "claude-opus-5-5": true, "opus; rm -rf": false, "Opus": false, "opus[1m]": false} {
		if validModel(model) != want {
			t.Fatalf("validModel(%q) != %v", model, want)
		}
	}
}

func TestSessionStartScriptName(t *testing.T) {
	script := sessionStartScript("abcdef12-0000-4000-8000-000000000000", "/home/user", "hi", launchOptions{name: "Check CI 'main'\n$(rm -rf ~)"}, []byte("{}"))
	if !strings.Contains(script, "exec claude --name 'Check CI main (rm -rf )' --session-id") {
		t.Fatalf("unexpected name flag in %s", script)
	}
	if strings.Contains(sessionStartScript("abcdef12-0000-4000-8000-000000000000", "/home/user", "hi", launchOptions{}, []byte("{}")), "--name") {
		t.Fatal("unexpected name flag")
	}
}
