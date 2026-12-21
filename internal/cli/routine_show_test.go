package cli

import "testing"

func TestRoutineFieldsWrapUnderTheirValueColumn(t *testing.T) {
	got := fieldLines("prompt", "read the findings and write the report\nthen stop", 30)
	want := "prompt   read the findings and\n         write the report\n         then stop\n"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if got := fieldLines("where", "", 30); got != "where\n" {
		t.Fatalf("empty value: %q", got)
	}
}
