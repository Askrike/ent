package cli

import (
	"os"
	"testing"
)

func TestGBKeepsFractions(t *testing.T) {
	cases := map[int]string{1536: "1.5", 4096: "4", 16384: "16", 1000: "1", 0: "0", 30200: "29.5"}
	for mb, want := range cases {
		if got := gb(mb); got != want {
			t.Errorf("gb(%d) = %q, want %q", mb, got, want)
		}
	}
}

func TestConfirmNeedsYesWithoutATerminal(t *testing.T) {
	if err := confirm(true, "Delete?"); err != nil {
		t.Fatalf("confirm with --yes: %v", err)
	}
	if isTTY(os.Stdin) {
		t.Skip("stdin is a terminal")
	}
	if err := confirm(false, "Delete?"); err == nil {
		t.Fatal("confirm without --yes and without a terminal should refuse")
	}
}
