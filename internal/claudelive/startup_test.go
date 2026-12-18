package claudelive

import (
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"
)

const (
	startupSID     = "11111111-2222-4333-8444-555555555555"
	startupPane    = "%7"
	apiKeyQuestion = "  Detected a custom API key in your environment\n  Do you want to use this API key?\n    Yes\n  ❯ No (recommended)\n  enter to confirm · esc to cancel\n"
	loadingScreen  = "  Claude Code\n  Loading…\n"
)

type startupClock struct{ now time.Time }

func (c *startupClock) Now() time.Time { return c.now }
func (c *startupClock) Sleep(d time.Duration) {
	if d > 0 {
		c.now = c.now.Add(d)
	}
}

func newStartWatch(m *fakeMachine, clock *startupClock, screen func(int) (string, error)) StartWatch {
	calls := 0
	env := m.env
	env.Screen = func(pane string) (string, error) {
		if pane != startupPane {
			return "", errors.New("wrong pane")
		}
		calls++
		return screen(calls)
	}
	return StartWatch{Env: env, SessionID: startupSID, Pane: startupPane, Poll: time.Second, AskAfter: 2 * time.Second, StuckAfter: 90 * time.Second, Keep: 90 * time.Second, Now: clock.Now, Sleep: clock.Sleep}
}

func readPlaceholder(t *testing.T, m *fakeMachine) map[string]any {
	t.Helper()
	b, err := os.ReadFile(m.env.StartingFile(startupSID))
	if err != nil {
		t.Fatal(err)
	}
	fields := map[string]any{}
	if len(b) > 0 {
		if err := json.Unmarshal(b, &fields); err != nil {
			t.Fatal(err)
		}
	}
	return fields
}

func TestStartWatchShowsAStartupQuestionUntilClaudeIsUp(t *testing.T) {
	m := newFakeMachine(t)
	launch := `{"id":"` + startupSID + `","firstPrompt":"fix the tests","starting":true}`
	m.write(m.env.StartingFile(startupSID), launch)
	clock := &startupClock{now: time.Unix(1_800_000_000, 0)}
	var seen []map[string]any
	w := newStartWatch(m, clock, func(call int) (string, error) {
		seen = append(seen, readPlaceholder(t, m))
		if call == 10 {
			m.process(900, 1, "claude")
			m.session(900, `{"pid":900,"sessionId":"`+startupSID+`","status":"busy"}`)
		}
		return apiKeyQuestion, nil
	})
	w.Run()
	if seen[1]["waiting"] == true {
		t.Fatal("a question shown for less than AskAfter is not reported yet")
	}
	asked := seen[5]
	if asked["waiting"] != true || asked["waitingFor"] != "Detected a custom API key in your environment" || asked["tmux"] != startupPane || asked["firstPrompt"] != "fix the tests" || asked["working"] != false {
		t.Fatalf("while Claude asks, the placeholder says so: got %v", asked)
	}
	if _, err := os.Stat(m.env.StartingFile(startupSID)); !os.IsNotExist(err) {
		t.Fatal("the placeholder goes once Claude is up and the launch window has passed")
	}
	if clock.now.Sub(time.Unix(1_800_000_000, 0)) != 90*time.Second {
		t.Fatalf("the placeholder lasts the launch window, got %v", clock.now.Sub(time.Unix(1_800_000_000, 0)))
	}
}

func TestStartWatchRestoresThePlaceholderOnceTheQuestionIsAnswered(t *testing.T) {
	m := newFakeMachine(t)
	launch := `{"id":"` + startupSID + `","firstPrompt":"fix the tests"}`
	m.write(m.env.StartingFile(startupSID), launch)
	clock := &startupClock{now: time.Unix(1_800_000_000, 0)}
	var after map[string]any
	w := newStartWatch(m, clock, func(call int) (string, error) {
		switch {
		case call < 5:
			return apiKeyQuestion, nil
		case call == 6:
			after = readPlaceholder(t, m)
			return loadingScreen, nil
		case call > 7:
			return "", errors.New("can't find pane")
		}
		return loadingScreen, nil
	})
	w.Run()
	if after == nil || after["waiting"] != nil || after["firstPrompt"] != "fix the tests" {
		t.Fatalf("an answered question leaves the launch placeholder as it was: got %v", after)
	}
	if _, err := os.Stat(m.env.StartingFile(startupSID)); !os.IsNotExist(err) {
		t.Fatal("a pane that is gone means Claude exited before starting, so its placeholder goes")
	}
}

func TestStartWatchReportsAClaudeThatNeverStarts(t *testing.T) {
	m := newFakeMachine(t)
	m.write(m.env.StartingFile(startupSID), "")
	clock := &startupClock{now: time.Unix(1_800_000_000, 0)}
	var stuck map[string]any
	w := newStartWatch(m, clock, func(call int) (string, error) {
		if call == 95 {
			stuck = readPlaceholder(t, m)
			return "", errors.New("can't find pane")
		}
		if call > 95 {
			return "", errors.New("can't find pane")
		}
		return loadingScreen, nil
	})
	w.Run()
	if stuck["waiting"] != true || stuck["waitingFor"] != StartupStuck || stuck["id"] != startupSID {
		t.Fatalf("a resumed session with an empty placeholder still says it is stuck: got %v", stuck)
	}
}

func TestStartWatchStopsWhenThePlaceholderIsRemoved(t *testing.T) {
	m := newFakeMachine(t)
	clock := &startupClock{now: time.Unix(1_800_000_000, 0)}
	w := newStartWatch(m, clock, func(int) (string, error) {
		t.Fatal("no placeholder means the session was stopped or deleted; nothing to watch")
		return "", nil
	})
	w.Run()
}

func TestAPIKeyAnswersFollowTheConnectedAccount(t *testing.T) {
	key := "sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123456789"
	fingerprint := key[len(key)-20:]
	if got := APIKeyAnswers(key, true); len(got["approved"]) != 0 || got["rejected"][0] != fingerprint {
		t.Fatalf("with an account: got %v", got)
	}
	if got := APIKeyAnswers(" "+key+"\n", false); got["approved"][0] != fingerprint || len(got["rejected"]) != 0 {
		t.Fatalf("without an account: got %v", got)
	}
	if got := APIKeyAnswers(" \n", true); got != nil {
		t.Fatalf("no key: got %v", got)
	}
	dir := t.TempDir()
	token := dir + "/claude-token"
	if AccountConnected(token) {
		t.Fatal("no token file is no account")
	}
	os.WriteFile(token, []byte("\n"), 0o600)
	if AccountConnected(token) {
		t.Fatal("an empty token file is no account")
	}
	os.WriteFile(token, []byte("sk-ant-oat01-token\n"), 0o600)
	if !AccountConnected(token) {
		t.Fatal("a token is an account")
	}
}

func TestSignedInSeesTheCredentialsClaudeUses(t *testing.T) {
	home := t.TempDir()
	if SignedIn(home) && !AccountConnected(ClaudeTokenFile) {
		t.Fatal("no credentials, not signed in")
	}
	os.MkdirAll(home+"/.claude", 0o700)
	os.WriteFile(home+"/.claude/.credentials.json", []byte(`{"claudeAiOauth":{"accessToken":"x"}}`), 0o600)
	if !SignedIn(home) {
		t.Fatal("the credentials ent syncs into ~/.claude, readable by the user, count as signed in")
	}
}
