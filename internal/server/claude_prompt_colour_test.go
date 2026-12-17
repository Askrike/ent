package server

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestColourScreenPromptIgnoresSuggestionsAndKeepsDrafts(t *testing.T) {
	cases := map[string]string{
		"pane-suggestion.ansi": "",
		"pane-draft.ansi":      "my real draft",
		"pane-empty.ansi":      "",
	}
	for file, want := range cases {
		raw, err := os.ReadFile("../tuipane/testdata/" + file)
		if err != nil {
			t.Fatal(err)
		}
		if got := colourScreenPrompt(string(raw)).Draft; got != want {
			t.Errorf("%s: draft %q, want %q", file, got, want)
		}
	}
}

func TestTmuxInsertScriptDoesNotSubmit(t *testing.T) {
	script := tmuxInsertScript("%3", "half typed")
	if strings.Contains(script, "Enter") || !regexp.MustCompile(`paste-buffer -p -d -b 'ent-input-[a-z0-9]+' -t '%3'`).MatchString(script) {
		t.Fatalf("script %s", script)
	}
	if !strings.HasSuffix(tmuxPasteScript("%3", "x"), "send-keys -t '%3' Enter") {
		t.Fatal("paste no longer submits")
	}
}
