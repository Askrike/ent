package cli

import (
	"strings"
	"testing"

	"github.com/anforsm/bat.dev/internal/api"
)

func TestTriggerTargetFlags(t *testing.T) {
	var req api.CreateTriggerRequest
	if err := setTriggerTarget(&req, "web-stack", "", ""); err != nil || req.Target != api.TriggerTargetTemplate || req.Template != "web-stack" || req.Sandbox != "" {
		t.Fatalf("template: %+v %v", req, err)
	}
	req = api.CreateTriggerRequest{}
	if err := setTriggerTarget(&req, "", "work", ""); err != nil || req.Target != api.TriggerTargetFork || req.Sandbox != "work" {
		t.Fatalf("fork: %+v %v", req, err)
	}
	if err := setTriggerTarget(&api.CreateTriggerRequest{}, "web-stack", "work", ""); err == nil {
		t.Fatal("accepted --template with --fork")
	}
	if err := setTriggerTarget(&api.CreateTriggerRequest{}, "", "", ""); err == nil || !strings.Contains(err.Error(), "--template") {
		t.Fatalf("no target: %v", err)
	}
}

func TestTemplateRunProgressNamesTheVersion(t *testing.T) {
	before := api.TriggerRun{Status: api.TriggerRunQueued}
	now := api.TriggerRun{Status: api.TriggerRunStarting, SandboxName: "qa-abc123", TemplateVersion: 4}
	if got := runProgress(before, now, api.TriggerTargetTemplate); len(got) != 1 || got[0] != "created qa-abc123 from template version 4" {
		t.Fatalf("got %q", got)
	}
	if runVersion(now) != "v4" || runVersion(before) != "-" {
		t.Fatal("run version column")
	}
	if got := triggerTarget(api.Trigger{Target: api.TriggerTargetTemplate, TemplateName: "web-stack"}); got != "from template web-stack" {
		t.Fatalf("target %q", got)
	}
}

func TestSetupFailureShowsTheLog(t *testing.T) {
	if setupFailed(api.Sandbox{Name: "pr-1"}) != nil {
		t.Fatal("a sandbox without setup failed")
	}
	if setupFailed(api.Sandbox{Name: "pr-1", Setup: &api.SandboxSetup{State: api.SetupDone}}) != nil {
		t.Fatal("a finished setup failed")
	}
	err := setupFailed(api.Sandbox{Name: "pr-1", Setup: &api.SandboxSetup{State: api.SetupFailed, Log: "npm ERR! missing script\n"}})
	if err == nil || !strings.Contains(err.Error(), "pr-1") || !strings.HasSuffix(err.Error(), "npm ERR! missing script") {
		t.Fatalf("got %v", err)
	}
	if got := indent("a\nb\n", "  "); got != "  a\n  b" {
		t.Fatalf("indent %q", got)
	}
}

func TestTemplateStates(t *testing.T) {
	cases := map[string]api.Template{
		"saving":                  {State: api.TemplateSaving},
		"failed":                  {State: api.TemplateFailed},
		"ready":                   {State: api.TemplateReady, Version: 2},
		"ready, last save failed": {State: api.TemplateReady, Version: 2, Error: "disk full"},
	}
	for want, tpl := range cases {
		if got := templateState(tpl); !strings.Contains(got, want) {
			t.Errorf("%+v: got %q, want %q", tpl, got, want)
		}
	}
}
