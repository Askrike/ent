package server

import "testing"

func TestPreviewKeepsLineBreaksSoTheDashboardCanReadMarkdown(t *testing.T) {
	got := replyPreview("All steps are done.\n\n| # | Step |\n|---|---|\n|  1 |   Todo |\n")
	want := "All steps are done.\n| # | Step |\n|---|---|\n| 1 | Todo |"
	if got != want {
		t.Fatalf("preview = %q, want %q", got, want)
	}
}
