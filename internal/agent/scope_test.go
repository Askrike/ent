package agent

import (
	"reflect"
	"testing"
)

func TestScopedCommandForRoot(t *testing.T) {
	got := scopedCommand("/usr/bin/systemd-run", "/usr/bin/setpriv", "/usr/bin/tmux", []string{"-L", "bat-web", "new-session"}, account{name: "root", uid: 0}, 0)
	want := []string{"/usr/bin/systemd-run", "--scope", "--quiet", "--collect", "--slice=bat-sessions.slice", "--property=OOMPolicy=continue", "--", "/usr/bin/tmux", "-L", "bat-web", "new-session"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestScopedCommandDropsToUserWithGroups(t *testing.T) {
	acc := account{name: "user", uid: 1001, gid: 1001, gids: []uint32{1001, 27, 988}}
	got := scopedCommand("/usr/bin/systemd-run", "/usr/bin/setpriv", "/bin/bash", []string{"-l"}, acc, 0)
	want := []string{"/usr/bin/systemd-run", "--scope", "--quiet", "--collect", "--slice=bat-sessions.slice", "--property=OOMPolicy=continue", "--",
		"/usr/bin/setpriv", "--reuid=1001", "--regid=1001", "--groups=1001,27,988", "--", "/bin/bash", "-l"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestScopedCommandClearsGroupsWhenUserHasNone(t *testing.T) {
	got := scopedCommand("run", "setpriv", "/bin/true", nil, account{uid: 5, gid: 6}, 0)
	want := []string{"run", "--scope", "--quiet", "--collect", "--slice=bat-sessions.slice", "--property=OOMPolicy=continue", "--", "setpriv", "--reuid=5", "--regid=6", "--clear-groups", "--", "/bin/true"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}
