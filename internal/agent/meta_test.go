package agent

import (
	"testing"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
)

func TestGitHubRefreshLandsJustAfterTheServerRotatesTheToken(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name    string
		expires time.Time
		want    time.Duration
	}{
		{"unknown expiry", time.Time{}, githubRefreshInterval},
		{"far from expiry", now.Add(8 * time.Hour), githubRefreshInterval},
		{"rotation soon", now.Add(api.GitHubUserTokenRotationLead + 3*time.Minute), 3*time.Minute + rotationPickupDelay},
		{"inside the rotation window", now.Add(time.Minute), rotationPickupDelay},
		{"already expired", now.Add(-time.Hour), rotationPickupDelay},
	}
	for _, c := range cases {
		if got := nextGitHubRefresh(c.expires, now); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
