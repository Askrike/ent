package cli

import (
	"os"
	"regexp"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"golang.org/x/term"
)

const minWrapWidth = 40

const helpTemplate = `{{with (or .Long .Short)}}{{. | trimTrailingWhitespaces | wrapHelp}}

{{end}}{{if or .Runnable .HasSubCommands}}{{.UsageString}}{{end}}`

func wrapHelpToTerminal(root *cobra.Command) {
	cobra.AddTemplateFunc("wrapHelp", func(text string) string { return wrapHelpText(text, helpWidth()) })
	cobra.AddTemplateFunc("wrappedFlags", func(flags *pflag.FlagSet) string { return flags.FlagUsagesWrapped(flagWidth(helpWidth())) })
	root.SetHelpTemplate(helpTemplate)
	usage := root.UsageTemplate()
	usage = strings.ReplaceAll(usage, ".LocalFlags.FlagUsages", "wrappedFlags .LocalFlags")
	usage = strings.ReplaceAll(usage, ".InheritedFlags.FlagUsages", "wrappedFlags .InheritedFlags")
	root.SetUsageTemplate(usage)
	shortenDurationDefaults(root)
}

func shortenDurationDefaults(cmd *cobra.Command) {
	cmd.LocalFlags().VisitAll(func(f *pflag.Flag) {
		if f.Value.Type() == "duration" {
			f.DefValue = shortDuration(f.DefValue)
		}
	})
	for _, sub := range cmd.Commands() {
		shortenDurationDefaults(sub)
	}
}

func shortDuration(d string) string {
	if d == "0s" {
		return d
	}
	if rest, ok := strings.CutSuffix(d, "m0s"); ok {
		d = rest + "m"
	}
	if rest, ok := strings.CutSuffix(d, "h0m"); ok {
		d = rest + "h"
	}
	return d
}

func helpWidth() int {
	cols, _, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || cols < minWrapWidth {
		return 0
	}
	return cols - 1
}

const minFlagWrapWidth = 70

func flagWidth(width int) int {
	if width < minFlagWrapWidth {
		return 0
	}
	return width
}

func wrapHelpText(text string, width int) string {
	if width <= 0 {
		return text
	}
	lines := strings.Split(text, "\n")
	var out []string
	for _, line := range lines {
		if len([]rune(line)) <= width {
			out = append(out, line)
			continue
		}
		out = append(out, wrapHanging(line, width)...)
	}
	return strings.Join(out, "\n")
}

var optionColumn = regexp.MustCompile(`^( *\S.*?  +)\S`)

func wrapHanging(line string, width int) []string {
	hang := len(line) - len(strings.TrimLeft(line, " "))
	if hang > 0 {
		if m := optionColumn.FindStringSubmatch(line); m != nil {
			hang = len([]rune(m[1]))
		}
	}
	if hang > width/2 {
		return []string{line}
	}
	head := []rune(line)[:hang]
	lines := wrap(string([]rune(line)[hang:]), width-hang)
	pad := strings.Repeat(" ", hang)
	for i := range lines {
		if i == 0 {
			lines[i] = string(head) + lines[i]
		} else {
			lines[i] = pad + lines[i]
		}
	}
	return lines
}
