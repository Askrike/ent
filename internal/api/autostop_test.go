package api

import (
	"testing"
	"time"
)

func TestParseAutoStop(t *testing.T) {
	cases := []struct {
		raw   string
		after time.Duration
		set   bool
		bad   bool
	}{
		{"", 0, false, false},
		{"default", 0, false, false},
		{"never", 0, true, false},
		{"Off", 0, true, false},
		{"30m", 30 * time.Minute, true, false},
		{"1h", time.Hour, true, false},
		{"2d", 48 * time.Hour, true, false},
		{"1d12h", 36 * time.Hour, true, false},
		{"30d", 30 * 24 * time.Hour, true, false},
		{"31d", 0, false, true},
		{"1m", 0, false, true},
		{"soon", 0, false, true},
		{"-1h", 0, false, true},
	}
	for _, tc := range cases {
		after, set, err := ParseAutoStop(tc.raw)
		if (err != nil) != tc.bad || after != tc.after || set != tc.set {
			t.Errorf("ParseAutoStop(%q) = %v, %v, %v", tc.raw, after, set, err)
		}
	}
}

func TestFormatAutoStopRoundTrips(t *testing.T) {
	for _, d := range []time.Duration{5 * time.Minute, time.Hour, 90 * time.Minute, 48 * time.Hour, 36 * time.Hour, 30 * 24 * time.Hour} {
		back, set, err := ParseAutoStop(FormatAutoStop(d))
		if err != nil || !set || back != d {
			t.Errorf("%v formats as %q and parses back as %v, %v", d, FormatAutoStop(d), back, err)
		}
	}
	if FormatAutoStop(0) != "never" {
		t.Errorf("zero formats as %q", FormatAutoStop(0))
	}
}

func TestParseServerDuration(t *testing.T) {
	for raw, want := range map[string]time.Duration{"": 0, "0": 0, "336h": 14 * 24 * time.Hour, "14d": 14 * 24 * time.Hour, "1h": time.Hour} {
		if got, err := ParseServerDuration(raw); err != nil || got != want {
			t.Errorf("ParseServerDuration(%q) = %v, %v", raw, got, err)
		}
	}
	if _, err := ParseServerDuration("forever"); err == nil {
		t.Error("forever parsed")
	}
}

func TestHumanDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{time.Hour: "1 h", 30 * time.Minute: "30 min", 90 * time.Minute: "1 h 30 min", 48 * time.Hour: "2 days", 25 * time.Hour: "1 day 1 h"} {
		if got := HumanDuration(d); got != want {
			t.Errorf("HumanDuration(%v) = %q, want %q", d, got, want)
		}
	}
}
