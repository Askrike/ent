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
	if got := truncateCell("\x1b[1ment-worker-2-europe\x1b[0m", 8); got != "\x1b[1ment-wor…\x1b[0m" {
		t.Fatalf("got %q", got)
	}
	if got := truncateCell("ent-worker-2-europe", 8); got != "ent-wor…" {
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

func TestTruncateCellKeepsStylesWhereTheyWere(t *testing.T) {
	cell := "\x1b[32msucceeded\x1b[0m 17m ago"
	if got, want := truncateCell(cell, 16), "\x1b[32msucceeded\x1b[0m 17m a…"; got != want {
		t.Fatalf("truncateCell(%q) = %q, want %q", cell, got, want)
	}
	if got := visibleWidth(truncateCell(cell, 12)); got != 12 {
		t.Fatalf("visible width %d, want 12", got)
	}
}

func TestShrinkColumnsLetsTheLastColumnGiveWayOnlyWhenThatMakesTheTableFit(t *testing.T) {
	widths := []int{16, 7, 16, 14, 6, 16}
	shrinkColumns(widths, 80)
	if widths[5] != 6 || widths[2] != 16 {
		t.Fatalf("got %v", widths)
	}
	widths = []int{40, 7, 30}
	shrinkColumns(widths, 50)
	if widths[2] != narrowestShrunkColumn {
		t.Fatalf("cut the last column of a table that cannot fit anyway: %v", widths)
	}
}

func TestOptionalColumnsThatAreEmptyEverywhereAreLeftOut(t *testing.T) {
	header, rows := withoutEmptyColumns([]string{"NAME", "TITLE", "STATUS"}, [][]string{{"a", "", "on"}, {"b", "", "off"}}, "TITLE", "MISSING")
	if len(header) != 2 || header[1] != "STATUS" || len(rows[0]) != 2 || rows[1][1] != "off" {
		t.Fatalf("got %v %v", header, rows)
	}
	header, rows = withoutEmptyColumns([]string{"NAME", "TITLE"}, [][]string{{"a", ""}, {"b", "Nightly"}}, "TITLE")
	if len(header) != 2 || rows[1][1] != "Nightly" {
		t.Fatalf("dropped a column with a value: %v %v", header, rows)
	}
}

func TestShrinkColumnsCutsTheWideColumnsEvenlyInsteadOfOneToTheFloor(t *testing.T) {
	widths := []int{8, 50, 36, 7}
	shrinkColumns(widths, 80)
	if widths[1] != 28 || widths[2] != 28 {
		t.Fatalf("got %v", widths)
	}
}
