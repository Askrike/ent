package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/Askrike/ent/extend"
	"github.com/Askrike/ent/internal/version"
)

var jsonOutput bool

const interruptedExitCode = 130

var serverExtensions []extend.Extension

func ExecuteWith(extensions []extend.Extension) int {
	serverExtensions = extensions
	return Execute()
}

func Execute() int {
	root := &cobra.Command{
		Use:           "ent",
		Short:         "ent: self-hosted cloud sandboxes for coding agents",
		Long:          "ent runs persistent Linux sandboxes with GitHub and Claude Code ready inside.",
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       version.Version,
		PersistentPreRun: func(cmd *cobra.Command, args []string) {
			warnIfOutdated(cmd)
		},
	}
	root.PersistentFlags().BoolVar(&jsonOutput, "json", false, "print machine-readable JSON, the default when output is piped")
	root.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error { return suggestFlag(cmd, plainFlagError(err)) })
	root.SetHelpCommand(helpCmd(root))
	root.AddGroup(
		&cobra.Group{ID: "sandbox", Title: "Sandboxes:"},
		&cobra.Group{ID: "access", Title: "Working inside a sandbox:"},
		&cobra.Group{ID: "admin", Title: "Setup and administration:"},
	)
	addCommands(root)
	wrapHelpToTerminal(root)
	acceptCurrent(root)
	rejectUnknownSubcommands(root)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	interrupted = ctx.Done()
	if ran, err := root.ExecuteContextC(ctx); err != nil {
		var ee exitError
		if errors.As(err, &ee) {
			return int(ee)
		}
		if ctx.Err() != nil || errors.Is(err, errLeftWhileDown) {
			return interruptedExitCode
		}
		if errors.Is(err, errPickCancelled) {
			return 1
		}
		err = plainRequiredFlags(ran, plainUnknownCommand(ran, err))
		hint := errorHint(err)
		if jsonOutput || asksForJSON(os.Args[1:]) {
			out := map[string]string{"error": err.Error()}
			if hint != "" {
				out["hint"] = hint
			}
			printJSON(out)
		} else {
			fmt.Fprintln(os.Stderr, red("error: ")+afterErrorLabel(err.Error()))
			if hint != "" {
				fmt.Fprintln(os.Stderr, dim("› "+hint))
			}
		}
		return 1
	}
	return 0
}

type exitError int

func (e exitError) Error() string {
	return fmt.Sprintf("exit status %d", int(e))
}

func rejectUnknownSubcommands(cmd *cobra.Command) {
	for _, sub := range cmd.Commands() {
		rejectUnknownSubcommands(sub)
	}
	if !cmd.HasParent() || !cmd.HasSubCommands() || cmd.Runnable() {
		return
	}
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return cmd.Help()
		}
		return unknownSubcommand(cmd, args[0])
	}
}

func unknownSubcommand(cmd *cobra.Command, name string) error {
	cmd.SuggestionsMinimumDistance = cmp.Or(cmd.SuggestionsMinimumDistance, 1)
	msg := fmt.Sprintf("unknown command %q for %q", name, cmd.CommandPath())
	if suggestions := cmd.SuggestionsFor(name); len(suggestions) > 0 {
		return fmt.Errorf("%s; did you mean %s?", msg, strings.Join(suggestions, " or "))
	}
	return fmt.Errorf("%s; see '%s --help'", msg, cmd.CommandPath())
}

var cobraSuggestions = regexp.MustCompile(`(?s)^(unknown command "[^"]*" for "[^"]*")\s+Did you mean this\?\s+(.*)$`)

var unknownCommandName = regexp.MustCompile(`^unknown command "([^"]*)"`)

func plainUnknownCommand(cmd *cobra.Command, err error) error {
	m := cobraSuggestions.FindStringSubmatch(err.Error())
	if m == nil {
		return err
	}
	suggestions := strings.Fields(m[2])
	if cmd != nil {
		if name := unknownCommandName.FindStringSubmatch(m[1]); name != nil {
			if meant := commandsSuggestedFor(cmd, name[1]); len(meant) > 0 {
				suggestions = meant
			}
		}
	}
	return fmt.Errorf("%s; did you mean %s?", m[1], strings.Join(suggestions, " or "))
}

func commandsSuggestedFor(cmd *cobra.Command, typed string) []string {
	var names []string
	for _, sub := range cmd.Commands() {
		if sub.IsAvailableCommand() && slices.Contains(sub.SuggestFor, typed) {
			names = append(names, sub.Name())
		}
	}
	return names
}

var badFlagValue = regexp.MustCompile(`^invalid argument "(.*)" for "(.+)" flag: (strconv\.Parse(Int|Uint|Float|Bool)|time: )`)

var requiredFlags = regexp.MustCompile(`^required flag\(s\) (.+) not set$`)

func plainRequiredFlags(cmd *cobra.Command, err error) error {
	m := requiredFlags.FindStringSubmatch(err.Error())
	if m == nil || cmd == nil {
		return err
	}
	var flags []string
	for _, name := range strings.Split(m[1], ", ") {
		flags = append(flags, "--"+strings.Trim(name, `"`))
	}
	return fmt.Errorf("missing %s\nusage: %s", strings.Join(flags, " and "), cmd.UseLine())
}

var unknownLongFlag = regexp.MustCompile(`^unknown flag: --([^\s=]+)$`)

var unknownShorthand = regexp.MustCompile(`^unknown shorthand flag: '(.)' in (-\S+)$`)

func suggestFlag(cmd *cobra.Command, err error) error {
	if m := unknownShorthand.FindStringSubmatch(err.Error()); m != nil {
		if m[2] == "-"+m[1] {
			return fmt.Errorf("unknown flag -%s: %s --help lists the flags", m[1], cmd.CommandPath())
		}
		return fmt.Errorf("unknown flag -%s in %s: %s --help lists the flags; a name can't start with a dash", m[1], m[2], cmd.CommandPath())
	}
	m := unknownLongFlag.FindStringSubmatch(err.Error())
	if m == nil {
		return err
	}
	var names []string
	cmd.Flags().VisitAll(func(f *pflag.Flag) {
		if !f.Hidden {
			names = append(names, f.Name)
		}
	})
	cmd.InheritedFlags().VisitAll(func(f *pflag.Flag) {
		if !f.Hidden {
			names = append(names, f.Name)
		}
	})
	if guess := closestWord(m[1], names); guess != "" {
		return fmt.Errorf("unknown flag --%s; did you mean --%s?", m[1], guess)
	}
	return fmt.Errorf("unknown flag --%s: %s --help lists the flags", m[1], cmd.CommandPath())
}

func afterErrorLabel(message string) string {
	message = memoryInGB(message)
	if rest, ok := strings.CutPrefix(message, "There's "); ok {
		return "there's " + rest
	}
	return message
}

var memoryFreeMB = regexp.MustCompile(`\b(\d{4,}) MB memory free`)

func memoryInGB(message string) string {
	return memoryFreeMB.ReplaceAllStringFunc(message, func(match string) string {
		mb, err := strconv.Atoi(memoryFreeMB.FindStringSubmatch(match)[1])
		if err != nil {
			return match
		}
		return strconv.FormatFloat(float64(mb)/1024, 'f', 1, 64) + " GB memory free"
	})
}

func plainFlagError(err error) error {
	m := badFlagValue.FindStringSubmatch(err.Error())
	if m == nil {
		return err
	}
	value, flag := m[1], m[2]
	if i := strings.LastIndex(flag, "--"); i >= 0 {
		flag = flag[i:]
	}
	switch {
	case strings.HasPrefix(m[3], "time: "):
		return fmt.Errorf("%s takes a duration such as 30s, 10m or 2h, not %q", flag, value)
	case m[4] == "Float":
		return fmt.Errorf("%s takes a number, not %q", flag, value)
	case m[4] == "Bool":
		return fmt.Errorf("%s takes true or false, not %q", flag, value)
	}
	return fmt.Errorf("%s takes a whole number, not %q", flag, value)
}

func asksForJSON(args []string) bool {
	if end := slices.Index(args, "--"); end >= 0 {
		args = args[:end]
	}
	return slices.Contains(args, "--json")
}

func helpCmd(root *cobra.Command) *cobra.Command {
	return &cobra.Command{
		Use:   "help [command]",
		Short: "Help about any command",
		ValidArgsFunction: func(_ *cobra.Command, args []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
			parent, _, err := root.Find(args)
			if err != nil {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			var names []cobra.Completion
			for _, sub := range parent.Commands() {
				if sub.IsAvailableCommand() && strings.HasPrefix(sub.Name(), toComplete) {
					names = append(names, sub.Name())
				}
			}
			return names, cobra.ShellCompDirectiveNoFileComp
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return root.Help()
			}
			target, rest, err := root.Find(args)
			if err != nil || target == nil || len(rest) > 0 {
				parent := root
				if target != nil {
					parent = target
				}
				name := args[len(args)-1]
				if len(rest) > 0 {
					name = rest[0]
				}
				return unknownSubcommand(parent, name)
			}
			return target.Help()
		},
	}
}
