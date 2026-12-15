package cli

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestUnknownSubcommandsFail(t *testing.T) {
	cases := map[string]string{
		"group rn":    `unknown command "rn" for "root group"; did you mean rm or run?`,
		"group bogus": `unknown command "bogus" for "root group"; see 'root group --help'`,
	}
	for line, want := range cases {
		root := &cobra.Command{Use: "root", SilenceErrors: true, SilenceUsage: true}
		group := &cobra.Command{Use: "group"}
		for _, name := range []string{"rm", "run", "ls"} {
			group.AddCommand(&cobra.Command{Use: name, RunE: func(*cobra.Command, []string) error { return nil }})
		}
		root.AddCommand(group)
		rejectUnknownSubcommands(root)
		root.SetArgs(strings.Fields(line))
		err := root.Execute()
		if err == nil || err.Error() != want {
			t.Errorf("%s: got %v, want %q", line, err, want)
		}
	}
}

func TestBareGroupStillShowsHelp(t *testing.T) {
	root := &cobra.Command{Use: "root"}
	group := &cobra.Command{Use: "group", Short: "a group"}
	group.AddCommand(&cobra.Command{Use: "ls", RunE: func(*cobra.Command, []string) error { return nil }})
	root.AddCommand(group)
	rejectUnknownSubcommands(root)
	var out strings.Builder
	root.SetOut(&out)
	root.SetArgs([]string{"group"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Available Commands") {
		t.Errorf("bare group printed %q", out.String())
	}
}

func TestTopLevelCommandNamesAreUnique(t *testing.T) {
	root := &cobra.Command{Use: "ent"}
	root.AddGroup(&cobra.Group{ID: "sandbox"}, &cobra.Group{ID: "access"}, &cobra.Group{ID: "admin"})
	addCommands(root)
	seen := map[string]string{}
	for _, cmd := range root.Commands() {
		for _, name := range append([]string{cmd.Name()}, cmd.Aliases...) {
			if other, ok := seen[name]; ok {
				t.Errorf("%q is used by both %q and %q", name, other, cmd.Use)
			}
			seen[name] = cmd.Use
		}
	}
}

func TestAdminTakesConsoleSubcommandsAndSandboxToggle(t *testing.T) {
	root := &cobra.Command{Use: "ent", SilenceErrors: true, SilenceUsage: true}
	root.AddGroup(&cobra.Group{ID: "sandbox"}, &cobra.Group{ID: "access"}, &cobra.Group{ID: "admin"})
	addCommands(root)
	rejectUnknownSubcommands(root)
	for line, want := range map[string]string{
		"admin users list --help": "List users",
		"admin audit --help":      "audit",
	} {
		var out strings.Builder
		root.SetOut(&out)
		root.SetArgs(strings.Fields(line))
		if err := root.Execute(); err != nil || !strings.Contains(out.String(), want) {
			t.Errorf("%s: err %v, output %q", line, err, out.String())
		}
	}
	root.SetArgs([]string{"admin", "userz", "list"})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), `unknown command "userz"`) {
		t.Errorf("typo gave %v", err)
	}
}
