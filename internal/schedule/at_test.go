package schedule

import (
	"testing"
	"time"
)

func TestParseAt(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Stockholm")
	now := time.Date(2026, 12, 11, 13, 46, 0, 0, loc)
	cases := map[string]string{
		"16:00":                     "2026-12-11T16:00:00+01:00",
		"4pm":                       "2026-12-11T16:00:00+01:00",
		"at 9:30":                   "2026-12-12T09:30:00+01:00",
		"tomorrow 9:00":             "2026-12-12T09:00:00+01:00",
		"tomorrow at 9am":           "2026-12-12T09:00:00+01:00",
		"in 2h":                     "2026-12-11T15:46:00+01:00",
		"in 90 minutes":             "2026-12-11T15:16:00+01:00",
		"in 1h30m":                  "2026-12-11T15:16:00+01:00",
		"2026-12-24T08:00:00Z":      "2026-12-24T09:00:00+01:00",
		"2026-12-24 08:00":          "2026-12-24T08:00:00+01:00",
		"noon":                      "2026-12-12T12:00:00+01:00",
		"12:15 tomorrow":            "2026-12-12T12:15:00+01:00",
		"2026-12-20T10:00:00+01:00": "2026-12-20T10:00:00+01:00",
	}
	for in, want := range cases {
		got, err := ParseAt(in, now, loc)
		if err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		if g := got.In(loc).Format(time.RFC3339); g != want {
			t.Errorf("%q: got %s, want %s", in, g, want)
		}
	}
	for _, bad := range []string{"", "soon", "25:00", "at teatime"} {
		if _, err := ParseAt(bad, now, loc); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestParseAtSpringForwardGap(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Stockholm")
	now := time.Date(2027, 3, 27, 12, 0, 0, 0, loc)
	got, err := ParseAt("tomorrow 2:30", now, loc)
	if err != nil || got.Format(time.RFC3339) != "2027-03-28T03:00:00+02:00" {
		t.Fatalf("got %s %v", got.Format(time.RFC3339), err)
	}
}

func TestParseEveryAndFormat(t *testing.T) {
	for in, want := range map[string]time.Duration{"30m": 30 * time.Minute, "2h": 2 * time.Hour, "1d": 24 * time.Hour} {
		got, err := ParseEvery(in)
		if err != nil || got != want || FormatDuration(got) != in {
			t.Errorf("%q: %s %v %s", in, got, err, FormatDuration(got))
		}
	}
}

func TestDescribe(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Stockholm")
	now := time.Date(2026, 12, 11, 13, 46, 0, 0, loc)
	cases := map[string]string{
		"0 9 * * 1-5":  "Weekdays 09:00 CET",
		"30 7 * * *":   "Daily 07:30 CET",
		"0 * * * *":    "Hourly at :00",
		"*/15 * * * *": "Every 15 minutes",
		"0 8 * * 1":    "Mondays 08:00 CET",
		"0 6 1 * *":    "Monthly on day 1 at 06:00 CET",
	}
	for expr, want := range cases {
		if got := DescribeCron(expr, loc, now); got != want {
			t.Errorf("%s: %q, want %q", expr, got, want)
		}
	}
	if got := DescribeOnce(time.Date(2026, 12, 11, 16, 0, 0, 0, loc), loc, now); got != "Once · today 16:00 CET" {
		t.Errorf("once: %q", got)
	}
}
