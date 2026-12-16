package worker

import (
	"testing"
	"time"
)

func TestServiceStayedUp(t *testing.T) {
	for name, c := range map[string]struct {
		states []bool
		bumpAt int
		want   bool
	}{
		"stays up":            {states: []bool{true, true, true, true}, bumpAt: -1, want: true},
		"goes down":           {states: []bool{true, true, false, true}, bumpAt: -1},
		"restarts in between": {states: []bool{true, true, true, true}, bumpAt: 2},
	} {
		i := 0
		state := func() (bool, int) {
			active, restarts := c.states[i], 0
			if c.bumpAt >= 0 && i >= c.bumpAt {
				restarts = 1
			}
			i++
			return active, restarts
		}
		if got := serviceStayedUp(state, 3*time.Second, time.Second, func(time.Duration) {}); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}
