package cli

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/anforsm/bat.dev/internal/api"
)

func TestRunProgressNamesEachStep(t *testing.T) {
	steps := []api.TriggerRun{
		{Status: api.TriggerRunQueued, Outcome: api.TriggerOutcomeUnknown},
		{Status: api.TriggerRunStarting, Outcome: api.TriggerOutcomeUnknown, SandboxName: "qa-abc123"},
		{Status: api.TriggerRunRunning, Outcome: api.TriggerOutcomeUnknown, SandboxName: "qa-abc123", SessionID: "s1", SessionURL: "https://bat.example.com/sandboxes/qa-abc123/sessions/s1"},
		{Status: api.TriggerRunRunning, Outcome: api.TriggerOutcomePass, SandboxName: "qa-abc123", SessionID: "s1"},
		{Status: api.TriggerRunFinished, Outcome: api.TriggerOutcomePass, SandboxName: "qa-abc123", SessionID: "s1"},
	}
	var got []string
	for i := 1; i < len(steps); i++ {
		got = append(got, runProgress(steps[i-1], steps[i], api.TriggerTargetFork)...)
	}
	want := []string{"forked qa-abc123", "Claude session started: https://bat.example.com/sandboxes/qa-abc123/sessions/s1", "Claude reported pass", "run finished"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
	if got := runProgress(steps[0], steps[1], api.TriggerTargetSandbox); got[0] != "starting in qa-abc123" {
		t.Fatalf("sandbox target: %q", got)
	}
}

func TestRunExitCodes(t *testing.T) {
	cases := []struct {
		run  api.TriggerRun
		want error
	}{
		{api.TriggerRun{Status: api.TriggerRunFinished, Outcome: api.TriggerOutcomePass}, nil},
		{api.TriggerRun{Status: api.TriggerRunFinished, Outcome: api.TriggerOutcomeFail}, exitRunFailed},
		{api.TriggerRun{Status: api.TriggerRunFinished, Outcome: api.TriggerOutcomeUnknown}, exitRunUndecided},
		{api.TriggerRun{Status: api.TriggerRunFailed, Outcome: api.TriggerOutcomePass}, exitRunUndecided},
		{api.TriggerRun{Status: api.TriggerRunSkipped}, exitRunUndecided},
	}
	for _, c := range cases {
		if got := runExit(c.run); !errors.Is(got, c.want) && got != c.want {
			t.Errorf("%+v: got %v, want %v", c.run, got, c.want)
		}
	}
}

func TestReadPayload(t *testing.T) {
	if raw, err := readPayload(`{"sha":"abc"}`, ""); err != nil || string(raw) != `{"sha":"abc"}` {
		t.Fatalf("got %s %v", raw, err)
	}
	if raw, err := readPayload("  ", ""); err != nil || raw != nil {
		t.Fatalf("blank: %s %v", raw, err)
	}
	if _, err := readPayload("not json", ""); err == nil {
		t.Fatal("accepted non-JSON data")
	}
	if _, err := readPayload("{}", "f.json"); err == nil {
		t.Fatal("accepted both --data and --data-file")
	}
}

func TestGitHubActionSnippetFailsTheJobOnFail(t *testing.T) {
	for _, want := range []string{"secrets.BAT_TRIGGER_URL", "GITHUB_STEP_SUMMARY", "sessionUrl", `[ "$outcome" = pass ]`, "compare: $event.compare"} {
		if !strings.Contains(githubActionSnippet, want) {
			t.Errorf("snippet lacks %q", want)
		}
	}
}
