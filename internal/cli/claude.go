package cli

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/anforsm/bat.dev/internal/agentproto"
	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/client"
)

const (
	sessionPickLimit   = 15
	sessionListTimeout = 30 * time.Second
	sandboxHome        = "/home/user"
)

func claudeCmd() *cobra.Command {
	var cwd, sandboxFlag, sessionPrefix, model string
	var fresh, all bool
	cmd := &cobra.Command{
		Use:     "claude [sandbox] [-- claude args...]",
		GroupID: "access",
		Short:   "Open Claude Code in your selected sandbox, or pick a running session",
		Long: "Opens Claude Code inside a sandbox: the one chosen with 'bat use', or the one you name.\n" +
			"Sessions run in tmux inside the sandbox, so they keep working when you detach (ctrl-b d) or lose your connection,\n" +
			"and the ones started from the dashboard show up here too.\n\n" +
			"With no arguments, bat claude lists the sessions in the sandbox and lets you attach to one or start a new one.\n" +
			"Pass --new, or any Claude arguments, to skip the list and start a new session straight away.",
		Example: "  bat use salty-sloop\n  bat claude\n  bat claude --new --cwd mumis\n  bat claude --session 3f9a\n  bat claude --all\n  bat claude --model sonnet\n  bat claude salty-sloop -- --verbose",
		Args:    cobra.ArbitraryArgs,
		ValidArgsFunction: func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
			if len(args) > 0 {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			return completeSandboxes(cmd, args, toComplete)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := mustClient()
			if err != nil {
				return err
			}
			explicit := sandboxFlag
			if explicit == "" && len(args) > 0 && cmd.ArgsLenAtDash() != 0 {
				if _, err := c.GetSandbox(ctx, args[0]); err == nil {
					explicit, args = args[0], args[1:]
				} else if !client.IsNotFound(err) {
					return err
				}
			}
			interactive := isTTY(os.Stdin) && isTTY(os.Stdout)
			startNew := fresh || len(args) > 0 || model != "" || (!interactive && sessionPrefix == "")
			if model != "" {
				args = append([]string{"--model", model}, args...)
			}
			if all && explicit == "" {
				return attachAcross(ctx, c, sessionPrefix)
			}
			sb, err := resolveSandbox(ctx, c, explicit)
			if err != nil {
				return err
			}
			if sb, err = ensureRunning(ctx, c, sb); err != nil {
				return err
			}
			if startNew {
				return startSession(ctx, c, sb.Name, args, cwd)
			}
			sessions, err := listSessions(ctx, c, sb.Name, all)
			if err != nil {
				info("couldn't list sessions (%s), starting a new one", err)
				return startSession(ctx, c, sb.Name, nil, cwd)
			}
			if sessionPrefix != "" {
				s, err := findSession(sessions, sessionPrefix)
				if err != nil {
					return err
				}
				return openSession(ctx, c, s)
			}
			if len(sessions) == 0 {
				return startSession(ctx, c, sb.Name, nil, cwd)
			}
			return chooseAndOpen(ctx, c, sb.Name, sessions, all, cwd)
		},
	}
	f := cmd.Flags()
	f.StringVar(&cwd, "cwd", "", "directory to start a new session in (relative to /home/user)")
	f.StringVarP(&sandboxFlag, "sandbox", "s", "", "sandbox to use instead of the selected one")
	f.BoolVarP(&fresh, "new", "n", false, "start a new session without listing existing ones")
	f.StringVar(&sessionPrefix, "session", "", "attach to the session whose id starts with this")
	f.StringVarP(&model, "model", "m", "", "model for a new session (default: the one set in the dashboard)")
	f.BoolVarP(&all, "all", "a", false, "list sessions from every running sandbox")
	cmd.Flags().SetInterspersed(false)
	return cmd
}

func listSessions(ctx context.Context, c *client.Client, sandbox string, all bool) ([]api.ClaudeSession, error) {
	ctx, cancel := context.WithTimeout(ctx, sessionListTimeout)
	defer cancel()
	if all {
		return c.ListAllSessions(ctx)
	}
	return c.ListSessions(ctx, sandbox)
}

func attachAcross(ctx context.Context, c *client.Client, prefix string) error {
	sessions, err := listSessions(ctx, c, "", true)
	if err != nil {
		return err
	}
	if prefix != "" {
		s, err := findSession(sessions, prefix)
		if err != nil {
			return err
		}
		return openSession(ctx, c, s)
	}
	if len(sessions) == 0 {
		return errors.New("no Claude sessions in any running sandbox: run bat claude --new")
	}
	if !isTTY(os.Stdin) || !isTTY(os.Stdout) {
		return errors.New("choosing a session needs a terminal: pass --session <id>")
	}
	return chooseAndOpen(ctx, c, "", sessions, true, "")
}

func chooseAndOpen(ctx context.Context, c *client.Client, sandbox string, sessions []api.ClaudeSession, all bool, cwd string) error {
	if len(sessions) > sessionPickLimit {
		sessions = sessions[:sessionPickLimit]
	}
	var items []string
	offset := 0
	if sandbox != "" {
		items = append(items, "+ New session in "+sandbox)
		offset = 1
	}
	for _, s := range sessions {
		items = append(items, sessionLabel(s, all))
	}
	i, err := pick("Claude sessions", items, 0)
	if errors.Is(err, errPickCancelled) {
		return nil
	}
	if err != nil {
		return err
	}
	if i < offset {
		return startSession(ctx, c, sandbox, nil, cwd)
	}
	return openSession(ctx, c, sessions[i-offset])
}

func findSession(sessions []api.ClaudeSession, prefix string) (api.ClaudeSession, error) {
	var match []api.ClaudeSession
	for _, s := range sessions {
		if strings.HasPrefix(s.ID, prefix) {
			match = append(match, s)
		}
	}
	switch len(match) {
	case 0:
		return api.ClaudeSession{}, fmt.Errorf("no session starts with %q: see bat sessions", prefix)
	case 1:
		return match[0], nil
	}
	return api.ClaudeSession{}, fmt.Errorf("%q matches %d sessions, give more of the id", prefix, len(match))
}

func sessionLabel(s api.ClaudeSession, withSandbox bool) string {
	title := firstNonEmpty(s.Title, s.LastPrompt, s.FirstPrompt, "(no prompt)")
	label := fmt.Sprintf("%-9s %-44s %-20s %s", sessionStatus(s), clip(title, 44), clip(shortDir(s.Cwd), 20), ago(s.UpdatedAt))
	if withSandbox {
		label += "  " + s.SandboxName
	}
	return label
}

func sessionStatus(s api.ClaudeSession) string {
	switch {
	case s.Waiting:
		return "◐ waiting"
	case s.Working:
		return "● working"
	case s.Running:
		return "○ idle"
	}
	return "  ended"
}

func shortDir(dir string) string {
	if dir == sandboxHome {
		return "~"
	}
	if rest, ok := strings.CutPrefix(dir, sandboxHome+"/"); ok {
		return "~/" + rest
	}
	return dir
}

func newSessionID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func tmuxSessionName(id string) string {
	return "bat-" + id[:8]
}

func inTmux(id string, claudeArgs []string) []string {
	argv := append([]string{"claude", "--permission-mode", "auto"}, claudeArgs...)
	quoted := make([]string, len(argv))
	for i, a := range argv {
		quoted[i] = shellQuote(a)
	}
	name := tmuxSessionName(id)
	return []string{
		"tmux", "new-session", "-A", "-s", name, "bash -l -c " + shellQuote("exec "+strings.Join(quoted, " ")),
		";", "set-option", "-t", name, "status", "off",
	}
}

func detachHint() {
	info("detach with %s, reattach with %s", bold("ctrl-b d"), bold("bat claude"))
}

func withDefaultModel(ctx context.Context, c *client.Client, claudeArgs []string) []string {
	for _, a := range claudeArgs {
		if a == "--model" || strings.HasPrefix(a, "--model=") {
			return claudeArgs
		}
	}
	settings, err := c.Integrations(ctx)
	if err != nil || settings.SessionModel.Model == "" {
		return claudeArgs
	}
	return append([]string{"--model", settings.SessionModel.Model}, claudeArgs...)
}

func startSession(ctx context.Context, c *client.Client, sandbox string, claudeArgs []string, cwd string) error {
	id := newSessionID()
	claudeArgs = withDefaultModel(ctx, c, claudeArgs)
	detachHint()
	return exitWith(runRemote(ctx, c, sandbox, agentproto.Exec{Cmd: inTmux(id, append([]string{"--session-id", id}, claudeArgs...)), Cwd: cwd}, true))
}

func openSession(ctx context.Context, c *client.Client, s api.ClaudeSession) error {
	sandbox := firstNonEmpty(s.SandboxName, s.SandboxID)
	detachHint()
	if !s.Running {
		ex := agentproto.Exec{Cmd: inTmux(s.ID, []string{"--resume", s.ID}), Cwd: s.Cwd}
		return exitWith(runRemote(ctx, c, sandbox, ex, true))
	}
	target := firstNonEmpty(s.Tmux, tmuxSessionName(s.ID))
	code, err := runRemote(ctx, c, sandbox, agentproto.Exec{Cmd: []string{"tmux", "attach-session", "-t", target}}, true)
	if err == nil && code != 0 {
		info("that session isn't running in tmux, so it can't be attached from here; use the dashboard or start a new one with %s", cyan("bat claude --new"))
	}
	return exitWith(code, err)
}

func sessionsCmd() *cobra.Command {
	var all bool
	var sandboxFlag string
	cmd := &cobra.Command{
		Use:               "sessions [sandbox]",
		GroupID:           "access",
		Short:             "List Claude Code sessions in a sandbox",
		Example:           "  bat sessions\n  bat sessions --all\n  bat claude --session <id>",
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: completeSandboxes,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := mustClient()
			if err != nil {
				return err
			}
			explicit := sandboxFlag
			if len(args) == 1 {
				explicit = args[0]
			}
			name, err := selectedName(explicit)
			if err != nil {
				return err
			}
			all = all || name == ""
			if !all {
				sb, err := c.GetSandbox(ctx, name)
				if err != nil {
					return err
				}
				name = sb.Name
			}
			sessions, err := listSessions(ctx, c, name, all)
			if err != nil {
				return err
			}
			return output(sessions, func() {
				if len(sessions) == 0 {
					info("no Claude sessions yet: run %s", cyan("bat claude"))
					return
				}
				header := []string{"id", "status", "title", "folder", "updated"}
				if all {
					header = append(header, "sandbox")
				}
				rows := make([][]string, len(sessions))
				for i, s := range sessions {
					title := clip(firstNonEmpty(s.Title, s.LastPrompt, s.FirstPrompt, "(no prompt)"), 50)
					rows[i] = []string{s.ID[:8], strings.TrimSpace(sessionStatus(s)), title, shortDir(s.Cwd), ago(s.UpdatedAt)}
					if all {
						rows[i] = append(rows[i], s.SandboxName)
					}
				}
				table(header, rows)
			})
		},
	}
	cmd.Flags().BoolVarP(&all, "all", "a", false, "sessions from every running sandbox")
	cmd.Flags().StringVarP(&sandboxFlag, "sandbox", "s", "", "sandbox to list instead of the selected one")
	return cmd
}
