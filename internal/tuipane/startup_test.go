package tuipane

import (
	"os"
	"testing"
)

func TestStartupQuestionFindsClaudesStartupDialogs(t *testing.T) {
	for file, want := range map[string]string{
		"testdata/startup-api-key.txt": "Detected a custom API key in your environment",
		"testdata/startup-trust.txt":   "Accessing workspace",
	} {
		screen, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		title, ok := StartupQuestion(string(screen))
		if !ok || title != want {
			t.Fatalf("%s: got %q, %v, want %q", file, title, ok, want)
		}
	}
}

func TestStartupQuestionIgnoresClaudesInputBox(t *testing.T) {
	for _, file := range []string{"testdata/pane-empty.ansi", "testdata/pane-draft.ansi"} {
		screen, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if title, ok := StartupQuestion(string(screen)); ok {
			t.Fatalf("%s: the input box is not a question, got %q", file, title)
		}
	}
}

func TestStartupQuestionIgnoresAScreenWithoutAnAnswerHint(t *testing.T) {
	if _, ok := StartupQuestion("\n  Claude Code v2\n  Loading…\n"); ok {
		t.Fatal("a loading screen is not a question")
	}
}

func TestPlainDropsHyperlinkEscapes(t *testing.T) {
	got := Plain("Files here can run code. \x1b]8;id=x;https://example.com/security\x1b\\Security guide\x1b]8;;\x1b\\ end\x07")
	if got != "Files here can run code. Security guide end\x07" {
		t.Fatalf("got %q", got)
	}
}
