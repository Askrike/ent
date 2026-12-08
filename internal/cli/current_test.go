package cli

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func commandTree(sub *cobra.Command) *cobra.Command {
	root := &cobra.Command{Use: "bat"}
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
	if err := host.Args(host, []string{"salty-sloop", "8000"}); err != nil {
		t.Fatalf("host salty-sloop 8000: %v", err)
	}
	err := host.Args(host, nil)
	if err == nil || !strings.HasPrefix(err.Error(), "missing <sandbox>\nusage: bat host <sandbox> <port>") {
		t.Fatalf("host with no arguments: %v", err)
	}
	err = host.Args(host, []string{"a", "b", "c"})
	if err == nil || !strings.HasPrefix(err.Error(), "too many arguments\nusage: bat host") {
		t.Fatalf("host with three arguments: %v", err)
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
	if err == nil || !strings.HasPrefix(err.Error(), "missing KEY=VALUE...\nusage: bat set KEY=VALUE...") {
		t.Fatalf("set with no arguments: %v", err)
	}
	exec := commandTree(&cobra.Command{Use: "exec [sandbox] -- <command...>", Args: cobra.MinimumNArgs(2), RunE: noop})
	if got := argName(exec, 1); got != "<command...>" {
		t.Fatalf("argName(exec, 1) = %q", got)
	}
}

func TestHostAcceptsAMissingPort(t *testing.T) {
	host := commandTree(hostCmd())
	for _, args := range [][]string{nil, {"8000"}, {"salty-sloop"}, {"salty-sloop", "8000"}} {
		if err := host.Args(host, args); err != nil {
			t.Fatalf("host %v: %v", args, err)
		}
	}
	if err := host.Args(host, []string{"a", "b", "c"}); err == nil {
		t.Fatal("host with three arguments was accepted")
	}
}
