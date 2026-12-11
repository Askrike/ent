package schedule

import (
	"testing"
	"time"

	"github.com/anforsm/bat.dev/internal/cronexpr"
)

func TestPlanDueAfterOutage(t *testing.T) {
	hourly, _ := cronexpr.Parse("0 * * * *")
	next := func(at time.Time) time.Time { return hourly.NextIn(at, time.UTC) }
	due := time.Date(2027, 1, 1, 1, 0, 0, 0, time.UTC)
	now := time.Date(2027, 1, 1, 10, 20, 0, 0, time.UTC)
	window := 6 * time.Hour
	cases := []struct {
		policy      Catchup
		fire, miss  int
		firstFireAt int
	}{
		{CatchupSkip, 0, 10, -1},
		{CatchupOnce, 1, 9, 10},
		{CatchupAll, 5, 5, 6},
	}
	for _, c := range cases {
		p := PlanDue(due, now, next, c.policy, window)
		if len(p.Fire) != c.fire || p.MissedCount != c.miss {
			t.Errorf("%s: fire=%d missed=%d, want %d and %d", c.policy, len(p.Fire), p.MissedCount, c.fire, c.miss)
		}
		if c.firstFireAt >= 0 && p.Fire[0].Hour() != c.firstFireAt {
			t.Errorf("%s: first fire at %v", c.policy, p.Fire[0])
		}
		if p.Next.Hour() != 11 {
			t.Errorf("%s: next %v", c.policy, p.Next)
		}
	}
	onTime := PlanDue(time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 10, 0, 5, 0, time.UTC), next, CatchupSkip, window)
	if len(onTime.Fire) != 1 || onTime.MissedCount != 0 {
		t.Errorf("an on-time tick must fire even with skip: %+v", onTime)
	}
	notDue := PlanDue(time.Date(2027, 1, 1, 11, 0, 0, 0, time.UTC), now, next, CatchupOnce, window)
	if len(notDue.Fire) != 0 || !notDue.Next.Equal(time.Date(2027, 1, 1, 11, 0, 0, 0, time.UTC)) {
		t.Errorf("not due yet: %+v", notDue)
	}
}

func TestPlanDueMonthLongOutageIsBounded(t *testing.T) {
	every5, _ := cronexpr.Parse("*/5 * * * *")
	calls := 0
	next := func(at time.Time) time.Time { calls++; return every5.NextIn(at, time.UTC) }
	due := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	now := time.Date(2027, 2, 1, 0, 2, 0, 0, time.UTC)
	p := PlanDue(due, now, next, CatchupOnce, 6*time.Hour)
	if len(p.Fire) != 1 || !p.Fire[0].Equal(time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("fire %v", p.Fire)
	}
	if !p.MissedTruncated || p.MissedCount < 999 {
		t.Fatalf("missed %d truncated %v", p.MissedCount, p.MissedTruncated)
	}
	if calls > 1200 {
		t.Fatalf("%d next() calls for a month of 5-minute slots", calls)
	}
	t.Logf("month-long outage: fired %v, missed %d+ (truncated), %d next() calls", p.Fire[0], p.MissedCount, calls)
}
