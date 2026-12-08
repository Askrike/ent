package cronexpr

import (
	"fmt"
	"math/bits"
	"strconv"
	"strings"
	"time"
)

type Schedule struct {
	minute, hour, dom, month, dow uint64
	domAny, dowAny                bool
}

type field struct {
	min, max int
	names    map[string]int
}

var (
	minuteField = field{min: 0, max: 59}
	hourField   = field{min: 0, max: 23}
	domField    = field{min: 1, max: 31}
	monthField  = field{min: 1, max: 12, names: map[string]int{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6, "jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12}}
	dowField    = field{min: 0, max: 7, names: map[string]int{"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6}}
)

var macros = map[string]string{
	"@yearly":   "0 0 1 1 *",
	"@annually": "0 0 1 1 *",
	"@monthly":  "0 0 1 * *",
	"@weekly":   "0 0 * * 0",
	"@daily":    "0 0 * * *",
	"@midnight": "0 0 * * *",
	"@hourly":   "0 * * * *",
}

func Parse(expr string) (Schedule, error) {
	expr = strings.TrimSpace(expr)
	if expanded, ok := macros[strings.ToLower(expr)]; ok {
		expr = expanded
	}
	parts := strings.Fields(expr)
	if len(parts) != 5 {
		return Schedule{}, fmt.Errorf("cron expression %q needs 5 fields, has %d", expr, len(parts))
	}
	var s Schedule
	var err error
	if s.minute, err = minuteField.parse(parts[0]); err != nil {
		return Schedule{}, err
	}
	if s.hour, err = hourField.parse(parts[1]); err != nil {
		return Schedule{}, err
	}
	if s.dom, err = domField.parse(parts[2]); err != nil {
		return Schedule{}, err
	}
	if s.month, err = monthField.parse(parts[3]); err != nil {
		return Schedule{}, err
	}
	if s.dow, err = dowField.parse(parts[4]); err != nil {
		return Schedule{}, err
	}
	if s.dow&(1<<7) != 0 {
		s.dow |= 1
	}
	s.domAny = unrestricted(parts[2])
	s.dowAny = unrestricted(parts[4])
	return s, nil
}

func unrestricted(part string) bool {
	return strings.HasPrefix(part, "*") || part == "?"
}

func (f field) parse(part string) (uint64, error) {
	var set uint64
	for _, item := range strings.Split(part, ",") {
		bits, err := f.parseItem(item)
		if err != nil {
			return 0, err
		}
		set |= bits
	}
	return set, nil
}

func (f field) parseItem(item string) (uint64, error) {
	rangePart, stepPart, hasStep := strings.Cut(item, "/")
	step := 1
	if hasStep {
		n, err := strconv.Atoi(stepPart)
		if err != nil || n <= 0 {
			return 0, fmt.Errorf("bad step in %q", item)
		}
		step = n
	}
	lo, hi := f.min, f.max
	switch {
	case rangePart == "*" || rangePart == "?":
	case strings.Contains(rangePart, "-"):
		a, b, _ := strings.Cut(rangePart, "-")
		var err error
		if lo, err = f.value(a); err != nil {
			return 0, err
		}
		if hi, err = f.value(b); err != nil {
			return 0, err
		}
	default:
		v, err := f.value(rangePart)
		if err != nil {
			return 0, err
		}
		lo = v
		if !hasStep {
			hi = v
		}
	}
	if lo > hi {
		return 0, fmt.Errorf("bad range in %q", item)
	}
	var set uint64
	for v := lo; v <= hi; v += step {
		set |= 1 << uint(v)
	}
	return set, nil
}

func (f field) value(text string) (int, error) {
	if v, ok := f.names[strings.ToLower(text)]; ok {
		return v, nil
	}
	v, err := strconv.Atoi(text)
	if err != nil || v < f.min || v > f.max {
		return 0, fmt.Errorf("%q is not between %d and %d", text, f.min, f.max)
	}
	return v, nil
}

func has(set uint64, v int) bool {
	return set&(1<<uint(v)) != 0
}

func (s Schedule) dayMatches(t time.Time) bool {
	domOK := has(s.dom, t.Day())
	dowOK := has(s.dow, int(t.Weekday()))
	if s.domAny || s.dowAny {
		return domOK && dowOK
	}
	return domOK || dowOK
}

func (s Schedule) Next(after time.Time) time.Time {
	t := after.Truncate(time.Minute).Add(time.Minute)
	limit := after.AddDate(5, 0, 0)
	for t.Before(limit) {
		if !has(s.month, int(t.Month())) {
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, t.Location())
			continue
		}
		if !s.dayMatches(t) {
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, t.Location())
			continue
		}
		if !has(s.hour, t.Hour()) {
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, t.Location())
			continue
		}
		if !has(s.minute, t.Minute()) {
			t = t.Add(time.Minute)
			continue
		}
		return t
	}
	return time.Time{}
}

func (s Schedule) Between(from, to time.Time, limit int) []time.Time {
	var runs []time.Time
	for t := s.Next(from); !t.IsZero() && t.Before(to) && len(runs) < limit; t = s.Next(t) {
		runs = append(runs, t)
	}
	return runs
}

func members(set uint64, f field) []int {
	var out []int
	for v := f.min; v <= f.max; v++ {
		if has(set, v) {
			out = append(out, v)
		}
	}
	return out
}

func full(set uint64, f field) bool {
	return bits.OnesCount64(set) == f.max-f.min+1
}

func evenStep(values []int, f field) int {
	if len(values) < 2 || values[0] != f.min {
		return 0
	}
	step := values[1] - values[0]
	for i := 2; i < len(values); i++ {
		if values[i]-values[i-1] != step {
			return 0
		}
	}
	if values[len(values)-1]+step <= f.max {
		return 0
	}
	return step
}

var weekdayNames = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}
var monthNames = []string{"", "January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}

func (s Schedule) Describe() string {
	minutes := members(s.minute, minuteField)
	hours := members(s.hour, hourField)
	days := s.describeDays()
	if days == "" {
		return ""
	}
	everyHour := full(s.hour, hourField)
	switch {
	case full(s.minute, minuteField) && everyHour:
		return join("Every minute", days)
	case everyHour && evenStep(minutes, minuteField) > 0:
		return join(fmt.Sprintf("Every %d minutes", evenStep(minutes, minuteField)), days)
	case everyHour && len(minutes) == 1:
		return join(fmt.Sprintf("Every hour at :%02d", minutes[0]), days)
	case len(minutes) == 1 && evenStep(hours, hourField) > 0:
		return join(fmt.Sprintf("Every %d hours at :%02d", evenStep(hours, hourField), minutes[0]), days)
	case len(minutes) == 1 && len(hours) <= 4:
		times := make([]string, len(hours))
		for i, h := range hours {
			times[i] = fmt.Sprintf("%02d:%02d", h, minutes[0])
		}
		prefix := "Every day"
		if days != "" && days != "every day" {
			prefix = strings.ToUpper(days[:1]) + days[1:]
		}
		return prefix + " at " + listJoin(times)
	}
	return ""
}

func join(base, days string) string {
	if days == "every day" {
		return base
	}
	return base + ", " + days
}

func (s Schedule) describeDays() string {
	domAll := full(s.dom, domField)
	monthAll := full(s.month, monthField)
	dows := members(s.dow&0x7f, field{min: 0, max: 6})
	dowAll := len(dows) == 7
	var parts []string
	switch {
	case domAll && dowAll:
	case domAll && len(dows) == 5 && !has(s.dow, 0) && !has(s.dow, 6):
		parts = append(parts, "weekdays")
	case domAll && len(dows) == 2 && has(s.dow, 0) && has(s.dow, 6):
		parts = append(parts, "weekends")
	case domAll:
		names := make([]string, len(dows))
		for i, d := range dows {
			names[i] = weekdayNames[d] + "s"
		}
		parts = append(parts, "on "+listJoin(names))
	case dowAll:
		doms := members(s.dom, domField)
		switch {
		case contiguous(doms) && len(doms) > 3:
			parts = append(parts, fmt.Sprintf("on days %d–%d", doms[0], doms[len(doms)-1]))
		case len(doms) <= 3:
			names := make([]string, len(doms))
			for i, d := range doms {
				names[i] = ordinal(d)
			}
			parts = append(parts, "on the "+listJoin(names))
		default:
			return ""
		}
	default:
		return ""
	}
	if !monthAll {
		months := members(s.month, monthField)
		if len(months) > 3 {
			return ""
		}
		names := make([]string, len(months))
		for i, m := range months {
			names[i] = monthNames[m]
		}
		parts = append(parts, "in "+listJoin(names))
	}
	if len(parts) == 0 {
		return "every day"
	}
	return strings.Join(parts, " ")
}

func contiguous(values []int) bool {
	for i := 1; i < len(values); i++ {
		if values[i] != values[i-1]+1 {
			return false
		}
	}
	return len(values) > 0
}

func ordinal(n int) string {
	suffix := "th"
	switch {
	case n%100 >= 11 && n%100 <= 13:
	case n%10 == 1:
		suffix = "st"
	case n%10 == 2:
		suffix = "nd"
	case n%10 == 3:
		suffix = "rd"
	}
	return strconv.Itoa(n) + suffix
}

func listJoin(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}
