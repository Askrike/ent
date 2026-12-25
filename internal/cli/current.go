package cli

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Askrike/ent/internal/client"
)

const currentRef = "current"

var errNoTerminal = errors.New("current only works in an interactive terminal: pass the sandbox name")

func currentPath() string {
	return filepath.Join(filepath.Dir(client.ConfigPath()), "current.json")
}

func loadCurrent() map[string]string {
	terminals := map[string]string{}
	b, err := os.ReadFile(currentPath())
	if err == nil {
		json.Unmarshal(b, &terminals)
	}
	return terminals
}

func saveCurrent(terminals map[string]string) error {
	for sid := range terminals {
		if !sessionAlive(sid) {
			delete(terminals, sid)
		}
	}
	b, err := json.MarshalIndent(terminals, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(currentPath()), 0o700); err != nil {
		return err
	}
	return os.WriteFile(currentPath(), b, 0o600)
}

func currentSandbox() (string, error) {
	sid, err := terminalSession()
	if err != nil {
		return "", err
	}
	name := loadCurrent()[sid]
	if name == "" {
		return "", errors.New("no current sandbox in this terminal: run ent use <sandbox> or ent new, or pass the sandbox name")
	}
	return name, nil
}

var errUseNeedsTerminal = errors.New("ent use remembers the sandbox for this terminal, so it needs an interactive one: set ENT_SANDBOX or pass the sandbox name to each command instead")

func setCurrentSandbox(name string) error {
	sid, err := terminalSession()
	if err != nil {
		return errUseNeedsTerminal
	}
	terminals := loadCurrent()
	terminals[sid] = name
	return saveCurrent(terminals)
}

func clearCurrentSandbox() error {
	sid, err := terminalSession()
	if err != nil {
		return err
	}
	terminals := loadCurrent()
	delete(terminals, sid)
	return saveCurrent(terminals)
}

func replaceCurrentSandbox(from, to string) {
	terminals := loadCurrent()
	changed := false
	for sid, name := range terminals {
		if name == from {
			if to == "" {
				delete(terminals, sid)
			} else {
				terminals[sid] = to
			}
			changed = true
		}
	}
	if changed {
		saveCurrent(terminals)
	}
}

func resolveCurrent(ref string) (string, error) {
	if ref != currentRef {
		return ref, nil
	}
	return currentSandbox()
}

func sandboxArgPositions(cmd *cobra.Command) (first, all bool) {
	fields := strings.Fields(cmd.Use)
	if len(fields) < 2 {
		return false, false
	}
	switch fields[1] {
	case "<sandbox>", "[sandbox]":
		return true, false
	case "<sandbox>...":
		return true, true
	}
	return false, false
}

const explicitSandbox = "ent/explicit-sandbox"

func acceptCurrent(cmd *cobra.Command) {
	for _, sub := range cmd.Commands() {
		acceptCurrent(sub)
	}
	explainArgErrors(cmd)
	first, all := sandboxArgPositions(cmd)
	if !first || cmd.RunE == nil {
		return
	}
	validate := cmd.Args
	omitted := func(cmd *cobra.Command, args []string) bool {
		return validate != nil && cmd.Annotations[explicitSandbox] == "" &&
			validate(cmd, args) != nil && validate(cmd, append([]string{currentRef}, args...)) == nil
	}
	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if omitted(cmd, args) {
			return nil
		}
		if validate == nil {
			return nil
		}
		return validate(cmd, args)
	}
	run := cmd.RunE
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if omitted(cmd, args) {
			name, err := defaultSandbox(cmd, args)
			if err != nil {
				return err
			}
			args = append([]string{name}, args...)
		}
		sandboxArgs := len(args)
		if !all {
			sandboxArgs = min(sandboxArgs, 1)
		}
		if dash := cmd.ArgsLenAtDash(); dash >= 0 {
			sandboxArgs = min(sandboxArgs, dash)
		}
		resolved := append([]string(nil), args...)
		for i := range sandboxArgs {
			name, err := resolveCurrent(resolved[i])
			if err != nil {
				return err
			}
			resolved[i] = name
		}
		return run(cmd, resolved)
	}
}

func defaultSandbox(cmd *cobra.Command, args []string) (string, error) {
	c, err := mustClient()
	if err != nil {
		return "", err
	}
	if len(args) > 0 && args[0] != currentRef {
		if _, err := c.GetSandbox(cmd.Context(), args[0]); err == nil {
			return "", fmt.Errorf("missing %s\nusage: %s", argName(cmd, len(args)), cmd.UseLine())
		}
	}
	sb, err := resolveSandbox(cmd.Context(), c, "")
	if errors.Is(err, errNoSandboxSelected) {
		return "", fmt.Errorf("missing sandbox name: pass it, run ent use <sandbox> in this terminal, or set $%s\nusage: %s", sandboxEnv, cmd.UseLine())
	}
	if err != nil {
		return "", err
	}
	return sb.Name, nil
}

func explainArgErrors(cmd *cobra.Command) {
	validate := cmd.Args
	if validate == nil {
		return
	}
	cmd.Args = func(cmd *cobra.Command, args []string) error {
		err := validate(cmd, args)
		if err == nil {
			return nil
		}
		if len(args) > 1 && mistypedSubcommand(cmd, args[0]) {
			return unknownSubcommand(cmd, args[0])
		}
		return fmt.Errorf("%s\nusage: %s", argProblem(cmd, args, validate, err), cmd.UseLine())
	}
}

func mistypedSubcommand(cmd *cobra.Command, name string) bool {
	if !cmd.HasSubCommands() {
		return false
	}
	cmd.SuggestionsMinimumDistance = cmp.Or(cmd.SuggestionsMinimumDistance, 1)
	return len(cmd.SuggestionsFor(name)) > 0
}

func argProblem(cmd *cobra.Command, args []string, validate cobra.PositionalArgs, err error) string {
	switch {
	case validate(cmd, append(append([]string(nil), args...), "x")) == nil || validate(cmd, append(append([]string(nil), args...), "x", "x")) == nil:
		if name := missingArgName(cmd, len(args)); name != "" {
			return "missing " + name
		}
		return "missing an argument"
	case acceptsFewer(cmd, args, validate):
		return "too many arguments"
	}
	return err.Error()
}

func acceptsFewer(cmd *cobra.Command, args []string, validate cobra.PositionalArgs) bool {
	for n := len(args) - 1; n >= 0; n-- {
		if validate(cmd, args[:n]) == nil {
			return true
		}
	}
	return false
}

func missingArgName(cmd *cobra.Command, position int) string {
	for i := position; ; i++ {
		name := argName(cmd, i)
		if name == "" {
			return argName(cmd, position)
		}
		if !strings.HasPrefix(name, "[") {
			return name
		}
	}
}

func argName(cmd *cobra.Command, position int) string {
	var names []string
	for _, f := range strings.Fields(cmd.Use)[1:] {
		if f != "--" {
			names = append(names, f)
		}
	}
	if position < len(names) {
		return names[position]
	}
	return ""
}
