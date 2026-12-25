package cli

import (
	"errors"
	"slices"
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

func TestAFlagValueOfTheWrongTypeIsExplainedWithoutGoParserWords(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{`invalid argument "two" for "--cpus" flag: strconv.ParseInt: parsing "two": invalid syntax`, `--cpus takes a whole number, not "two"`},
		{`invalid argument "x" for "-n, --lines" flag: strconv.ParseInt: parsing "x": invalid syntax`, `--lines takes a whole number, not "x"`},
		{`invalid argument "soon" for "--wait" flag: time: invalid duration "soon"`, `--wait takes a duration such as 30s, 10m or 2h, not "soon"`},
		{`unknown flag: --jsn`, `unknown flag: --jsn`},
	} {
		if got := plainFlagError(errors.New(tc.in)).Error(); got != tc.want {
			t.Errorf("plainFlagError(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestJSONErrorsAreAskedForOnlyBeforeTheCommandSeparator(t *testing.T) {
	if !asksForJSON([]string{"lss", "--json"}) {
		t.Error("ent lss --json should get a JSON error")
	}
	if asksForJSON([]string{"exec", "mossy-oak", "--", "tool", "--json"}) {
		t.Error("--json after -- belongs to the command run in the sandbox")
	}
}

func TestPortsOutsideOneTo65535AreRefusedInPlainWords(t *testing.T) {
	for _, arg := range []string{"0", "65536", "70000", "abc", "-1"} {
		if _, err := parsePort(arg); err == nil || !strings.Contains(err.Error(), "1 to 65535") {
			t.Errorf("parsePort(%q) = %v", arg, err)
		}
	}
	if port, err := parsePort("3000"); err != nil || port != 3000 {
		t.Errorf("parsePort(3000) = %d, %v", port, err)
	}
}

func TestHelpForAnUnknownCommandIsAnErrorWithSuggestions(t *testing.T) {
	root := &cobra.Command{Use: "ent"}
	root.AddCommand(&cobra.Command{Use: "ls", Run: func(*cobra.Command, []string) {}})
	err := helpCmd(root).RunE(root, []string{"lss"})
	if err == nil || !strings.Contains(err.Error(), "did you mean ls") {
		t.Fatalf("err = %v", err)
	}
}

func TestTopLevelTypoSuggestsOnOneLineLikeSubcommandTypos(t *testing.T) {
	got := plainUnknownCommand(nil, errors.New("unknown command \"lss\" for \"ent\"\n\nDid you mean this?\n\tls\n\tssh\n\tuse\n"))
	if got.Error() != `unknown command "lss" for "ent"; did you mean ls or ssh or use?` {
		t.Fatalf("got %q", got)
	}
	plain := errors.New(`unknown command "zzz" for "ent"`)
	if plainUnknownCommand(nil, plain) != plain {
		t.Fatal("an error without suggestions was changed")
	}
}

func TestATypoThatACommandNamesAsItsSynonymSuggestsOnlyThatCommand(t *testing.T) {
	root := &cobra.Command{Use: "ent"}
	for _, sub := range []*cobra.Command{
		{Use: "ls", Run: func(*cobra.Command, []string) {}},
		{Use: "rm", Run: func(*cobra.Command, []string) {}},
		{Use: "push", SuggestFor: []string{"cp"}, Run: func(*cobra.Command, []string) {}},
		{Use: "pull", SuggestFor: []string{"cp"}, Run: func(*cobra.Command, []string) {}},
	} {
		root.AddCommand(sub)
	}
	got := plainUnknownCommand(root, errors.New("unknown command \"cp\" for \"ent\"\n\nDid you mean this?\n\tls\n\tpull\n\tpush\n\trm\n"))
	if got.Error() != `unknown command "cp" for "ent"; did you mean pull or push?` {
		t.Fatalf("got %q", got)
	}
}

func TestAMissingRequiredFlagReadsLikeAMissingArgument(t *testing.T) {
	cmd := &cobra.Command{Use: "create [name]"}
	parent := &cobra.Command{Use: "routine"}
	parent.AddCommand(cmd)
	got := plainRequiredFlags(cmd, errors.New(`required flag(s) "prompt" not set`)).Error()
	if got != "missing --prompt\nusage: routine create [name]" {
		t.Fatalf("got %q", got)
	}
	got = plainRequiredFlags(cmd, errors.New(`required flag(s) "prompt", "sandbox" not set`)).Error()
	if !strings.HasPrefix(got, "missing --prompt and --sandbox\n") {
		t.Fatalf("got %q", got)
	}
	if other := errors.New("boom"); plainRequiredFlags(cmd, other) != other {
		t.Fatal("changed an unrelated error")
	}
}

func TestAMistypedFlagSuggestsTheClosestOne(t *testing.T) {
	cmd := &cobra.Command{Use: "new", RunE: noop}
	cmd.Flags().String("size", "", "")
	cmd.Flags().Int("memory", 0, "")
	if got := suggestFlag(cmd, errors.New("unknown flag: --szie")).Error(); got != "unknown flag --szie; did you mean --size?" {
		t.Fatalf("got %q", got)
	}
	if got := suggestFlag(cmd, errors.New("unknown flag: --colour")).Error(); got != "unknown flag --colour: new --help lists the flags" {
		t.Fatalf("got %q", got)
	}
	if other := errors.New("flag needs an argument: --size"); suggestFlag(cmd, other) != other {
		t.Fatal("changed an error that is not about an unknown flag")
	}
}

func TestAServerSentenceContinuesTheErrorLabelInLowercase(t *testing.T) {
	if got := afterErrorLabel("There's no room for a new sandbox right now. Try again in a few minutes."); got != "there's no room for a new sandbox right now. Try again in a few minutes." {
		t.Fatalf("got %q", got)
	}
	if got := afterErrorLabel(`sandbox "x" not found`); got != `sandbox "x" not found` {
		t.Fatalf("got %q", got)
	}
}

func TestAShortfallInMegabytesReadsInGigabytesLikeTheDashboard(t *testing.T) {
	got := afterErrorLabel("no worker can take this sandbox: gcp-n2 has 2699 MB memory free; w2 has 512 MB memory free")
	if got != "no worker can take this sandbox: gcp-n2 has 2.6 GB memory free; w2 has 512 MB memory free" {
		t.Fatalf("got %q", got)
	}
}

func TestAnUnknownShortFlagIsExplainedInPlainWords(t *testing.T) {
	cmd := &cobra.Command{Use: "new"}
	got := suggestFlag(cmd, errors.New("unknown shorthand flag: 'b' in -bad"))
	if got.Error() != "unknown flag -b in -bad: new --help lists the flags; a name can't start with a dash" {
		t.Fatalf("got %q", got)
	}
	got = suggestFlag(cmd, errors.New("unknown shorthand flag: 'x' in -x"))
	if got.Error() != "unknown flag -x: new --help lists the flags" {
		t.Fatalf("got %q", got)
	}
}

func TestCommonWordsForACommandSuggestThatCommandAndNeverADestructiveOne(t *testing.T) {
	root := &cobra.Command{Use: "ent"}
	addCommands(root)
	for typed, want := range map[string]string{"run": "exec", "upgrade": "update", "attach": "sessions", "sandboxes": "ls", "sh": "ssh"} {
		if got := commandsSuggestedFor(root, typed); !slices.Equal(got, []string{want}) {
			t.Errorf("%s suggests %v, want %s", typed, got, want)
		}
	}
}
