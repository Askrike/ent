package cronexpr

import (
	"testing"
	"time"
)

func TestNext(t *testing.T) {
	base := time.Date(2026, 12, 8, 0, 52, 30, 0, time.UTC)
	cases := []struct {
		expr string
		want time.Time
	}{
		{"0 1 * * *", time.Date(2026, 12, 8, 1, 0, 0, 0, time.UTC)},
		{"*/5 * * * *", time.Date(2026, 12, 8, 0, 55, 0, 0, time.UTC)},
		{"57 8 * * 1-5", time.Date(2026, 12, 8, 8, 57, 0, 0, time.UTC)},
		{"0 9 * * sat", time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)},
		{"0 0 1 jan *", time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)},
		{"0 0 13 * 5", time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)},
		{"0 0 * * 7", time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)},
		{"@hourly", time.Date(2026, 12, 8, 1, 0, 0, 0, time.UTC)},
		{"17 3 31 12 *", time.Date(2026, 12, 31, 3, 17, 0, 0, time.UTC)},
		{"0 0 30 2 *", time.Time{}},
	}
	for _, c := range cases {
		s, err := Parse(c.expr)
		if err != nil {
			t.Fatalf("%s: %v", c.expr, err)
		}
		if got := s.Next(base); !got.Equal(c.want) {
			t.Errorf("%s: next = %v, want %v", c.expr, got, c.want)
		}
	}
}

func TestParseErrors(t *testing.T) {
	for _, expr := range []string{"", "* * * *", "60 * * * *", "* 24 * * *", "*/0 * * * *", "5-1 * * * *", "x * * * *"} {
		if _, err := Parse(expr); err == nil {
			t.Errorf("%q parsed", expr)
		}
	}
}

func TestParseErrorsNameTheField(t *testing.T) {
	for expr, want := range map[string]string{
		"61 * * * *": `the minute "61" is not between 0 and 59`,
		"0 9 * * 8":  `the day of the week "8" is not between 0 and 7`,
	} {
		if _, err := Parse(expr); err == nil || err.Error() != want {
			t.Errorf("%q: got %v, want %q", expr, err, want)
		}
	}
}

func TestBetween(t *testing.T) {
	s, _ := Parse("*/15 * * * *")
	from := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	if runs := s.Between(from, from.Add(time.Hour), 100); len(runs) != 3 {
		t.Errorf("runs = %v", runs)
	}
	if runs := s.Between(from, from.Add(24*time.Hour), 10); len(runs) != 10 {
		t.Errorf("limit not applied: %d", len(runs))
	}
}

func TestDescribe(t *testing.T) {
	cases := map[string]string{
		"0 1 * * *":         "Every day at 01:00",
		"*/5 * * * *":       "Every 5 minutes",
		"* * * * *":         "Every minute",
		"7 * * * *":         "Every hour at :07",
		"0 */6 * * *":       "Every 6 hours at :00",
		"57 8 * * 1-5":      "Weekdays at 08:57",
		"0 9,17 * * *":      "Every day at 09:00 and 17:00",
		"30 2 * * 0":        "On Sundays at 02:30",
		"0 0 1 * *":         "On the 1st at 00:00",
		"17 3 31 12 *":      "On the 31st in December at 03:17",
		"*/10 * * * 6,0":    "Every 10 minutes, weekends",
		"1,2,3,5,8 * * * *": "At minute 1–3, 5 and 8",
		"15 11 1-24 12 *":   "On days 1–24 in December at 11:15",
		"0 0 1,5,9,20 * *":  "On days 1, 5, 9 and 20 at 00:00",
		"0 9-17 * * 1-5":    "Every hour from 09:00 to 17:00, weekdays",
		"*/5 9-17 * * *":    "Every 5 minutes from 09:00 to 17:59",
		"0 0 1 * 1":         "On the 1st or on Mondays at 00:00",
		"0 0 * 3-6 *":       "In March–June at 00:00",
		"15 2 * * 1,3,5":    "On Mondays, Wednesdays and Fridays at 02:15",
	}
	for expr, want := range cases {
		s, err := Parse(expr)
		if err != nil {
			t.Fatalf("%s: %v", expr, err)
		}
		if got := s.Describe(); got != want {
			t.Errorf("%s: %q, want %q", expr, got, want)
		}
	}
}

func TestDescribeCalendar(t *testing.T) {
	cases := map[string]string{
		"*-*-* 03:15:00":           "Every day at 03:15",
		"Mon *-*-* 09:00:00":       "On Mondays at 09:00",
		"Mon..Fri *-*-* 08:30":     "Weekdays at 08:30",
		"daily":                    "Every day at 00:00",
		"weekly":                   "On Mondays at 00:00",
		"*:0/15":                   "Every 15 minutes",
		"*-*-01 04:00:00":          "On the 1st at 04:00",
		"*-12-01..24 11:15:00":     "On days 1–24 in December at 11:15",
		"*-*-* 06:00; *-*-* 18:00": "Every day at 06:00; and every day at 18:00",
		"2027-01-01 00:00:00":      "",
		"*-*-* *:*:*":              "",
		"*-*-* 03:15:00 UTC":       "",
	}
	for expr, want := range cases {
		if got := DescribeCalendar(expr); got != want {
			t.Errorf("%q: %q, want %q", expr, got, want)
		}
	}
}
