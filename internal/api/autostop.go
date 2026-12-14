package api

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	MinAutoStop        = 5 * time.Minute
	MaxAutoStop        = 30 * 24 * time.Hour
	AutoStopNever      = "never"
	AutoStopDefault    = "default"
	DeletionNotice     = 72 * time.Hour
	AutoStopFromBox    = "sandbox"
	AutoStopFromUser   = "user"
	AutoStopFromServer = "server"
)

type AutoStopSettings struct {
	AutoStop         string `json:"autoStop,omitempty"`
	ServerDefault    string `json:"serverDefault"`
	StoppedRetention string `json:"stoppedRetention,omitempty"`
}

type AutoStopRequest struct {
	AutoStop string `json:"autoStop"`
}

func ParseAutoStop(raw string) (after time.Duration, set bool, err error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	switch value {
	case "", AutoStopDefault, "inherit":
		return 0, false, nil
	case AutoStopNever, "off", "0":
		return 0, true, nil
	}
	after, err = parseDays(value)
	if err != nil {
		return 0, false, fmt.Errorf("auto-stop must be never, default or a duration like 30m, 2h or 3d, not %q", raw)
	}
	if after < MinAutoStop || after > MaxAutoStop {
		return 0, false, fmt.Errorf("auto-stop must be between %s and %s, or never", FormatAutoStop(MinAutoStop), FormatAutoStop(MaxAutoStop))
	}
	return after, true, nil
}

func ParseServerDuration(raw string) (time.Duration, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" || value == "0" || value == AutoStopNever {
		return 0, nil
	}
	d, err := parseDays(value)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("%q is not a duration like 1h, 90m or 14d", raw)
	}
	return d, nil
}

func parseDays(value string) (time.Duration, error) {
	var total time.Duration
	if days, rest, found := strings.Cut(value, "d"); found {
		n, err := strconv.Atoi(days)
		if err != nil || n < 0 {
			return 0, fmt.Errorf("bad day count %q", days)
		}
		total = time.Duration(n) * 24 * time.Hour
		value = rest
	}
	if value == "" {
		return total, nil
	}
	d, err := time.ParseDuration(value)
	return total + d, err
}

func FormatAutoStop(d time.Duration) string {
	if d <= 0 {
		return AutoStopNever
	}
	var b strings.Builder
	if days := d / (24 * time.Hour); days > 0 {
		fmt.Fprintf(&b, "%dd", days)
		d -= days * 24 * time.Hour
	}
	if hours := d / time.Hour; hours > 0 {
		fmt.Fprintf(&b, "%dh", hours)
		d -= hours * time.Hour
	}
	if minutes := d / time.Minute; minutes > 0 {
		fmt.Fprintf(&b, "%dm", minutes)
		d -= minutes * time.Minute
	}
	if d >= time.Second || b.Len() == 0 {
		fmt.Fprintf(&b, "%ds", d/time.Second)
	}
	return b.String()
}

func HumanDuration(d time.Duration) string {
	plural := func(n time.Duration, one, many string) string {
		if n == 1 {
			return "1 " + one
		}
		return fmt.Sprintf("%d %s", n, many)
	}
	d = d.Round(time.Minute)
	days, hours, minutes := d/(24*time.Hour), d%(24*time.Hour)/time.Hour, d%time.Hour/time.Minute
	var parts []string
	if days > 0 {
		parts = append(parts, plural(days, "day", "days"))
	}
	if hours > 0 {
		parts = append(parts, fmt.Sprintf("%d h", hours))
	}
	if minutes > 0 && days == 0 {
		parts = append(parts, fmt.Sprintf("%d min", minutes))
	}
	if len(parts) == 0 {
		return "less than a minute"
	}
	return strings.Join(parts, " ")
}
