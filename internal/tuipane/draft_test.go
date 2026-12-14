package tuipane

import (
	"os"
	"testing"
)

func screen(t *testing.T, name string) string {
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestInputDraftOnRealPanes(t *testing.T) {
	cases := []struct{ file, want string }{
		{"pane-empty.ansi", ""},
		{"pane-draft.ansi", "my real draft"},
		{"pane-multi.ansi", "line one\nline two"},
		{"pane-suggestion.ansi", ""},
	}
	for _, c := range cases {
		got, ok := InputDraft(screen(t, c.file))
		if !ok || got != c.want {
			t.Fatalf("%s: got %q ok=%v, want %q", c.file, got, ok, c.want)
		}
	}
}

func TestInputDraftWithoutABox(t *testing.T) {
	for _, s := range []string{"", "plain shell prompt $ ", "────────────────────────────────\nno prompt marker\n────────────────────────────────"} {
		if _, ok := InputDraft(s); ok {
			t.Fatalf("%q: parsed a box that isn't there", s)
		}
	}
}

func TestAtInputBoxTellsADialogFromThePrompt(t *testing.T) {
	if AtInputBox(screen(t, "pane-dialog.ansi")) {
		t.Fatal("an open /model dialog read as the prompt")
	}
	if !AtInputBox(screen(t, "pane-after-dialog.ansi")) {
		t.Fatal("the prompt after the dialog closed did not read as the prompt")
	}
	if AtInputBox("──────────────────────────────\n❯ \n──────────────────────────────\n✻ Thinking… (esc to interrupt)\n") {
		t.Fatal("a working Claude read as at its prompt")
	}
}

func TestInputDraftUnderANamedSessionRule(t *testing.T) {
	screen := "● Green\n" +
		"──────────────────────────────────────────────────────────── write-hello-file-test ─\n" +
		"❯ half typed\n" +
		"────────────────────────────────────────────────────────────────────────────────────\n" +
		"  ⏵⏵ auto mode on (shift+tab to cycle)\n"
	if draft, ok := InputDraft(screen); !ok || draft != "half typed" {
		t.Fatalf("got %q %v", draft, ok)
	}
}

func TestInputDraftUnderANamedSessionRuleOnAColourScreen(t *testing.T) {
	screen, err := os.ReadFile("testdata/named-session-box.ansi")
	if err != nil {
		t.Fatal(err)
	}
	if draft, ok := InputDraft(string(screen)); !ok || draft != "half typed" {
		t.Fatalf("got %q %v", draft, ok)
	}
}

func TestInputDraftKeepsShellMode(t *testing.T) {
	screen, err := os.ReadFile("testdata/shell-mode-draft.ansi")
	if err != nil {
		t.Fatal(err)
	}
	draft, ok := InputDraft(string(screen))
	if !ok || draft != "!echo bashdraft" || !InShellMode(draft) {
		t.Fatalf("got %q %v", draft, ok)
	}
	empty := "────────────────────────────────────────\n!\n────────────────────────────────────────\n  ! for shell mode\n"
	if draft, ok := InputDraft(empty); !ok || draft != "!" {
		t.Fatalf("empty shell box: got %q %v", draft, ok)
	}
}
