package cli

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func commandTree(sub *cobra.Command) *cobra.Command {
	root := &cobra.Command{Use: "ent"}
	root.AddCommand(sub)
	acceptCurrent(root)
	return sub
}

func noop(*cobra.Command, []string) error { return nil }

func TestSandboxArgumentMayBeLeftOut(t *testing.T) {
	host := commandTree(&cobra.Command{Use: "host <sandbox> <port>", Args: cobra.ExactArgs(2), RunE: noop})
	if err := host.Args(host, []string{"8000"}); err != nil {
		t.Fatalf("host 8000: %v", err)
	}
	if err := host.Args(host, []string{"mossy-oak", "8000"}); err != nil {
		t.Fatalf("host mossy-oak 8000: %v", err)
	}
	err := host.Args(host, nil)
	if err == nil || !strings.HasPrefix(err.Error(), "missing <sandbox>\nusage: ent host <sandbox> <port>") {
		t.Fatalf("host with no arguments: %v", err)
	}
	err = host.Args(host, []string{"a", "b", "c"})
	if err == nil || !strings.HasPrefix(err.Error(), "too many arguments\nusage: ent host") {
		t.Fatalf("host with three arguments: %v", err)
	}
}

func TestSeveralExtraArgumentsAreTooManyArgumentsToo(t *testing.T) {
	login := commandTree(&cobra.Command{Use: "login [url]", Args: cobra.MaximumNArgs(1), RunE: noop})
	err := login.Args(login, []string{"not", "a", "url"})
	if err == nil || !strings.HasPrefix(err.Error(), "too many arguments\nusage: ent login [url]") {
		t.Fatalf("login with three arguments: %v", err)
	}
}

func TestExplicitSandboxCommandsNeedTheName(t *testing.T) {
	rm := commandTree(&cobra.Command{Use: "rm <sandbox>...", Args: cobra.MinimumNArgs(1), RunE: noop, Annotations: map[string]string{explicitSandbox: "true"}})
	err := rm.Args(rm, nil)
	if err == nil || !strings.HasPrefix(err.Error(), "missing <sandbox>...") {
		t.Fatalf("rm with no arguments: %v", err)
	}
}

func TestArgumentErrorsNameWhatIsMissing(t *testing.T) {
	set := commandTree(&cobra.Command{Use: "set KEY=VALUE...", Args: cobra.MinimumNArgs(1), RunE: noop})
	err := set.Args(set, nil)
	if err == nil || !strings.HasPrefix(err.Error(), "missing KEY=VALUE...\nusage: ent set KEY=VALUE...") {
		t.Fatalf("set with no arguments: %v", err)
	}
	exec := commandTree(&cobra.Command{Use: "exec [sandbox] -- <command...>", Args: cobra.MinimumNArgs(2), RunE: noop})
	if got := argName(exec, 1); got != "<command...>" {
		t.Fatalf("argName(exec, 1) = %q", got)
	}
}

func TestHostAcceptsAMissingPort(t *testing.T) {
	host := commandTree(hostCmd())
	for _, args := range [][]string{nil, {"8000"}, {"mossy-oak"}, {"mossy-oak", "8000"}} {
		if err := host.Args(host, args); err != nil {
			t.Fatalf("host %v: %v", args, err)
		}
	}
	if err := host.Args(host, []string{"a", "b", "c"}); err == nil {
		t.Fatal("host with three arguments was accepted")
	}
}

func TestAMistypedSubcommandWithArgumentsIsSuggestedNotTooManyArguments(t *testing.T) {
	sessions := &cobra.Command{Use: "sessions [session-id]", Args: cobra.MaximumNArgs(1), RunE: noop}
	sessions.AddCommand(&cobra.Command{Use: "interrupt <session-id>...", RunE: noop})
	commandTree(sessions)
	err := sessions.Args(sessions, []string{"interupt", "3f9a"})
	if err == nil || err.Error() != `unknown command "interupt" for "ent sessions"; did you mean interrupt?` {
		t.Fatalf("got %v", err)
	}
	err = sessions.Args(sessions, []string{"3f9a", "b2c4"})
	if err == nil || !strings.HasPrefix(err.Error(), "too many arguments\nusage: ent sessions") {
		t.Fatalf("got %v", err)
	}
}

func TestAMissingArgumentNamesTheRequiredOneAfterAnOptionalSandbox(t *testing.T) {
	exec := commandTree(&cobra.Command{Use: "exec [sandbox] -- <command...>", Args: cobra.MinimumNArgs(2), RunE: noop})
	err := exec.Args(exec, nil)
	if err == nil || !strings.HasPrefix(err.Error(), "missing <command...>\n") {
		t.Fatalf("exec with no arguments: %v", err)
	}
	optional := commandTree(&cobra.Command{Use: "pull [path]", Args: cobra.MinimumNArgs(1), RunE: noop})
	if err := optional.Args(optional, nil); err == nil || !strings.HasPrefix(err.Error(), "missing [path]\n") {
		t.Fatalf("only optional names left: %v", err)
	}
}
