package schedule

import "time"

type Catchup string

const (
	CatchupSkip Catchup = "skip"
	CatchupOnce Catchup = "once"
	CatchupAll  Catchup = "all"
)

const (
	catchupAllLimit = 5
	maxCounted      = 1000
)

type Plan struct {
	Fire            []time.Time
	MissedCount     int
	MissedTruncated bool
	LastMissed      time.Time
	Next            time.Time
}

func PlanDue(due time.Time, now time.Time, next func(time.Time) time.Time, policy Catchup, window time.Duration) Plan {
	if due.IsZero() || due.After(now) {
		return Plan{Next: due}
	}
	plan := Plan{Next: next(now)}
	var recent []time.Time
	keep := catchupAllLimit
	total := 0
	for at := due; !at.IsZero() && !at.After(now); at = next(at) {
		total++
		recent = append(recent, at)
		if len(recent) > keep {
			recent = recent[1:]
		}
		if total == maxCounted {
			plan.MissedTruncated = true
			jump := next(now.Add(-window - time.Minute))
			if jump.After(at) {
				at = jump
				total++
				recent = append(recent[:0], at)
			}
			for n := next(at); !n.IsZero() && !n.After(now); n = next(n) {
				recent = append(recent, n)
				if len(recent) > keep {
					recent = recent[1:]
				}
			}
			break
		}
	}
	var fresh []time.Time
	for _, at := range recent {
		if now.Sub(at) <= window {
			fresh = append(fresh, at)
		}
	}
	switch policy {
	case CatchupSkip:
		if latest := recent[len(recent)-1]; now.Sub(latest) <= time.Minute {
			plan.Fire = []time.Time{latest}
		}
	case CatchupAll:
		plan.Fire = fresh
	default:
		if len(fresh) > 0 {
			plan.Fire = fresh[len(fresh)-1:]
		}
	}
	plan.MissedCount = total - len(plan.Fire)
	if plan.MissedCount > 0 {
		for i := len(recent) - 1; i >= 0; i-- {
			if len(plan.Fire) == 0 || recent[i].Before(plan.Fire[0]) {
				plan.LastMissed = recent[i]
				break
			}
		}
	}
	return plan
}
