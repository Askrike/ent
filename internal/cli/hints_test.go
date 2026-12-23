package cli

import (
	"errors"
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/client"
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
		{errors.New("sandbox mossy-oak is stopped"), "start it with: ent start mossy-oak"},
		{&client.APIError{Status: 409, Message: "sandbox is not running", Sandbox: "brave-ketch"}, "start it with: ent start brave-ketch"},
		{&client.APIError{Status: 409, Message: "brave-ketch is stopped; start it first", Sandbox: "brave-ketch"}, "start it with: ent start brave-ketch"},
		{&client.APIError{Status: 409, Message: "brave-ketch is still starting; try again in a few seconds", Sandbox: "brave-ketch"}, ""},
		{&client.APIError{Status: 404, Message: `sandbox "nope" not found`, Sandbox: "nope"}, "ent ls lists your sandboxes"},
		{&client.APIError{Status: 404, Message: `routine "nope" not found`}, "ent routine ls lists your routines"},
		{errors.New(`unknown command "lss" for "ent"`), "ent --help lists every command"},
		{errors.New(`unknown command "lss" for "ent routine"`), ""},
		{&client.APIError{Status: 404, Message: "session not found", Sandbox: "nope"}, ""},
		{errors.New("something else"), ""},
		{&client.APIError{Status: 502, Message: "worker is offline", Sandbox: "brave-ketch"}, "its worker is offline; ent worker ls shows when it is back"},
		{errors.New("worker is offline"), "its worker is offline; ent worker ls shows when it is back"},
		{&client.APIError{Status: 503, Message: "no worker can take this sandbox: gcp-n2 has 344 MB memory free; w2 is offline"}, "stop a sandbox you are not using (ent ls, ent stop NAME) or wait until the offline worker is back (ent worker ls)"},
		{&client.APIError{Status: 503, Message: "no worker can take this sandbox: gcp-n2 has 50 GB disk free, and its running sandboxes can still grow by 90 GB, which leaves no room for another disk; w2 is offline"}, "stop a sandbox you are not using, which frees its memory and the disk it may still grow into (ent ls, ent stop NAME), or wait until the offline worker is back (ent worker ls)"},
		{&client.APIError{Status: 503, Message: "no worker can take this sandbox: gcp-n2 has 344 MB memory free"}, "no worker has the 1 GB of memory the smallest sandbox needs; stop a sandbox you are not using (ent ls, ent stop NAME)"},
		{&client.APIError{Status: 503, Message: "no worker can take this sandbox: gcp-n2 has 344 MB memory free; w2 has 3 GB disk free"}, "no size fits on any worker right now: stop a sandbox you are not using to free memory, or delete one you no longer need to free disk (ent ls, ent stop NAME, ent rm NAME)"},
		{&client.APIError{Status: 503, Message: "no worker can take this sandbox: gcp-n2 has 139 MB memory free; w2 has 50 GB disk free, and its running sandboxes can still grow by 80 GB"}, "no size fits on any worker right now: stop a sandbox you are not using, which frees its memory and the disk it may grow into, or delete one you no longer need (ent ls, ent stop NAME, ent rm NAME)"},
		{&client.APIError{Status: 503, Message: "no worker can take this sandbox: gcp-n2 has 2392 MB memory free; w2 has 3 GB disk free"}, "stop a sandbox you are not using (ent ls, ent stop NAME) or pick a smaller --size"},
		{&client.APIError{Status: 503, Code: api.ErrorNoRoom, Message: "no worker can take this sandbox: gcp-n2 has 2699 MB memory free; w2 has 40 GB disk free, and its running sandboxes can still grow by 60 GB"}, "no size fits on any worker right now: stop a sandbox you are not using, which frees its memory and the disk it may grow into, or delete one you no longer need (ent ls, ent stop NAME, ent rm NAME)"},
		{&client.APIError{Status: 503, Code: api.ErrorNoRoom, Message: "no worker can take this sandbox: gcp-n2 has 2699 MB memory free; w2 has 2392 MB memory free"}, "no size fits on any worker right now: stop a sandbox you are not using (ent ls, ent stop NAME)"},
		{&client.APIError{Status: 503, Message: "no worker has room to start web: gcp-n2 has 344 MB memory free; w2 has 344 MB memory free"}, "stop a sandbox you are not using to make room (ent ls, ent stop NAME)"},
		{&client.APIError{Status: 409, Message: "web is running; stop it before moving it"}, "ent stop web && ent move web"},
		{&client.APIError{Status: 503, Message: "no worker has room for a copy of web, which needs 2 GB of memory: gcp-n2 has 344 MB memory free; w2 has 344 MB memory free"}, "stop a sandbox you are not using to make room (ent ls, ent stop NAME)"},
		{&client.APIError{Status: 503, Message: "no other worker can take web: w2 has 344 MB memory free"}, "stop a sandbox you are not using on another worker to make room (ent ls, ent stop NAME)"},
		{&client.APIError{Status: 503, Message: "web cannot start because gcp-n2 has 344 MB memory free, and it cannot move: no other worker can take web: w2 has 344 MB memory free"}, "stop a sandbox you are not using to make room (ent ls, ent stop NAME)"},
		{&client.APIError{Status: 503, Message: "a copy of running web needs 4 GB of memory on its own worker, and gcp-n2 has 344 MB memory free"}, "stop a sandbox you are not using on that worker (ent ls, ent stop NAME), or stop this one and fork it again"},
		{&client.APIError{Status: 503, Message: "a copy of running web needs 4 GB of memory on its own worker, and gcp-n2 has 344 MB memory free. Stop web and fork it again to copy it to w2, which has room"}, ""},
		{&client.APIError{Status: 503, Message: "no worker can take this sandbox: gcp-n2 has 4440 MB memory free; w2 is offline", Fits: &api.Size{Name: "custom", CPUs: 2, MemoryMB: 4096, DiskGB: 30}}, "a smaller sandbox fits: --cpus 2 --memory 4096 --disk 30, or stop a sandbox you are not using (ent ls, ent stop NAME)"},
		{&client.APIError{Status: 503, Message: "no worker can take this sandbox: gcp-n2 has 1300 MB memory free", Fits: &api.Size{Name: "custom", CPUs: 1, MemoryMB: 1024, DiskGB: 20}}, "a smaller sandbox fits: --cpus 1 --memory 1024 --disk 20, or stop a sandbox you are not using (ent ls, ent stop NAME)"},
		{&client.APIError{Status: 503, Code: api.ErrorNoRoom, Message: "There's no room for a sandbox this size right now. Pick a smaller size, or try again in a few minutes.", Fits: &api.Size{Name: "small", CPUs: 2, MemoryMB: 4096, DiskGB: 25}}, "a smaller sandbox fits: --size small, or stop a sandbox you are not using (ent ls, ent stop NAME)"},
		{&client.APIError{Status: 503, Message: "no worker can take this sandbox: gcp-n2 has 2392 MB memory free"}, "stop a sandbox you are not using (ent ls, ent stop NAME) or pick a smaller --size"},
		{&client.APIError{Status: 503, Message: "no worker can take this sandbox: w2 has 50 GB disk free, and its running sandboxes can still grow by 79 GB"}, "running sandboxes hold the disk they may still grow into: stop one you are not using, or delete one you no longer need (ent ls, ent stop NAME, ent rm NAME)"},
		{&client.APIError{Status: 503, Message: "no worker can take this sandbox: w2 has 8 GB disk free"}, "the workers are short of disk, which stopping does not free: delete a sandbox you no longer need (ent ls, ent rm NAME)"},
	}
	for _, c := range cases {
		if got := errorHint(c.err); got != c.want {
			t.Errorf("errorHint(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}

func TestErrorHintExplainsThatASandboxCannotReachItself(t *testing.T) {
	loggedOut(t)
	t.Setenv("ENT_SANDBOX_TOKEN", "ent_sandbox")
	t.Setenv("ENT_SANDBOX_NAME", "mossy-oak")
	got := errorHint(&client.APIError{Status: 404, Message: `sandbox "mossy-oak" not found`, Sandbox: "mossy-oak"})
	if !strings.Contains(got, "mossy-oak is this sandbox") {
		t.Fatalf("got %q", got)
	}
}

func TestErrorHintForAPlainNoRoomRefusalNamesTheCommands(t *testing.T) {
	refusal := &client.APIError{Status: 503, Code: api.ErrorNoRoom, Message: "There's no room for a sandbox this size right now. Stop a sandbox you aren't using, pick a smaller size, or try again in a few minutes."}
	if got := errorHint(refusal); got != "ent ls lists your sandboxes; ent stop NAME stops one you are not using" {
		t.Errorf("hint = %q", got)
	}
}

func TestErrorHintForANoRoomRefusalToSomeoneWithNothingRunningAddsNothing(t *testing.T) {
	refusal := &client.APIError{Status: 503, Code: api.ErrorNoRoom, Message: "There's no room for a new sandbox right now. Try again in a few minutes."}
	if got := errorHint(refusal); got != "" {
		t.Errorf("hint = %q, want none: there is nothing to stop", got)
	}
}

func TestErrorHintForAnUnknownSizePointsAtEntSizes(t *testing.T) {
	got := errorHint(&client.APIError{Status: 400, Message: `unknown size "tiny"; choose small, medium or large`})
	if !strings.Contains(got, "ent sizes") {
		t.Errorf("hint = %q", got)
	}
}

func TestFirstSandboxRefusalMatchesEntNewForSomeoneWithNothingRunning(t *testing.T) {
	if errServerFull.Error() != "There's no room for a new sandbox right now. Try again in a few minutes." {
		t.Fatalf("got %q", errServerFull)
	}
	if got := errorHint(errServerFull); got != "" {
		t.Fatalf("hint %q: a first-time user has nothing to stop", got)
	}
}
