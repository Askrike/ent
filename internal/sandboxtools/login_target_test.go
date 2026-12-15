package sandboxtools

import (
	"os"
	"os/exec"
	"slices"
	"testing"
)

func TestLoginTargetPrefersTheSitePageAndThenTheFocusedOne(t *testing.T) {
	pages := []cdpTarget{
		{TargetID: "test-tab", URL: "http://127.0.0.1:8765/", BrowserContextID: "isolated"},
		{TargetID: "google-default", URL: "https://accounts.google.com/signup", BrowserContextID: "default"},
		{TargetID: "github", URL: "https://github.com/", BrowserContextID: "default"},
	}
	legacy := toolWindows{contexts: []string{"isolated"}}
	tiers := loginTargetTiers(pages, legacy, nil, []string{"google.com"})
	if len(tiers[0]) != 0 || len(tiers[1]) != 0 || len(tiers[2]) != 0 || !slices.Equal(tiers[3], []string{"google-default"}) {
		t.Fatalf("tiers = %v: the page on the login's site must win over an unrelated tab", tiers)
	}
	tiers = loginTargetTiers(pages, legacy, []string{"gone", "github"}, []string{"linear.app"})
	if !slices.Equal(tiers[2], []string{"github"}) || !slices.Equal(tiers[4], []string{"test-tab", "google-default", "github"}) {
		t.Fatalf("tiers = %v", tiers)
	}
	focus := map[string]pageFocus{"github": {Focused: true, Visible: true}, "google-default": {Visible: true}}
	focusOf := func(id string) pageFocus { return focus[id] }
	if got := frontmost(tiers[4], focusOf); got != "github" {
		t.Fatalf("frontmost = %s, want the focused tab, not the first one Chrome lists", got)
	}
	delete(focus, "github")
	if got := frontmost(tiers[4], focusOf); got != "google-default" {
		t.Fatalf("frontmost = %s, want the visible tab", got)
	}
	if got := frontmost(tiers[4], func(string) pageFocus { return pageFocus{} }); got != "test-tab" {
		t.Fatalf("frontmost = %s", got)
	}
}

func TestLoginTargetPrefersThisSessionsWindowInTheSharedProfile(t *testing.T) {
	dir := t.TempDir()
	mine := &windowRegistry{dir: dir, session: "me", pid: os.Getpid()}
	mine.save([]string{"my-outlook"})
	other := &windowRegistry{dir: dir, session: "someone-else", pid: os.Getppid()}
	other.save([]string{"their-outlook"})
	gone := &windowRegistry{dir: dir, session: "me", pid: deadPID(t)}
	gone.save([]string{"stale"})
	pages := []cdpTarget{
		{TargetID: "their-outlook", URL: "https://outlook.live.com/mail/"},
		{TargetID: "my-outlook", URL: "https://outlook.live.com/mail/"},
		{TargetID: "stale", URL: "https://outlook.live.com/mail/"},
	}
	tiers := loginTargetTiers(pages, browserToolWindows(dir, "me", nil), nil, []string{"live.com"})
	if !slices.Equal(tiers[0], []string{"my-outlook"}) || !slices.Equal(tiers[1], []string{"my-outlook", "their-outlook"}) {
		t.Fatalf("tiers = %v: fill_secret must type into this session's window, never another session's", tiers)
	}
	targets, files := abandonedWindows(dir)
	if !slices.Equal(targets, []string{"stale"}) || len(files) != 1 {
		t.Fatalf("abandoned = %v %v: windows of a dead browser tool must be closed", targets, files)
	}
}

func deadPID(t *testing.T) int {
	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		t.Skip("cannot start a process")
	}
	return cmd.Process.Pid
}
