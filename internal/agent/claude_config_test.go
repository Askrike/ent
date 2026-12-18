package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/agentproto"
)

func readJSONFile(t *testing.T, path string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAutocompactOfferAnsweredForExistingUserKeepsOtherKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".claude.json")
	os.WriteFile(path, []byte(`{"userID":"abc","numStartups":7,"lowerAutoWindowAskedOf":["other"],"autoCompactWindow":123}`), 0o600)
	if err := answerAutocompactOfferIn(path, os.Getuid(), os.Getgid()); err != nil {
		t.Fatal(err)
	}
	got := readJSONFile(t, path)
	asked := stringList(got["lowerAutoWindowAskedOf"])
	if !slices.Equal(asked, []string{"other", "abc"}) {
		t.Fatalf("asked of %v", asked)
	}
	if got["userID"] != "abc" || got["numStartups"] != float64(7) || got["autoCompactWindow"] != float64(123) {
		t.Fatalf("other keys changed: %v", got)
	}
	before, _ := os.Stat(path)
	if err := answerAutocompactOfferIn(path, os.Getuid(), os.Getgid()); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(path)
	if !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("an answered config was rewritten")
	}
}

func TestAutocompactOfferAnsweredForAccount(t *testing.T) {
	cfg, changed := withAutocompactOfferAnswered(map[string]any{"userID": "dev", "oauthAccount": map[string]any{"accountUuid": "acct"}})
	if !changed || !slices.Equal(stringList(toAnyList(cfg["lowerAutoWindowAskedOf"])), []string{"dev", "acct"}) {
		t.Fatalf("got %v", cfg["lowerAutoWindowAskedOf"])
	}
}

func toAnyList(v any) any {
	items, _ := v.([]string)
	out := make([]any, len(items))
	for i, s := range items {
		out[i] = s
	}
	return out
}

func TestAnswerAutocompactOfferSkipsMissingConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".claude.json")
	if err := answerAutocompactOfferIn(path, os.Getuid(), os.Getgid()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("created a config Claude never wrote")
	}
}

func TestPreparedClaudeConfigHasAutocompactOfferAnswered(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".claude.json")
	if err := applyFile(agentproto.File{Path: path, Mode: 0o600, Content: []byte(`{"hasCompletedOnboarding":true}`), MergeJSON: true}); err != nil {
		t.Fatal(err)
	}
	got := readJSONFile(t, path)
	userID, _ := got["userID"].(string)
	if len(userID) != 64 || !slices.Equal(stringList(got["lowerAutoWindowAskedOf"]), []string{userID}) || got["hasCompletedOnboarding"] != true {
		t.Fatalf("got %v", got)
	}
	if err := applyFile(agentproto.File{Path: path, Mode: 0o600, Content: []byte(`{"autoUpdates":false}`), MergeJSON: true}); err != nil {
		t.Fatal(err)
	}
	again := readJSONFile(t, path)
	if again["userID"] != userID || len(stringList(again["lowerAutoWindowAskedOf"])) != 1 {
		t.Fatalf("got %v", again)
	}
}

func TestPreparedClaudeConfigKeepsClaudesStateWhenTheAPIKeyAnswerChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".claude.json")
	written := `{"userID":"` + strings.Repeat("a", 64) + `","numStartups":7,"customApiKeyResponses":{"approved":["NtO_22qeLLpQpILRsAAA"],"rejected":[]},"projects":{"/home/user/app":{"hasTrustDialogAccepted":true}}}`
	if err := os.WriteFile(path, []byte(written), 0o600); err != nil {
		t.Fatal(err)
	}
	answer := `{"customApiKeyResponses":{"approved":[],"rejected":["NtO_22qeLLpQpILRsAAA"]}}`
	if err := applyFile(agentproto.File{Path: path, Mode: 0o600, Content: []byte(answer), MergeJSON: true}); err != nil {
		t.Fatal(err)
	}
	got := readJSONFile(t, path)
	answers, _ := got["customApiKeyResponses"].(map[string]any)
	if len(stringList(answers["approved"])) != 0 || !slices.Equal(stringList(answers["rejected"]), []string{"NtO_22qeLLpQpILRsAAA"}) {
		t.Fatalf("the server's answer must replace the old one, got %v", answers)
	}
	projects, _ := got["projects"].(map[string]any)
	if got["numStartups"] != float64(7) || got["userID"] != strings.Repeat("a", 64) || projects["/home/user/app"] == nil {
		t.Fatalf("Claude's own state must survive, got %v", got)
	}
}

func TestAPIKeyQuestionIsAnsweredForTheKeyClaudeWillSee(t *testing.T) {
	const key = "sk-ant-api03-from-the-bashrc-0123456789abcdefghij"
	fingerprint := key[len(key)-20:]
	path := filepath.Join(t.TempDir(), ".claude.json")
	written := `{"numStartups":3,"customApiKeyResponses":{"approved":[],"rejected":["NtO_22qeLLpQpILRsAAA"]}}`
	if err := os.WriteFile(path, []byte(written), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := answerAPIKeyQuestionIn(path, key, true, os.Getuid(), os.Getgid()); err != nil {
		t.Fatal(err)
	}
	got := readJSONFile(t, path)
	answers, _ := got["customApiKeyResponses"].(map[string]any)
	if !slices.Equal(stringList(answers["rejected"]), []string{"NtO_22qeLLpQpILRsAAA", fingerprint}) || len(stringList(answers["approved"])) != 0 {
		t.Fatalf("with a Claude account the key is declined next to the earlier answers: got %v", answers)
	}
	if got["numStartups"] != float64(3) {
		t.Fatalf("Claude's own state must survive, got %v", got)
	}
}

func TestAPIKeyQuestionKeepsAnAnswerAlreadyGiven(t *testing.T) {
	const key = "sk-ant-api03-chosen-by-the-user-0123456789abcdefghij"
	fingerprint := key[len(key)-20:]
	path := filepath.Join(t.TempDir(), ".claude.json")
	written := `{"customApiKeyResponses":{"approved":["` + fingerprint + `"],"rejected":[]}}`
	if err := os.WriteFile(path, []byte(written), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := answerAPIKeyQuestionIn(path, key, true, os.Getuid(), os.Getgid()); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != written {
		t.Fatalf("the user's own answer stands and the file is not rewritten: got %s", got)
	}
}

func TestAPIKeyQuestionIsApprovedWhenTheKeyIsTheOnlySignIn(t *testing.T) {
	const key = "sk-ant-api03-only-way-in-0123456789abcdefghij"
	path := filepath.Join(t.TempDir(), ".claude.json")
	if err := answerAPIKeyQuestionIn(path, key, false, os.Getuid(), os.Getgid()); err != nil {
		t.Fatal(err)
	}
	answers, _ := readJSONFile(t, path)["customApiKeyResponses"].(map[string]any)
	if !slices.Equal(stringList(answers["approved"]), []string{key[len(key)-20:]}) {
		t.Fatalf("got %v", answers)
	}
	if err := answerAPIKeyQuestionIn(path, "", true, os.Getuid(), os.Getgid()); err != nil {
		t.Fatal(err)
	}
}
