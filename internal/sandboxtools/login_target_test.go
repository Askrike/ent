package sandboxtools

import (
	"slices"
	"testing"
)

func TestLoginTargetPrefersTheSitePageAndThenTheFocusedOne(t *testing.T) {
	pages := []cdpTarget{
		{TargetID: "test-tab", URL: "http://127.0.0.1:8765/", BrowserContextID: "isolated"},
		{TargetID: "google-default", URL: "https://accounts.google.com/signup", BrowserContextID: "default"},
		{TargetID: "github", URL: "https://github.com/", BrowserContextID: "default"},
	}
	tiers := loginTargetTiers(pages, []string{"isolated"}, nil, []string{"google.com"})
	if len(tiers[0]) != 0 || len(tiers[1]) != 0 || !slices.Equal(tiers[2], []string{"google-default"}) {
		t.Fatalf("tiers = %v: the page on the login's site must win over an unrelated tab", tiers)
	}
	tiers = loginTargetTiers(pages, []string{"isolated"}, []string{"gone", "github"}, []string{"linear.app"})
	if !slices.Equal(tiers[1], []string{"github"}) || !slices.Equal(tiers[3], []string{"test-tab", "google-default", "github"}) {
		t.Fatalf("tiers = %v", tiers)
	}
	focus := map[string]pageFocus{"github": {Focused: true, Visible: true}, "google-default": {Visible: true}}
	focusOf := func(id string) pageFocus { return focus[id] }
	if got := frontmost(tiers[3], focusOf); got != "github" {
		t.Fatalf("frontmost = %s, want the focused tab, not the first one Chrome lists", got)
	}
	delete(focus, "github")
	if got := frontmost(tiers[3], focusOf); got != "google-default" {
		t.Fatalf("frontmost = %s, want the visible tab", got)
	}
	if got := frontmost(tiers[3], func(string) pageFocus { return pageFocus{} }); got != "test-tab" {
		t.Fatalf("frontmost = %s", got)
	}
}
