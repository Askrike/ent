package server

import (
	"testing"

	"github.com/Askrike/ent/internal/store"
)

func TestRoutineLabelMatchesTheDashboard(t *testing.T) {
	cases := map[store.RoutineRecord]string{
		{Name: "us-routines-start"}:                  "Us routines start",
		{Name: "nightly_backup"}:                     "Nightly backup",
		{Name: "ci"}:                                 "Ci",
		{Name: "étape-un"}:                           "Étape un",
		{Name: "nightly", Title: "Check CI on main"}: "Check CI on main",
		{Name: "--"}:                                 "--",
	}
	for record, want := range cases {
		if got := routineLabel(record); got != want {
			t.Errorf("routineLabel(%q, %q) = %q, want %q", record.Name, record.Title, got, want)
		}
	}
}
