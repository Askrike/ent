package server

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const environmentAPIKey = "sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123456789"

func TestEnvironmentAPIKeyAnswers(t *testing.T) {
	fingerprint := environmentAPIKey[len(environmentAPIKey)-20:]
	for _, c := range []struct {
		name      string
		key       string
		connected bool
		want      map[string][]string
	}{
		{name: "no key", key: "", want: nil},
		{name: "blank key", key: " \n\t", want: nil},
		{name: "declined with an account", key: environmentAPIKey, connected: true, want: map[string][]string{"approved": {}, "rejected": {fingerprint}}},
		{name: "approved without an account", key: environmentAPIKey, want: map[string][]string{"approved": {fingerprint}, "rejected": {}}},
		{name: "surrounding whitespace is not part of the key", key: "  " + environmentAPIKey + "\n", connected: true, want: map[string][]string{"approved": {}, "rejected": {fingerprint}}},
		{name: "a key shorter than the fingerprint is used whole", key: "sk-short", want: map[string][]string{"approved": {"sk-short"}, "rejected": {}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := environmentAPIKeyAnswers(c.key, c.connected); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}

func configuredClaudeJSON(t *testing.T, s *Server, rec store.SandboxRecord) map[string]any {
	t.Helper()
	cfg, err := s.buildConfigure(context.Background(), rec)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range cfg.Files {
		if f.Path != "/home/user/.claude.json" {
			continue
		}
		if !f.MergeJSON {
			t.Fatal("~/.claude.json must be merged into, or Claude's own state is lost")
		}
		var config map[string]any
		if err := json.Unmarshal(f.Content, &config); err != nil {
			t.Fatal(err)
		}
		return config
	}
	t.Fatal("the configuration has no ~/.claude.json")
	return nil
}

func apiKeyAnswersIn(config map[string]any) string {
	answers, ok := config["customApiKeyResponses"]
	if !ok {
		return ""
	}
	b, _ := json.Marshal(answers)
	return string(b)
}

func TestSandboxClaudeConfigAnswersTheEnvironmentAPIKeyQuestion(t *testing.T) {
	fingerprint := environmentAPIKey[len(environmentAPIKey)-20:]
	declined := `{"approved":[],"rejected":["` + fingerprint + `"]}`
	approved := `{"approved":["` + fingerprint + `"],"rejected":[]}`

	t.Run("no key leaves Claude's own answers alone", func(t *testing.T) {
		s := newTestServer(t)
		u := addUser(t, s, "me", true)
		putClaudeToken(t, s, u, `{"token":"sk-ant-oat01-account-token"}`)
		if got := apiKeyAnswersIn(configuredClaudeJSON(t, s, store.SandboxRecord{Sandbox: api.Sandbox{ID: "sb", Name: "sb", UserID: u.ID}})); got != "" {
			t.Fatalf("got %s", got)
		}
	})

	t.Run("a secret in Settings follows the connected account", func(t *testing.T) {
		s := newTestServer(t)
		u := addUser(t, s, "me", true)
		rec := store.SandboxRecord{Sandbox: api.Sandbox{ID: "sb", Name: "sb", UserID: u.ID}}
		if err := s.store.SetEnvVar(context.Background(), u.ID, anthropicAPIKeyVar, environmentAPIKey, true); err != nil {
			t.Fatal(err)
		}
		if got := apiKeyAnswersIn(configuredClaudeJSON(t, s, rec)); got != approved {
			t.Fatalf("without a Claude account the key is the only way to sign in: got %s, want %s", got, approved)
		}
		putClaudeToken(t, s, u, `{"token":"sk-ant-oat01-account-token"}`)
		if got := apiKeyAnswersIn(configuredClaudeJSON(t, s, rec)); got != declined {
			t.Fatalf("with a Claude account the key is declined, as Claude recommends: got %s, want %s", got, declined)
		}
	})

	t.Run("a key set on the sandbox itself is answered too", func(t *testing.T) {
		s := newTestServer(t)
		u := addUser(t, s, "me", true)
		putClaudeToken(t, s, u, `{"token":"sk-ant-oat01-account-token"}`)
		rec := store.SandboxRecord{Sandbox: api.Sandbox{ID: "sb", Name: "sb", UserID: u.ID}, Env: map[string]string{anthropicAPIKeyVar: environmentAPIKey}}
		if got := apiKeyAnswersIn(configuredClaudeJSON(t, s, rec)); got != declined {
			t.Fatalf("got %s, want %s", got, declined)
		}
	})
}
