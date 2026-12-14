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
