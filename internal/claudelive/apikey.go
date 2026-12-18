package claudelive

import (
	"os"
	"path/filepath"
	"strings"
)

const (
	APIKeyVar              = "ANTHROPIC_API_KEY"
	ClaudeTokenFile        = "/etc/ent/claude-token"
	apiKeyFingerprintChars = 20
)

func APIKeyFingerprint(key string) string {
	key = strings.TrimSpace(key)
	return key[max(0, len(key)-apiKeyFingerprintChars):]
}

func APIKeyAnswers(key string, accountConnected bool) map[string][]string {
	fingerprint := APIKeyFingerprint(key)
	if fingerprint == "" {
		return nil
	}
	if accountConnected {
		return map[string][]string{"approved": {}, "rejected": {fingerprint}}
	}
	return map[string][]string{"approved": {fingerprint}, "rejected": {}}
}

func AccountConnected(tokenFile string) bool {
	b, err := os.ReadFile(tokenFile)
	return err == nil && strings.TrimSpace(string(b)) != ""
}

func SignedIn(home string) bool {
	return AccountConnected(ClaudeTokenFile) || AccountConnected(filepath.Join(home, ".claude", ".credentials.json"))
}
