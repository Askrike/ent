package schedule

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

var weekdayNames = []string{"Sundays", "Mondays", "Tuesdays", "Wednesdays", "Thursdays", "Fridays", "Saturdays"}

func zoneName(loc *time.Location, at time.Time) string {
	name, _ := at.In(loc).Zone()
	return name
}

func DescribeCron(expr string, loc *time.Location, now time.Time) string {
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return "cron " + expr
	}
	minute, hour, dom, month, dow := fields[0], fields[1], fields[2], fields[3], fields[4]
	m, errM := strconv.Atoi(minute)
	h, errH := strconv.Atoi(hour)
	zone := zoneName(loc, now)
	if errM == nil && hour == "*" && dom == "*" && month == "*" && dow == "*" {
		return fmt.Sprintf("Hourly at :%02d", m)
	}
	if after, ok := strings.CutPrefix(minute, "*/"); ok && hour == "*" && dom == "*" && month == "*" && dow == "*" {
		return "Every " + after + " minutes"
	}
	if errM != nil || errH != nil || month != "*" {
		return "cron " + expr + " " + zone
	}
	clock := fmt.Sprintf("%02d:%02d %s", h, m, zone)
	switch {
	case dom == "*" && dow == "*":
		return "Daily " + clock
	case dom == "*" && (dow == "1-5" || strings.EqualFold(dow, "mon-fri")):
		return "Weekdays " + clock
	case dom == "*" && (dow == "0,6" || dow == "6,0" || strings.EqualFold(dow, "sat,sun")):
		return "Weekends " + clock
	case dom == "*":
		if d, err := strconv.Atoi(dow); err == nil && d >= 0 && d <= 7 {
			return weekdayNames[d%7] + " " + clock
		}
	case dow == "*":
		if d, err := strconv.Atoi(dom); err == nil {
			return fmt.Sprintf("Monthly on day %d at %s", d, clock)
		}
	}
	return "cron " + expr + " " + zone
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

func DescribeEvery(d time.Duration) string {
	return "Every " + FormatDuration(d)
}
