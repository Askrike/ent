package server

import (
	"testing"
	"time"
)

func TestUntilWordsSaysHowFarAwayAReminderIs(t *testing.T) {
	cases := map[time.Duration]string{
		3*time.Minute + 50*time.Second: "4 minutes from now",
		20 * time.Second:               "1 minute from now",
		time.Hour + time.Minute:        "1 hour 1 minute from now",
		26*time.Hour + 5*time.Minute:   "1 day 2 hours from now",
		48 * time.Hour:                 "2 days from now",
	}
	for d, want := range cases {
		if got := untilWords(d); got != want {
			t.Errorf("%v: got %q, want %q", d, got, want)
		}
	}
}
