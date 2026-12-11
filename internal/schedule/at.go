package schedule

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	inPattern    = regexp.MustCompile(`^in\s+(\d+)\s*(m|min|mins|minute|minutes|h|hr|hrs|hour|hours|d|day|days)$`)
	clockPattern = regexp.MustCompile(`^(\d{1,2})(?::(\d{2}))?\s*(am|pm)?$`)
	dayWords     = map[string]int{"today": 0, "tonight": 0, "tomorrow": 1}
)

func parseClock(text string) (int, int, bool) {
	m := clockPattern.FindStringSubmatch(text)
	if m == nil {
		return 0, 0, false
	}
	hour, _ := strconv.Atoi(m[1])
	minute := 0
	if m[2] != "" {
		minute, _ = strconv.Atoi(m[2])
	}
	switch m[3] {
	case "am":
		if hour == 12 {
			hour = 0
		}
	case "pm":
		if hour < 12 {
			hour += 12
		}
	}
	if hour > 23 || minute > 59 || (m[3] != "" && (hour > 23 || m[1] == "0")) {
		return 0, 0, false
	}
	return hour, minute, true
}

func wallClock(day time.Time, hour, minute int, loc *time.Location) time.Time {
	t := time.Date(day.Year(), day.Month(), day.Day(), hour, minute, 0, 0, loc)
	if t.Hour() != hour || t.Minute() != minute {
		start, _ := t.ZoneBounds()
		return start
	}
	return t
}

func ParseAt(text string, now time.Time, loc *time.Location) (time.Time, error) {
	raw := strings.TrimSpace(text)
	lower := strings.ToLower(strings.Join(strings.Fields(raw), " "))
	if lower == "" {
		return time.Time{}, fmt.Errorf("a time is required")
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04"} {
		if layout == time.RFC3339 {
			if t, err := time.Parse(layout, raw); err == nil {
				return t, nil
			}
			continue
		}
		if t, err := time.ParseInLocation(layout, raw, loc); err == nil {
			return t, nil
		}
	}
	if m := inPattern.FindStringSubmatch(lower); m != nil {
		n, _ := strconv.Atoi(m[1])
		unit := time.Minute
		switch m[2][0] {
		case 'h':
			unit = time.Hour
		case 'd':
			unit = 24 * time.Hour
		}
		return now.Add(time.Duration(n) * unit), nil
	}
	if d, err := time.ParseDuration(strings.TrimPrefix(lower, "in ")); err == nil && strings.HasPrefix(lower, "in ") {
		return now.Add(d), nil
	}
	local := now.In(loc)
	offset, explicitDay := 0, false
	rest := lower
	for word, days := range dayWords {
		if after, ok := strings.CutPrefix(rest, word); ok {
			offset, explicitDay, rest = days, true, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(after), "at"))
			break
		}
	}
	if !explicitDay {
		if before, ok := strings.CutSuffix(rest, " tomorrow"); ok {
			offset, explicitDay, rest = 1, true, before
		} else if before, ok := strings.CutSuffix(rest, " today"); ok {
			explicitDay, rest = true, before
		}
		rest = strings.TrimSpace(strings.TrimPrefix(rest, "at "))
	}
	if rest == "noon" {
		rest = "12:00"
	}
	if rest == "midnight" {
		rest, offset = "0:00", offset+1
	}
	if date, err := time.ParseInLocation("2006-01-02", rest, loc); err == nil {
		return date.Add(9 * time.Hour), nil
	}
	hour, minute, ok := parseClock(rest)
	if !ok {
		return time.Time{}, fmt.Errorf("could not read %q as a time; use 16:00, tomorrow 9:00, in 2h or an ISO 8601 time", text)
	}
	at := wallClock(local.AddDate(0, 0, offset), hour, minute, loc)
	if !explicitDay && !at.After(local) {
		at = wallClock(local.AddDate(0, 0, 1), hour, minute, loc)
	}
	return at, nil
}

func ParseEvery(text string) (time.Duration, error) {
	lower := strings.ToLower(strings.TrimSpace(text))
	if n, ok := strings.CutSuffix(lower, "d"); ok {
		days, err := strconv.Atoi(n)
		if err == nil && days > 0 {
			return time.Duration(days) * 24 * time.Hour, nil
		}
	}
	d, err := time.ParseDuration(lower)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("could not read %q as an interval; use 30m, 2h or 1d", text)
	}
	return d, nil
}

func FormatDuration(d time.Duration) string {
	switch {
	case d%(24*time.Hour) == 0:
		return fmt.Sprintf("%dd", d/(24*time.Hour))
	case d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	case d%time.Minute == 0:
		return fmt.Sprintf("%dm", d/time.Minute)
	}
	return d.String()
}

func Echo(at time.Time, loc *time.Location) string {
	local := at.In(loc)
	name, _ := local.Zone()
	out := local.Format("Mon 2 Jan 15:04") + " " + name
	if loc != time.UTC {
		out += " (" + at.UTC().Format("15:04") + " UTC)"
	}
	return out
}
