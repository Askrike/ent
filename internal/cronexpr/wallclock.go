package cronexpr

import "time"

func (s Schedule) everyHour() bool {
	return full(s.hour, hourField)
}

func (s Schedule) NextIn(after time.Time, loc *time.Location) time.Time {
	after = after.In(loc)
	if s.everyHour() {
		return s.Next(after)
	}
	naiveAfter := time.Date(after.Year(), after.Month(), after.Day(), after.Hour(), after.Minute(), 0, 0, time.UTC)
	for {
		naive := s.Next(naiveAfter)
		if naive.IsZero() {
			return naive
		}
		real := time.Date(naive.Year(), naive.Month(), naive.Day(), naive.Hour(), naive.Minute(), 0, 0, loc)
		if real.Hour() != naive.Hour() || real.Minute() != naive.Minute() {
			start, _ := real.ZoneBounds()
			real = start
		}
		if real.After(after) {
			return real
		}
		naiveAfter = naive
	}
}
