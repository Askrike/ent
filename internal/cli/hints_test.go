package cli

import (
	"errors"
	"testing"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/client"
)

func TestClosestNameSuggestsNearTypos(t *testing.T) {
	list := []api.Sandbox{{Name: "ux-test-cli"}, {Name: "ratatosk-watch"}, {Name: "claude-home"}}
	cases := map[string]string{
		"ux-test-cl":    "ux-test-cli",
		"ratatosk-wach": "ratatosk-watch",
		"claude-hmoe":   "claude-home",
		"zzzzzzzz":      "",
		"ab":            "",
	}
	for typo, want := range cases {
		if got := closestName(typo, list); got != want {
			t.Errorf("closestName(%q) = %q, want %q", typo, got, want)
		}
	}
}

func TestErrorHintSuggestsStartingStoppedSandboxes(t *testing.T) {
	loggedOut(t)
	cases := []struct {
		err  error
		want string
	}{
		{errors.New("sandbox salty-sloop is stopped"), "start it with: bat start salty-sloop"},
		{&client.APIError{Status: 409, Message: "sandbox is not running", Sandbox: "brave-ketch"}, "start it with: bat start brave-ketch"},
		{&client.APIError{Status: 409, Message: "brave-ketch is stopped; start it first", Sandbox: "brave-ketch"}, "start it with: bat start brave-ketch"},
		{&client.APIError{Status: 409, Message: "brave-ketch is still starting; try again in a few seconds", Sandbox: "brave-ketch"}, ""},
		{&client.APIError{Status: 404, Message: `sandbox "nope" not found`, Sandbox: "nope"}, "bat ls lists your sandboxes"},
		{errors.New(`unknown command "lss" for "bat"`), "bat --help lists every command"},
		{errors.New(`unknown command "lss" for "bat routine"`), ""},
		{&client.APIError{Status: 404, Message: "session not found", Sandbox: "nope"}, ""},
		{errors.New("something else"), ""},
		{&client.APIError{Status: 502, Message: "worker is offline", Sandbox: "brave-ketch"}, "its worker is offline; bat worker ls shows when it is back"},
		{errors.New("worker is offline"), "its worker is offline; bat worker ls shows when it is back"},
		{&client.APIError{Status: 503, Message: "no worker can take this sandbox: gcp-n2 has 344 MB memory free; w2 is offline"}, "stop a sandbox you are not using (bat ls, bat stop NAME) or wait until the offline worker is back (bat worker ls)"},
		{&client.APIError{Status: 503, Message: "no worker can take this sandbox: gcp-n2 has 344 MB memory free"}, "no worker has the 1 GB of memory the smallest sandbox needs; stop a sandbox you are not using (bat ls, bat stop NAME)"},
		{&client.APIError{Status: 503, Message: "no worker can take this sandbox: gcp-n2 has 344 MB memory free; w2 has 3 GB disk free"}, "stop a sandbox you are not using (bat ls, bat stop NAME) or pick a smaller --size"},
		{&client.APIError{Status: 503, Message: "no worker has room to start web: gcp-n2 has 344 MB memory free; w2 has 344 MB memory free"}, "stop a sandbox you are not using to make room (bat ls, bat stop NAME)"},
		{&client.APIError{Status: 409, Message: "web is running; stop it before moving it"}, "bat stop web && bat move web"},
		{&client.APIError{Status: 503, Message: "no worker has room for a copy of web, which needs 2 GB of memory: gcp-n2 has 344 MB memory free; w2 has 344 MB memory free"}, "stop a sandbox you are not using to make room (bat ls, bat stop NAME)"},
		{&client.APIError{Status: 503, Message: "no other worker can take web: w2 has 344 MB memory free"}, "stop a sandbox you are not using on another worker to make room (bat ls, bat stop NAME)"},
		{&client.APIError{Status: 503, Message: "web cannot start because gcp-n2 has 344 MB memory free, and it cannot move: no other worker can take web: w2 has 344 MB memory free"}, "stop a sandbox you are not using to make room (bat ls, bat stop NAME)"},
		{&client.APIError{Status: 503, Message: "a copy of running web needs 4 GB of memory on its own worker, and gcp-n2 has 344 MB memory free"}, "stop a sandbox you are not using on that worker (bat ls, bat stop NAME), or stop this one and fork it again"},
		{&client.APIError{Status: 503, Message: "a copy of running web needs 4 GB of memory on its own worker, and gcp-n2 has 344 MB memory free. Stop web and fork it again to copy it to w2, which has room"}, ""},
		{&client.APIError{Status: 503, Message: "no worker can take this sandbox: gcp-n2 has 4440 MB memory free; w2 is offline", Fits: &api.Size{Name: "custom", CPUs: 2, MemoryMB: 4096, DiskGB: 30}}, "a smaller sandbox fits: --cpus 2 --memory 4096 --disk 30, or stop a sandbox you are not using (bat ls, bat stop NAME)"},
		{&client.APIError{Status: 503, Message: "no worker can take this sandbox: gcp-n2 has 1300 MB memory free", Fits: &api.Size{Name: "custom", CPUs: 1, MemoryMB: 1024, DiskGB: 20}}, "a smaller sandbox fits: --cpus 1 --memory 1024 --disk 20, or stop a sandbox you are not using (bat ls, bat stop NAME)"},
		{&client.APIError{Status: 503, Message: "no worker can take this sandbox: gcp-n2 has 2392 MB memory free"}, "stop a sandbox you are not using (bat ls, bat stop NAME) or pick a smaller --size"},
	}
	for _, c := range cases {
		if got := errorHint(c.err); got != c.want {
			t.Errorf("errorHint(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}
