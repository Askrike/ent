package cronexpr

import (
	"strings"
)

var calendarShorthands = map[string]string{
	"minutely":     "* * * * *",
	"hourly":       "0 * * * *",
	"daily":        "0 0 * * *",
	"weekly":       "0 0 * * 1",
	"monthly":      "0 0 1 * *",
	"quarterly":    "0 0 1 1,4,7,10 *",
	"semiannually": "0 0 1 1,7 *",
	"yearly":       "0 0 1 1 *",
	"annually":     "0 0 1 1 *",
}

func DescribeCalendar(expr string) string {
	var described []string
	for _, part := range strings.Split(expr, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		cron, ok := CalendarToCron(part)
		if !ok {
			return ""
		}
		s, err := Parse(cron)
		if err != nil {
			return ""
		}
		described = append(described, s.Describe())
	}
	if len(described) == 0 {
		return ""
	}
	for i := 1; i < len(described); i++ {
		described[i] = strings.ToLower(described[i][:1]) + described[i][1:]
	}
	return strings.Join(described, "; and ")
}

func CalendarToCron(spec string) (string, bool) {
	spec = strings.TrimSpace(strings.ToLower(spec))
	if cron, ok := calendarShorthands[spec]; ok {
		return cron, true
	}
	fields := strings.Fields(spec)
	if n := len(fields); n > 0 && isZone(fields[n-1]) {
		return "", false
	}
	dow := "*"
	if len(fields) > 0 && !strings.ContainsAny(fields[0][:1], "0123456789*") {
		dow = strings.ReplaceAll(fields[0], "..", "-")
		fields = fields[1:]
	}
	date, clock := "*-*-*", "00:00:00"
	switch len(fields) {
	case 0:
	case 1:
		if strings.Contains(fields[0], ":") {
			clock = fields[0]
		} else {
			date = fields[0]
		}
	case 2:
		date, clock = fields[0], fields[1]
	default:
		return "", false
	}
	dateParts := strings.Split(date, "-")
	if len(dateParts) == 2 {
		dateParts = append([]string{"*"}, dateParts...)
	}
	if len(dateParts) != 3 {
		return "", false
	}
	clockParts := strings.Split(clock, ":")
	if len(clockParts) == 2 {
		clockParts = append(clockParts, "00")
	}
	if len(clockParts) != 3 || strings.TrimLeft(clockParts[2], "0") != "" {
		return "", false
	}
	if dateParts[0] != "*" {
		return "", false
	}
	cron := []string{cronField(clockParts[1]), cronField(clockParts[0]), cronField(dateParts[2]), cronField(dateParts[1]), dow}
	return strings.Join(cron, " "), true
}

func cronField(value string) string {
	value = strings.ReplaceAll(value, "..", "-")
	var items []string
	for _, item := range strings.Split(value, ",") {
		items = append(items, trimNumber(item))
	}
	return strings.Join(items, ",")
}

func trimNumber(item string) string {
	base, step, hasStep := strings.Cut(item, "/")
	lo, hi, isRange := strings.Cut(base, "-")
	out := trimZeros(lo)
	if isRange {
		out += "-" + trimZeros(hi)
	}
	if hasStep {
		out += "/" + trimZeros(step)
	}
	return out
}

func trimZeros(text string) string {
	if text == "*" {
		return text
	}
	trimmed := strings.TrimLeft(text, "0")
	if trimmed == "" {
		return "0"
	}
	return trimmed
}

func isZone(text string) bool {
	if strings.ContainsAny(text, ":-*") {
		return false
	}
	return strings.Contains(text, "/") || text == "utc" || text == "gmt"
}
