package schedule

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

var dayNames = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}

var monthNames = []string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}

var monthAliases = map[string]int{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6, "jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12}

var dayAliases = map[string]int{"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6}

func zoneName(loc *time.Location, at time.Time) string {
	name, _ := at.In(loc).Zone()
	return name
}

type cronSpan struct{ from, to int }

func fieldValue(text string, aliases map[string]int) (int, bool) {
	if v, ok := aliases[strings.ToLower(text)]; ok {
		return v, true
	}
	v, err := strconv.Atoi(text)
	return v, err == nil
}

func parseSpans(field string, aliases map[string]int, lo, hi int) ([]cronSpan, bool) {
	var spans []cronSpan
	for _, piece := range strings.Split(field, ",") {
		from, to, isRange := strings.Cut(piece, "-")
		a, ok := fieldValue(from, aliases)
		if !ok {
			return nil, false
		}
		b := a
		if isRange {
			if b, ok = fieldValue(to, aliases); !ok {
				return nil, false
			}
		}
		if a < lo || b > hi || a > b {
			return nil, false
		}
		spans = append(spans, cronSpan{a, b})
	}
	return spans, len(spans) > 0
}

func joinWords(words []string) string {
	switch len(words) {
	case 0:
		return ""
	case 1:
		return words[0]
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}

func ordinal(n int) string {
	suffix := "th"
	if n%100 < 11 || n%100 > 13 {
		switch n % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return strconv.Itoa(n) + suffix
}

func spanWords(spans []cronSpan, word func(int) string) string {
	var out []string
	for _, s := range spans {
		if s.from == s.to {
			out = append(out, word(s.from))
		} else {
			out = append(out, word(s.from)+"–"+word(s.to))
		}
	}
	return joinWords(out)
}

func daysOfWeek(field string) (string, bool) {
	spans, ok := parseSpans(field, dayAliases, 0, 7)
	if !ok {
		return "", false
	}
	set := map[int]bool{}
	for _, s := range spans {
		for d := s.from; d <= s.to; d++ {
			set[d%7] = true
		}
	}
	var days []int
	for d := 0; d < 7; d++ {
		if set[d] {
			days = append(days, d)
		}
	}
	key := fmt.Sprint(days)
	switch {
	case len(days) == 7:
		return "day", true
	case key == "[1 2 3 4 5]":
		return "weekday", true
	case key == "[0 6]":
		return "weekend day", true
	case len(days) == 1:
		return dayNames[days[0]], true
	}
	var short []string
	for _, d := range days {
		short = append(short, dayNames[d][:3])
	}
	return joinWords(short), true
}

func DescribeCron(expr string, loc *time.Location, now time.Time) string {
	fields := strings.Fields(expr)
	fallback := "cron " + expr + " " + zoneName(loc, now)
	if len(fields) != 5 {
		return "cron " + expr
	}
	minute, hour, dom, month, dow := fields[0], fields[1], fields[2], fields[3], fields[4]
	allDays := dom == "*" && month == "*" && dow == "*"
	if after, ok := strings.CutPrefix(minute, "*/"); ok && hour == "*" && allDays {
		if n, err := strconv.Atoi(after); err == nil && n > 0 {
			return fmt.Sprintf("Every %d minutes", n)
		}
	}
	m, errM := strconv.Atoi(minute)
	if errM != nil || m < 0 || m > 59 {
		return fallback
	}
	if hour == "*" && allDays {
		return fmt.Sprintf("Every hour at :%02d", m)
	}
	if after, ok := strings.CutPrefix(hour, "*/"); ok && allDays {
		if n, err := strconv.Atoi(after); err == nil && n > 0 {
			return fmt.Sprintf("Every %d hours at :%02d", n, m)
		}
	}
	var clocks []string
	for _, piece := range strings.Split(hour, ",") {
		h, err := strconv.Atoi(piece)
		if err != nil || h < 0 || h > 23 {
			return fallback
		}
		clocks = append(clocks, fmt.Sprintf("%02d:%02d", h, m))
	}
	at := joinWords(clocks) + " " + zoneName(loc, now)

	var months []cronSpan
	if month != "*" {
		var ok bool
		if months, ok = parseSpans(month, monthAliases, 1, 12); !ok {
			return fallback
		}
	}
	var days []cronSpan
	if dom != "*" {
		var ok bool
		if days, ok = parseSpans(dom, nil, 1, 31); !ok {
			return fallback
		}
	}
	if dom != "*" && dow != "*" {
		return fallback
	}

	if dom != "*" && len(months) == 1 && months[0].from == months[0].to {
		mon := monthNames[months[0].from-1][:3]
		if len(days) == 1 && days[0].from == days[0].to {
			return fmt.Sprintf("Every year on %s %d at %s", mon, days[0].from, at)
		}
		return fmt.Sprintf("Every day at %s, %s %s", at, mon, spanWords(days, strconv.Itoa))
	}

	var base string
	switch {
	case dom != "*":
		base = fmt.Sprintf("Every month on the %s at %s", spanWords(days, ordinal), at)
	case dow == "*":
		base = "Every day at " + at
	default:
		words, ok := daysOfWeek(dow)
		if !ok {
			return fallback
		}
		base = "Every " + words + " at " + at
	}
	if len(months) == 0 {
		return base
	}
	if len(months) == 1 && months[0].from == months[0].to {
		return base + " in " + monthNames[months[0].from-1]
	}
	return base + " in " + spanWords(months, func(n int) string { return monthNames[n-1][:3] })
}

func DescribeOnce(at time.Time, loc *time.Location, now time.Time) string {
	local, today := at.In(loc), now.In(loc)
	zone := zoneName(loc, at)
	day := local.Format("Mon 2 Jan")
	switch {
	case sameDay(local, today):
		day = "today"
	case sameDay(local, today.AddDate(0, 0, 1)):
		day = "tomorrow"
	}
	return fmt.Sprintf("Once · %s %s %s", day, local.Format("15:04"), zone)
}

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

func plural(n int64, unit string) string {
	if n == 1 {
		return unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

func DescribeEvery(d time.Duration) string {
	switch {
	case d >= 24*time.Hour && d%(24*time.Hour) == 0:
		return "Every " + plural(int64(d/(24*time.Hour)), "day")
	case d >= time.Hour && d%time.Hour == 0:
		return "Every " + plural(int64(d/time.Hour), "hour")
	case d >= time.Minute && d%time.Minute == 0:
		return "Every " + plural(int64(d/time.Minute), "minute")
	}
	return "Every " + FormatDuration(d)
}
