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

func TestDurationDefaultsReadLikeTheyAreTyped(t *testing.T) {
	for in, want := range map[string]string{"30m0s": "30m", "2h0m0s": "2h", "168h0m0s": "168h", "1h30m0s": "1h30m", "45s": "45s", "0s": "0s"} {
		if got := shortDuration(in); got != want {
			t.Fatalf("shortDuration(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFlagsWrapOnlyWhereTheirDescriptionsHaveRoom(t *testing.T) {
	if flagWidth(79) != 79 || flagWidth(49) != 0 || flagWidth(0) != 0 {
		t.Fatalf("got %d %d %d", flagWidth(79), flagWidth(49), flagWidth(0))
	}
}
