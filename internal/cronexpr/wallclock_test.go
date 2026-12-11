package cronexpr

import (
	"testing"
	"time"
)

func TestNextInKeepsDailyRunsAcrossDST(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Stockholm")
	daily, _ := Parse("30 2 * * *")
	hourly, _ := Parse("0 * * * *")
	cases := []struct {
		name  string
		s     Schedule
		after time.Time
		want  []string
	}{
		{"spring gap runs at the end of the gap", daily, time.Date(2027, 3, 27, 12, 0, 0, 0, loc), []string{"2027-03-28T03:00:00+02:00", "2027-03-29T02:30:00+02:00"}},
		{"fall back runs once", daily, time.Date(2027, 10, 30, 12, 0, 0, 0, loc), []string{"2027-10-31T02:30:00+01:00", "2027-11-01T02:30:00+01:00"}},
		{"hourly follows real time through fall back", hourly, time.Date(2027, 10, 31, 1, 30, 0, 0, loc), []string{"2027-10-31T02:00:00+02:00", "2027-10-31T02:00:00+01:00", "2027-10-31T03:00:00+01:00"}},
	}
	for _, c := range cases {
		at := c.after
		for _, want := range c.want {
			at = c.s.NextIn(at, loc)
			if got := at.Format(time.RFC3339); got != want {
				t.Errorf("%s: got %s, want %s", c.name, got, want)
			}
		}
	}
}
