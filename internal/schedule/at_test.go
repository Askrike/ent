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
		"0 9 * * 1-5":     "Every weekday at 09:00 CET",
		"0 9 * * mon-fri": "Every weekday at 09:00 CET",
		"30 7 * * *":      "Every day at 07:30 CET",
		"0 * * * *":       "Every hour at :00",
		"*/15 * * * *":    "Every 15 minutes",
		"5 */2 * * *":     "Every 2 hours at :05",
		"0 8 * * 1":       "Every Monday at 08:00 CET",
		"0 8 * * 0,6":     "Every weekend day at 08:00 CET",
		"0 8 * * 1,3,5":   "Every Mon, Wed and Fri at 08:00 CET",
		"0 9,17 * * *":    "Every day at 09:00 and 17:00 CET",
		"0 6 1 * *":       "Every month on the 1st at 06:00 CET",
		"0 6 1,15 * *":    "Every month on the 1st and 15th at 06:00 CET",
		"0 6 1-7 * *":     "Every month on the 1st–7th at 06:00 CET",
		"15 11 1-24 12 *": "Every day at 11:15 CET, Dec 1–24",
		"0 9 25 dec *":    "Every year on Dec 25 at 09:00 CET",
		"0 9 * 12 *":      "Every day at 09:00 CET in December",
		"0 9 1 1,7 *":     "Every month on the 1st at 09:00 CET in Jan and Jul",
		"0 9 */2 * *":     "cron 0 9 */2 * * CET",
		"0 9 L * *":       "cron 0 9 L * * CET",
	}
	for expr, want := range cases {
		if got := DescribeCron(expr, loc, now); got != want {
			t.Errorf("%s: %q, want %q", expr, got, want)
		}
	}
	for d, want := range map[time.Duration]string{2 * time.Hour: "Every 2 hours", 30 * time.Minute: "Every 30 minutes", 24 * time.Hour: "Every day", time.Hour: "Every hour"} {
		if got := DescribeEvery(d); got != want {
			t.Errorf("every %s: %q, want %q", d, got, want)
		}
	}
	if got := DescribeOnce(time.Date(2026, 12, 11, 16, 0, 0, 0, loc), loc, now); got != "Once · today 16:00 CET" {
		t.Errorf("once: %q", got)
	}
}
