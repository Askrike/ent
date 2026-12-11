package cli

import (
	"strings"
	"testing"

	"github.com/anforsm/bat.dev/internal/api"
)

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
