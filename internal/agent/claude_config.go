package agent

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/Askrike/ent/internal/claudelive"
)

const claudeConfigName = ".claude.json"

func isClaudeConfig(path string) bool {
	return filepath.Base(path) == claudeConfigName
}

func withAutocompactOfferAnswered(cfg map[string]any) (map[string]any, bool) {
	if cfg == nil {
		cfg = map[string]any{}
	}
	changed := false
	userID, _ := cfg["userID"].(string)
	if userID == "" {
		b := make([]byte, 32)
		rand.Read(b)
		userID = hex.EncodeToString(b)
		cfg["userID"] = userID
		changed = true
	}
	identities := []string{userID}
	if account, ok := cfg["oauthAccount"].(map[string]any); ok {
		if uuid, ok := account["accountUuid"].(string); ok && uuid != "" {
			identities = append(identities, uuid)
		}
	}
	asked := stringList(cfg["lowerAutoWindowAskedOf"])
	for _, id := range identities {
		if !slices.Contains(asked, id) {
			asked = append(asked, id)
			changed = true
		}
	}
	if changed {
		cfg["lowerAutoWindowAskedOf"] = asked
	}
	return cfg, changed
}

func stringList(v any) []string {
	items, _ := v.([]any)
	out := make([]string, 0, len(items)+2)
	for _, item := range items {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func AnswerClaudeAutocompactOffer() error {
	acc, err := lookupAccount(DefaultUser)
	if err != nil {
		return err
	}
	return answerAutocompactOfferIn(filepath.Join(acc.home, claudeConfigName), int(acc.uid), int(acc.gid))
}

func answerAutocompactOfferIn(path string, uid, gid int) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var cfg map[string]any
	if err := json.Unmarshal(b, &cfg); err != nil {
		return err
	}
	cfg, changed := withAutocompactOfferAnswered(cfg)
	if !changed {
		return nil
	}
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, out, 0o600, uid, gid)
}

func withAPIKeyAnswered(cfg map[string]any, key string, accountConnected bool) (map[string]any, bool) {
	answers := claudelive.APIKeyAnswers(key, accountConnected)
	if answers == nil {
		return cfg, false
	}
	if cfg == nil {
		cfg = map[string]any{}
	}
	fingerprint := claudelive.APIKeyFingerprint(key)
	recorded, _ := cfg["customApiKeyResponses"].(map[string]any)
	approved, rejected := stringList(recorded["approved"]), stringList(recorded["rejected"])
	if slices.Contains(approved, fingerprint) || slices.Contains(rejected, fingerprint) {
		return cfg, false
	}
	if len(answers["approved"]) > 0 {
		approved = append(approved, fingerprint)
	} else {
		rejected = append(rejected, fingerprint)
	}
	cfg["customApiKeyResponses"] = map[string]any{"approved": approved, "rejected": rejected}
	return cfg, true
}

func AnswerClaudeAPIKeyQuestion(key string, accountConnected bool) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	return answerAPIKeyQuestionIn(filepath.Join(home, claudeConfigName), key, accountConnected, os.Getuid(), os.Getgid())
}

func answerAPIKeyQuestionIn(path, key string, accountConnected bool, uid, gid int) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		b = []byte("{}")
	} else if err != nil {
		return err
	}
	var cfg map[string]any
	if err := json.Unmarshal(b, &cfg); err != nil {
		return err
	}
	cfg, changed := withAPIKeyAnswered(cfg, key, accountConnected)
	if !changed {
		return nil
	}
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, out, 0o600, uid, gid)
}
