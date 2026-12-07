package server

import (
	"strings"
	"testing"
)

func TestSandboxMemorySections(t *testing.T) {
	cases := []struct {
		browser, desktop         bool
		wantBrowser, wantDesktop bool
	}{
		{false, false, false, false},
		{true, false, true, false},
		{false, true, false, true},
		{true, true, true, true},
	}
	for _, c := range cases {
		got := sandboxMemory(c.browser, c.desktop)
		if strings.Contains(got, "## Browser") != c.wantBrowser || strings.Contains(got, "## Desktop") != c.wantDesktop {
			t.Errorf("browser=%v desktop=%v: unexpected sections", c.browser, c.desktop)
		}
		if !strings.Contains(got, "## Previews") {
			t.Errorf("browser=%v desktop=%v: missing previews section", c.browser, c.desktop)
		}
	}
}
