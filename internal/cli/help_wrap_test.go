package cli

import (
	"strings"
	"testing"
)

func TestHelpTextWrapsAtWordsAndHangsOptionLinesUnderTheirDescription(t *testing.T) {
	text := "Copies a sandbox's disk into a new sandbox on the same worker, with the same size.\n  -c, --continue   an indented line that is far too long to fit but stays exactly as written here"
	got := wrapHelpText(text, 40)
	for _, line := range strings.Split(got, "\n") {
		if len([]rune(line)) > 40 {
			t.Fatalf("line %q is wider than 40", line)
		}
	}
	if !strings.Contains(got, "Copies a sandbox's disk into a new\nsandbox") {
		t.Fatalf("not wrapped at a word: %q", got)
	}
	if !strings.HasSuffix(got, "\n  -c, --continue   an indented line that\n                   is far too long to\n                   fit but stays exactly\n                   as written here") {
		t.Fatalf("option line not hung under its description: %q", got)
	}
	if wrapHelpText(text, 0) != text {
		t.Fatal("piped help must stay unwrapped")
	}
}
