package server

import "testing"

func TestSandboxOwnedEnvNames(t *testing.T) {
	for key, owned := range map[string]bool{"PATH": true, "path": true, "HOME": true, "LD_PRELOAD": true, "BAT_URL": true, "bat_x": true, "OPENAI_API_KEY": false, "PATHS": false, "MY_HOME": false} {
		if got := sandboxOwnedEnv(key); got != owned {
			t.Errorf("sandboxOwnedEnv(%q) = %v, want %v", key, got, owned)
		}
	}
}
