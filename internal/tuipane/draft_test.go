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
