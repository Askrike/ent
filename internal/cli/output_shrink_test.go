package cli

import "testing"

func TestShrinkColumnsCutsTheWidestColumnToFitTheTerminal(t *testing.T) {
	widths := []int{8, 40, 8}
	shrinkColumns(widths, 50)
	if widths[0] != 8 || widths[1] != 28 || widths[2] != 8 {
		t.Fatalf("got %v", widths)
	}
	widths = []int{8, 40, 8}
	shrinkColumns(widths, 20)
	if widths[1] != narrowestShrunkColumn {
		t.Fatalf("shrank below the narrowest width: %v", widths)
	}
}

func TestTruncateCellKeepsItsStyle(t *testing.T) {
	if got := truncateCell("\x1b[1mbat-worker-2-europe\x1b[0m", 8); got != "\x1b[1mbat-wor…\x1b[0m" {
		t.Fatalf("got %q", got)
	}
	if got := truncateCell("bat-worker-2-europe", 8); got != "bat-wor…" {
		t.Fatalf("got %q", got)
	}
}

func TestShrinkColumnsNeverCutsTheNameColumn(t *testing.T) {
	widths := []int{40, 8, 8}
	shrinkColumns(widths, 30)
	if widths[0] != 40 {
		t.Fatalf("cut the names people type: %v", widths)
	}
}
