package cli

import (
	"context"
	"errors"
	"fmt"
	"github.com/Askrike/ent/internal/claudelive"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/client"
)

const (
	sessionPickLimit   = 15
	sessionListTimeout = 30 * time.Second
	sandboxHome        = "/home/user"
)

func claudeCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "claude [sandbox] [claude options] [prompt]",
		GroupID: "access",
		Short:   "Claude Code in your selected sandbox, with Claude's own options",
		Long: "Runs Claude Code inside the sandbox you name first, or this terminal's current sandbox (set by ent new or ent use, or $ENT_SANDBOX), taking exactly the options claude takes.\n" +
			"Sessions run in tmux inside the sandbox, so they keep working when you close the terminal, detach (ctrl-b d) or lose your connection:\n" +
			"  -c, --continue        attach to the most recent session, or resume it if it ended\n" +
			"  -r, --resume [id]     pick a session, or open the one whose id starts with id\n" +
			"  --bg                  start the session without attaching to it\n" +
			"  -p, --print           run once and print the answer, without tmux\n" +
			"  --subagent-model m    the model its subagents use, such as claude-opus-5-5 under --model claude-fable-5-2\n" +
			"Everything else, subcommands included, goes to claude unchanged.",
		Example:            "  ent use mossy-oak\n  ent claude\n  ent claude \"fix the failing tests\"\n  ent claude -c\n  ent claude mossy-oak \"fix the failing tests\"\n  ent claude -r\n  ent claude mossy-oak -r 15a38328\n  ent claude --bg --model sonnet \"write the changelog\"\n  ent claude --model fable --subagent-model opus \"plan the migration\"\n  ent claude -p \"what does this repo do?\"\n  ent claude mcp list",
		DisableFlagParsing: true,
		ValidArgsFunction:  cobra.NoFileCompletions,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			req := parseClaudeArgs(args)
			if req.mode == claudeHelp {
				return claudeHelpText(cmd)
			}
			if req.mode != claudeDirect {
				if err := checkClaudeModels(req); err != nil {
					return err
				}
			}
			c, err := mustClient()
			if err != nil {
				return err
			}
			sb, rest, err := sandboxNamedFirst(ctx, c, args)
			if err != nil {
				return err
			}
			if sb.Name != "" {
				req = parseClaudeArgs(rest)
			} else {
				current, err := sandboxForClaude(ctx, c)
				named := sandboxNamedLater(ctx, c, args)
				if named != "" && named != current.Name {
					return fmt.Errorf("put the sandbox name first: ent claude %s %s", named, strings.Join(withoutArg(args, named), " "))
				}
				if err != nil {
					return err
				}
				sb = current
				if named != "" {
					req = parseClaudeArgs(slices.DeleteFunc(slices.Clone(args), func(arg string) bool { return arg == named }))
				}
			}
			if sb, err = ensureRunning(ctx, c, sb); err != nil {
				return err
			}
			switch req.mode {
			case claudeDirect:
				return exitWith(runRemote(ctx, c, sb.Name, agentproto.Exec{Cmd: append([]string{"claude"}, req.args...)}, true))
			case claudePrint:
				once := agentproto.Exec{Cmd: append([]string{"claude"}, withClaudeDefaults(ctx, c, req.args)...)}
				if subagents := defaultSubagentModel(ctx, c, req.subagents); subagents != "" {
					once.Env = map[string]string{subagentModelVariable: subagents}
				}
				return exitWith(runRemote(ctx, c, sb.Name, once, false))
			case claudeContinue, claudeResume:
				sessions, err := listSessions(ctx, c, sb.Name, false)
				if err != nil {
					return err
				}
				if req.resumeID != "" {
					s, err := findSession(sessions, req.resumeID)
					if err != nil {
						return err
					}
					return openSession(ctx, c, s, req)
				}
				active := activeSessions(sessions)
				switch {
				case len(active) == 0:
					return errors.New("no Claude sessions in " + sb.Name + " yet: start one with ent claude")
				case req.mode == claudeContinue:
					return openSession(ctx, c, active[0], req)
				}
				return chooseAndOpen(ctx, c, active, false, req)
			}
			return startSession(ctx, c, sb.Name, "", req)
		},
	}
	return cmd
}

var sandboxNameShape = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
var fullSessionID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

var flagsBeforeSandbox = map[string]bool{"-c": true, "--continue": true, "-r": true, "--resume": true, "--bg": true, "--background": true}

func sandboxNamedFirst(ctx context.Context, c *client.Client, args []string) (api.Sandbox, []string, error) {
	if len(args) == 0 || claudeSubcommands[args[0]] {
		return api.Sandbox{}, args, nil
	}
	at := 0
	if flagsBeforeSandbox[args[0]] && len(args) > 1 {
		at = 1
	}
	name := args[at]
	if lower := strings.ToLower(name); lower != name && strings.Contains(name, "-") && sandboxNameShape.MatchString(lower) {
		name = lower
	}
	if !sandboxNameShape.MatchString(name) {
		return api.Sandbox{}, args, nil
	}
	sb, err := c.GetSandbox(ctx, name)
	if err == nil && sb.Name == name {
		return sb, append(append([]string{}, args[:at]...), args[at+1:]...), nil
	}
	if at == 0 && strings.Contains(name, "-") && client.IsNotFound(err) {
		return api.Sandbox{}, nil, err
	}
	return api.Sandbox{}, args, nil
}

func sandboxNamedLater(ctx context.Context, c *client.Client, args []string) string {
	looked := 0
	for _, arg := range args[min(1, len(args)):] {
		if looked == 3 || !strings.Contains(arg, "-") || strings.HasPrefix(arg, "-") || !sandboxNameShape.MatchString(arg) {
			continue
		}
		looked++
		if sb, err := c.GetSandbox(ctx, arg); err == nil && sb.Name == arg {
			return arg
		}
	}
	return ""
}

func withoutArg(args []string, drop string) []string {
	kept := []string{}
	for _, arg := range args {
		if arg != drop {
			kept = append(kept, shownArg(arg))
		}
	}
	return kept
}

func shownArg(arg string) string {
	if arg != "" && !strings.ContainsAny(arg, " \t\n'\"$`\\;&|<>()*?[]{}!#~") {
		return arg
	}
	return shellQuote(arg)
}

func claudeHelpText(cmd *cobra.Command) error {
	fmt.Printf("%s\n\nUsage:\n  ent %s\n\nExamples:\n%s\n", wrapHelpText(cmd.Long, helpWidth()), cmd.Use, cmd.Example)
	name, err := selectedName("")
	if err != nil || name == "" {
		return nil
	}
	c, err := mustClient()
	if err != nil {
		return nil
	}
	fmt.Printf("\nClaude Code's options, from %s:\n\n", name)
	_, err = runRemote(cmd.Context(), c, name, agentproto.Exec{Cmd: []string{"claude", "--help"}}, false)
	return err
}

func listSessions(ctx context.Context, c *client.Client, sandbox string, all bool) ([]api.ClaudeSession, error) {
	ctx, cancel := context.WithTimeout(ctx, sessionListTimeout)
	defer cancel()
	if all {
		return c.ListAllSessions(ctx)
	}
	return c.ListSessions(ctx, sandbox)
}

func activeSessions(sessions []api.ClaudeSession) []api.ClaudeSession {
	active := []api.ClaudeSession{}
	for _, s := range sessions {
		if !s.Archived {
			active = append(active, s)
		}
	}
	return active
}

func archivedSessions(sessions []api.ClaudeSession) []api.ClaudeSession {
	archived := []api.ClaudeSession{}
	for _, s := range sessions {
		if s.Archived {
			archived = append(archived, s)
		}
	}
	return archived
}

func chooseAndOpen(ctx context.Context, c *client.Client, sessions []api.ClaudeSession, all bool, req claudeRequest) error {
	if len(sessions) > sessionPickLimit {
		sessions = sessions[:sessionPickLimit]
	}
	items := make([]string, len(sessions))
	cols, _ := pickerSize()
	for i, s := range sessions {
		items[i] = sessionLabel(s, all, cols)
	}
	i, err := pick("Claude sessions", items, 0)
	if errors.Is(err, errPickCancelled) {
		return nil
	}
	if err != nil {
		return err
	}
	return openSession(ctx, c, sessions[i], req)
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
		return api.ClaudeSession{}, &noSessionMatch{prefix: prefix}
	case 1:
		return match[0], nil
	}
	return api.ClaudeSession{}, fmt.Errorf("%q matches %d sessions, give more of the id", prefix, len(match))
}

type noSessionMatch struct {
	prefix string
}

func (e *noSessionMatch) Error() string {
	return fmt.Sprintf("no session starts with %q: run ent sessions --list", e.prefix)
}

func findSessionAnywhere(ctx context.Context, c *client.Client, sessions []api.ClaudeSession, prefix string) (api.ClaudeSession, error) {
	s, err := findSession(sessions, prefix)
	var missing *noSessionMatch
	if !errors.As(err, &missing) {
		return s, err
	}
	everywhere, listErr := listSessions(ctx, c, "", true)
	if listErr != nil {
		return s, err
	}
	return s, sessionInAnotherSandbox(everywhere, prefix, err)
}

func sessionInAnotherSandbox(everywhere []api.ClaudeSession, prefix string, missing error) error {
	other, err := findSession(everywhere, prefix)
	if err != nil || other.SandboxName == "" {
		return missing
	}
	return fmt.Errorf("session %s is in %s, not in this sandbox: add --sandbox %s", other.ID[:8], other.SandboxName, other.SandboxName)
}

func sessionLabel(s api.ClaudeSession, withSandbox bool, cols int) string {
	title := firstNonEmpty(s.Title, s.LastPrompt, s.FirstPrompt, "(no prompt)")
	dirWidth := 20
	if cols < 90 {
		dirWidth = 10
	}
	dir := clip(shortDir(s.Cwd), dirWidth)
	updated := ago(s.UpdatedAt)
	rest := 3 + 10 + 1 + dirWidth + 1 + 9
	if withSandbox {
		rest += 2 + displayWidth(s.SandboxName)
	}
	titleWidth := min(max(cols-rest, 16), 44)
	label := padRight(sessionStatus(s), 9) + " " + padRight(clip(title, titleWidth), titleWidth) + " " + padRight(dir, dirWidth) + " " + updated
	if withSandbox {
		label += "  " + s.SandboxName
	}
	return label
}

func padRight(s string, width int) string {
	return s + strings.Repeat(" ", max(width-displayWidth(s), 0))
}

func sessionStatus(s api.ClaudeSession) string {
	switch {
	case s.Waiting:
		return "◐ waiting"
	case s.Working:
		return "● working"
	case s.Archived:
		return "archived"
	}
	return ""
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

func tmuxSessionName(id string) string {
	return "ent-" + id[:8]
}

func inTmux(id string, argv []string, subagents string, background bool) []string {
	quoted := make([]string, len(argv))
	for i, a := range argv {
		quoted[i] = shellQuote(a)
	}
	name := tmuxSessionName(id)
	command := "bash -l -c " + shellQuote(claudelive.InForeground(subagentEnv(subagents)+withChannelFlag(quoted)))
	start := []string{"tmux", "new-session", "-A", "-s", name, command}
	if background {
		start = []string{"tmux", "new-session", "-d", "-s", name, "-x", "160", "-y", "48", command}
	}
	return append(append(start, ";", "set-option", "-t", name, "status", "off"), tmuxServerOptions...)
}

var tmuxServerOptions = []string{";", "set-option", "-s", "escape-time", "10", ";", "set-option", "-s", "focus-events", "on"}

const channelFlag = "$(ent-agent channel-flag 2>/dev/null)"

func withChannelFlag(quoted []string) string {
	if len(quoted) == 0 || quoted[0] != shellQuote("claude") {
		return strings.Join(quoted, " ")
	}
	for i, a := range quoted {
		if a == shellQuote("--") {
			return strings.Join(append(append(append([]string{}, quoted[:i]...), channelFlag), quoted[i:]...), " ")
		}
	}
	return strings.Join(quoted, " ") + " " + channelFlag
}

func attachScript(target string) string {
	quoted := shellQuote(target)
	return "for attempt in $(seq 1 100); do tmux has-session -t " + quoted + " 2>/dev/null && break; sleep 0.1; done\n" +
		"tmux set-option -t " + quoted + " status off >/dev/null 2>&1\n" +
		"exec tmux attach-session -t " + quoted
}

func detachHint(sandbox, id string) {
	info("close this terminal whenever you like, Claude keeps working; %s brings you back", bold(backInCommand(sandbox, id)))
}

func sandboxIDLater(ctx context.Context, c *client.Client, sandbox string) func() string {
	found := make(chan string, 1)
	go func() {
		sb, _ := c.GetSandbox(ctx, sandbox)
		found <- sb.ID
	}()
	var id string
	var once sync.Once
	return func() string {
		once.Do(func() { id = <-found })
		return id
	}
}

func currentSandboxName(ctx context.Context, c *client.Client, name, id string) string {
	if id == "" || id == name {
		return name
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	sb, err := c.GetSandbox(ctx, id)
	if err != nil || sb.Name == "" {
		return name
	}
	return sb.Name
}

func backInCommand(sandbox, id string) string {
	return "ent claude " + sandbox + " -r " + id[:8]
}

const subagentModelVariable = "CLAUDE_CODE_SUBAGENT_MODEL"

func subagentEnv(model string) string {
	if model == "" {
		return ""
	}
	return subagentModelVariable + "=" + shellQuote(model) + " "
}

func defaultSubagentModel(ctx context.Context, c *client.Client, chosen string) string {
	if chosen != "" {
		return chosen
	}
	if settings, err := c.Integrations(ctx); err == nil && settings.SessionModel.SubagentModel != nil {
		return *settings.SessionModel.SubagentModel
	}
	return ""
}

func withClaudeDefaults(ctx context.Context, c *client.Client, args []string) []string {
	if !hasClaudeFlag(args, "--model") {
		if settings, err := c.Integrations(ctx); err == nil && settings.SessionModel.Model != "" {
			args = append([]string{"--model", settings.SessionModel.Model}, args...)
		}
	}
	if !hasClaudeFlag(args, "--permission-mode", "--dangerously-skip-permissions") {
		args = append([]string{"--permission-mode", "auto"}, args...)
	}
	return args
}

func runInTmux(ctx context.Context, c *client.Client, sandbox, id, cwd string, args []string, subagents string, background bool) error {
	argv := append([]string{"claude"}, withClaudeDefaults(ctx, c, args)...)
	if subagents != "" {
		c.SetSessionSubagentModel(ctx, sandbox, id, subagents)
	}
	ex := agentproto.Exec{Cmd: inTmux(id, argv, subagents, background), Cwd: cwd}
	if !background {
		detachHint(sandbox, id)
		terminal := newTerminalID()
		ex.Env = terminalEnv(terminal)
		sandboxID := sandboxIDLater(ctx, c, sandbox)
		stopWatching := watchLogins(ctx, c, sandbox, terminal)
		followed, stopFollowing := followSession(ctx, c, sandbox, id)
		code, err := runReattaching(ctx, c, sandbox, ex, agentproto.Exec{Shell: attachScript(tmuxSessionName(id)), Env: terminalEnv(terminal)})
		if errors.Is(err, errLeftWhileDown) {
			info("back in with %s", bold(backInCommand(sandbox, followed.ID())))
			return err
		}
		stopFollowing()
		stopWatching()
		target := tmuxSessionName(id)
		id = followed.ID()
		sandbox = currentSandboxName(context.WithoutCancel(ctx), c, sandbox, sandboxID())
		c.MarkSessionRead(context.WithoutCancel(ctx), sandbox, id)
		if err != nil && sandboxStopped(context.WithoutCancel(ctx), c, sandbox) {
			leaveRemoteScreen()
			stoppedHint(context.WithoutCancel(ctx), c, sandbox, id, target, followed.Unprompted())
			return exitError(1)
		}
		if err == nil {
			afterClaudeHint(context.WithoutCancel(ctx), c, sandbox, id, target)
		}
		return exitWith(code, err)
	}
	code, err := runRemote(ctx, c, sandbox, ex, false)
	if err == nil && code == 0 {
		output(backgroundSession{ID: id, Sandbox: sandbox, Running: true}, func() {
			success("session %s is running in %s", bold(id[:8]), bold(sandbox))
			fmt.Printf("\n  %s  %s\n", cyan(backInCommand(sandbox, id)), dim("attach to it"))
		})
	}
	return exitWith(code, err)
}

type backgroundSession struct {
	ID      string `json:"id"`
	Sandbox string `json:"sandbox"`
	Running bool   `json:"running"`
}

func startSession(ctx context.Context, c *client.Client, sandbox, cwd string, req claudeRequest) error {
	id := firstNonEmpty(req.sessionID, client.NewSessionID())
	c.RecordSpawningSession(ctx, sandbox, id)
	return runInTmux(ctx, c, sandbox, id, cwd, append([]string{"--session-id", id}, req.args...), defaultSubagentModel(ctx, c, req.subagents), req.background)
}

func openSession(ctx context.Context, c *client.Client, s api.ClaudeSession, req claudeRequest) error {
	sandbox := firstNonEmpty(s.SandboxName, s.SandboxID)
	if req.fork {
		req.args = append([]string{"--resume", s.ID, "--fork-session"}, req.args...)
		return startSession(ctx, c, sandbox, s.Cwd, req)
	}
	if s.Archived {
		if err := c.RestoreSession(ctx, sandbox, s.ID); err != nil {
			return err
		}
	}
	if s.Engine == "acp" && s.Running {
		if err := c.ContinueInTerminal(ctx, sandbox, s.ID); err != nil {
			return err
		}
		s.Running = false
	}
	if !s.Running && len(req.args) > 0 {
		return runInTmux(ctx, c, sandbox, s.ID, s.Cwd, append([]string{"--resume", s.ID}, req.args...), firstNonEmpty(req.subagents, s.SubagentModel), req.background)
	}
	if !s.Running {
		if err := c.ResumeSession(ctx, sandbox, s.ID); err != nil && !client.IsConflict(err) {
			return err
		}
		s.Tmux = ""
		if req.background {
			return output(backgroundSession{ID: s.ID, Sandbox: sandbox, Running: true}, func() {
				success("session %s is running in %s again", bold(s.ID[:8]), bold(sandbox))
			})
		}
	} else if req.background {
		return output(backgroundSession{ID: s.ID, Sandbox: sandbox, Running: true}, func() {
			success("session %s is already running in %s", bold(s.ID[:8]), bold(sandbox))
		})
	} else if len(req.args) > 0 {
		info("that session is already running, so you're attached as it is; %s was not passed on", strings.Join(req.args, " "))
	}
	detachHint(sandbox, s.ID)
	target := firstNonEmpty(s.Tmux, tmuxSessionName(s.ID))
	c.MarkSessionRead(ctx, sandbox, s.ID)
	terminal := newTerminalID()
	attach := agentproto.Exec{Shell: attachScript(target), Env: terminalEnv(terminal)}
	stopWatching := watchLogins(ctx, c, sandbox, terminal)
	followed, stopFollowing := followSession(ctx, c, sandbox, s.ID)
	code, err := runReattaching(ctx, c, sandbox, attach, attach)
	if errors.Is(err, errLeftWhileDown) {
		info("back in with %s", bold(backInCommand(sandbox, followed.ID())))
		return err
	}
	stopFollowing()
	stopWatching()
	s.ID = followed.ID()
	sandbox = currentSandboxName(context.WithoutCancel(ctx), c, sandbox, s.SandboxID)
	c.MarkSessionRead(context.WithoutCancel(ctx), sandbox, s.ID)
	if err != nil && sandboxStopped(context.WithoutCancel(ctx), c, sandbox) {
		leaveRemoteScreen()
		stoppedHint(context.WithoutCancel(ctx), c, sandbox, s.ID, target, followed.Unprompted())
		return exitError(1)
	}
	if err == nil && code != 0 && !sandboxStopped(context.WithoutCancel(ctx), c, sandbox) {
		info("that session isn't running in tmux, so it can't be attached from here; open it in the dashboard instead")
	} else if err == nil {
		afterClaudeHint(context.WithoutCancel(ctx), c, sandbox, s.ID, target)
	}
	return exitWith(code, err)
}

func sessionsCmd() *cobra.Command {
	var all, listOnly, archived bool
	var sandboxFlag string
	cmd := &cobra.Command{
		Use:        "sessions [session-id]",
		Aliases:    []string{"session"},
		SuggestFor: []string{"attach", "resume"},
		GroupID:    "access",
		Short:      "Pick a Claude Code session to open, or archive and delete them",
		Long: "Lists the Claude Code sessions in your selected sandbox, including the ones started from the dashboard.\n" +
			"In a terminal you pick one with the arrow keys and land in it: ent attaches to Claude if it is still running and resumes it in tmux if not.\n" +
			"Archiving stops a session's Claude, cancels the messages still waiting for it and hides it from the list; opening it again restores it. --archived lists the archived ones.\n" +
			"Give the start of a session id to open it directly. --list prints a table instead of picking one, and piped output is JSON.",
		Example: "  ent sessions\n  ent sessions --all\n  ent sessions 3f9a\n  ent sessions --list\n  ent sessions archive 3f9a\n  ent sessions read 3f9a\n  ent sessions --archived\n  ent sessions rm 3f9a",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := mustClient()
			if err != nil {
				return err
			}
			if len(args) == 1 && (args[0] == "ls" || args[0] == "list") {
				args, listOnly = nil, true
			}
			sessions, err := sessionsIn(ctx, c, sandboxFlag, all)
			if err != nil {
				return err
			}
			if len(args) == 1 {
				s, err := findSession(sessions, args[0])
				if !all {
					s, err = findSessionAnywhere(ctx, c, sessions, args[0])
				}
				if err != nil {
					return err
				}
				return openSession(ctx, c, s, claudeRequest{})
			}
			empty := "no Claude sessions yet: start one with " + cyan("ent claude")
			if archived {
				sessions = archivedSessions(sessions)
				empty = "no archived sessions"
			} else {
				sessions = activeSessions(sessions)
			}
			interactive := isTTY(os.Stdin) && isTTY(os.Stdout) && !wantJSON()
			if interactive && !listOnly {
				if len(sessions) == 0 {
					info("%s", empty)
					return nil
				}
				return chooseAndOpen(ctx, c, sessions, all, claudeRequest{})
			}
			return output(sessions, func() {
				if len(sessions) == 0 {
					info("%s", empty)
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
				table(withoutEmptyColumns(header, rows, "status"))
			})
		},
	}
	f := cmd.Flags()
	f.BoolVarP(&all, "all", "a", false, "sessions from every running sandbox")
	f.BoolVarP(&listOnly, "list", "l", false, "print the sessions instead of picking one")
	f.BoolVar(&archived, "archived", false, "list archived sessions instead")
	f.StringVarP(&sandboxFlag, "sandbox", "s", "", "sandbox to use instead of the selected one")
	cmd.RegisterFlagCompletionFunc("sandbox", completeSandboxFlag)
	cmd.AddCommand(
		sessionActionCmd("archive <session-id>...", nil, "Stop sessions and hide them from the list", "archived %s", (*client.Client).ArchiveSession),
		sessionActionCmd("restore <session-id>...", []string{"unarchive"}, "Bring archived sessions back into the list", "restored %s", (*client.Client).RestoreSession),
		sessionActionCmd("rm <session-id>...", []string{"delete"}, "Stop sessions and delete their transcripts for good", "deleted %s", (*client.Client).DeleteSession),
		sessionActionCmd("stop <session-id>...", nil, "Stop sessions' Claude; a later message resumes them", "stopped %s", (*client.Client).StopSession),
		sessionActionCmd("read <session-id>...", []string{"mark-read"}, "Mark sessions read in the dashboard", "marked %s read", (*client.Client).MarkSessionRead),
		sessionActionCmd("interrupt <session-id>...", nil, "Interrupt the turn Claude is working on, like pressing Esc", "interrupted %s", (*client.Client).InterruptSession),
		sessionActionCmd("acp <session-id>...", nil, "Continue sessions with the experimental ACP engine", "%s continues with ACP", (*client.Client).ContinueWithACP),
		sessionActionCmd("terminal <session-id>...", nil, "Continue ACP sessions as Claude Code you can attach to", "%s continues in the terminal", (*client.Client).ContinueInTerminal),
		sessionStartCmd(),
		sessionSendCmd(),
	)
	return cmd
}

func sessionsIn(ctx context.Context, c *client.Client, sandboxFlag string, all bool) ([]api.ClaudeSession, error) {
	name := ""
	if !all {
		sb, err := resolveSandbox(ctx, c, sandboxFlag)
		if err != nil {
			return nil, withSandboxHint(err, "pass --sandbox")
		}
		name = sb.Name
	}
	return listSessions(ctx, c, name, all)
}

func sessionToMessage(ctx context.Context, c *client.Client, sandboxFlag, prefix string) (api.ClaudeSession, error) {
	sb, err := resolveSandbox(ctx, c, sandboxFlag)
	if err != nil {
		return api.ClaudeSession{}, withSandboxHint(err, "pass --sandbox")
	}
	if sb.State != api.SandboxRunning {
		if fullSessionID.MatchString(prefix) {
			return api.ClaudeSession{ID: prefix, SandboxID: sb.ID, SandboxName: sb.Name}, nil
		}
		return api.ClaudeSession{}, fmt.Errorf("%s is %s, so its sessions can't be listed: give the whole session id, or start it with ent start %s", sb.Name, sb.State, sb.Name)
	}
	sessions, err := listSessions(ctx, c, sb.Name, false)
	if err != nil {
		return api.ClaudeSession{}, err
	}
	return findSessionAnywhere(ctx, c, sessions, prefix)
}

func sessionActionCmd(use string, aliases []string, short, done string, act func(*client.Client, context.Context, string, string) error) *cobra.Command {
	var sandboxFlag string
	var yes bool
	deleting := strings.HasPrefix(use, "rm ")
	interrupting := strings.HasPrefix(use, "interrupt ")
	cmd := &cobra.Command{
		Use:     use,
		Aliases: aliases,
		Short:   short,
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := mustClient()
			if err != nil {
				return err
			}
			sessions, err := sessionsIn(ctx, c, sandboxFlag, false)
			if errors.Is(err, errNoSandboxSelected) {
				sessions, err = sessionsIn(ctx, c, "", true)
			}
			if err != nil {
				return err
			}
			targets := make([]api.ClaudeSession, len(args))
			for i, prefix := range args {
				if targets[i], err = findSessionAnywhere(ctx, c, sessions, prefix); err != nil {
					return err
				}
			}
			if err := confirm(!deleting || yes, deleteSessionsQuestion(targets)); err != nil {
				return err
			}
			var ids []string
			for _, s := range targets {
				if interrupting && !s.Working && !s.Waiting && !s.Starting {
					if !wantJSON() {
						info("%s was not working on a turn, so there was nothing to interrupt", bold(s.ID[:8]))
					}
					continue
				}
				if err := act(c, ctx, firstNonEmpty(s.SandboxName, s.SandboxID), s.ID); err != nil {
					return err
				}
				ids = append(ids, s.ID)
				if !wantJSON() {
					success(done, bold(s.ID[:8]))
				}
			}
			if wantJSON() {
				return output(ids, func() {})
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&sandboxFlag, "sandbox", "s", "", "sandbox to use instead of the selected one")
	cmd.RegisterFlagCompletionFunc("sandbox", completeSandboxFlag)
	if deleting {
		cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation")
	}
	return cmd
}

func deleteSessionsQuestion(targets []api.ClaudeSession) string {
	names := make([]string, len(targets))
	for i, s := range targets {
		names[i] = fmt.Sprintf("%q (%s in %s)", clipLine(firstNonEmpty(s.Title, s.LastPrompt, s.FirstPrompt, "no prompt"), 40), s.ID[:min(8, len(s.ID))], firstNonEmpty(s.SandboxName, s.SandboxID))
	}
	if len(targets) == 1 {
		return "Delete " + names[0] + " and its transcript? This can't be undone."
	}
	return fmt.Sprintf("Delete %d sessions and their transcripts: %s? This can't be undone.", len(targets), strings.Join(names, ", "))
}

func sandboxForClaude(ctx context.Context, c *client.Client) (api.Sandbox, error) {
	if name, err := selectedName(""); err != nil || name != "" {
		return resolveSandbox(ctx, c, "")
	}
	list, err := c.ListSandboxes(ctx)
	if err != nil || len(list) > 0 {
		return resolveSandbox(ctx, c, "")
	}
	info("you have no sandbox yet, so ent is starting one for you…")
	sb, err := createFirstSandbox(ctx, c)
	if err != nil {
		return sb, err
	}
	setCurrentSandbox(sb.Name)
	sb, err = c.WaitForState(ctx, sb.ID, api.SandboxRunning, nil)
	if err == nil {
		success("%s is running", bold(sb.Name))
	}
	return sb, err
}

func afterClaudeHint(ctx context.Context, c *client.Client, sandbox, id, target string) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	link := c.URL + "/sandboxes/" + sandbox + "/sessions/" + id
	switch sb, err := c.GetSandbox(ctx, sandbox); {
	case client.IsNotFound(err), err == nil && sb.State == api.SandboxDeleting:
		info("%s was deleted, and its Claude sessions with it", bold(sandbox))
		return
	case err == nil && sb.State != api.SandboxRunning:
		info("%s was stopped, so Claude stopped too. %s starts it and picks the session up again", bold(sandbox), bold(backInCommand(sandbox, id)))
		return
	}
	code, err := runRemote(ctx, c, sandbox, agentproto.Exec{Shell: "tmux has-session -t " + shellQuote(target) + " 2>/dev/null"}, false)
	switch {
	case err != nil:
		info("back in with %s; your sessions are also at %s", bold(backInCommand(sandbox, id)), cyan(c.URL+"/sessions"))
	case code == 0:
		info("Claude keeps working in %s. Back in with %s, or watch it at %s", bold(sandbox), bold(backInCommand(sandbox, id)), cyan(link))
	case sessionArchived(ctx, c, sandbox, id):
		info("session archived, so Claude stopped. Bring it back with %s", bold(backInCommand(sandbox, id)))
	default:
		info("session ended. Pick it up again with %s, or read it at %s", bold(backInCommand(sandbox, id)), cyan(link))
	}
}

func sandboxStopped(ctx context.Context, c *client.Client, sandbox string) bool {
	sb, err := c.GetSandbox(ctx, sandbox)
	return client.IsNotFound(err) || err == nil && sb.State != api.SandboxRunning
}

func sessionArchived(ctx context.Context, c *client.Client, sandbox, id string) bool {
	sessions, err := c.ListSessions(ctx, sandbox)
	if err != nil {
		return false
	}
	for _, s := range sessions {
		if s.ID == id {
			return s.Archived
		}
	}
	return false
}

const remoteScreenReset = "\x1b[?1049l\x1b[?25h\x1b[?1000l\x1b[?1002l\x1b[?1006l\x1b[?2004l\x1b[0m\r\n"

func leaveRemoteScreen() {
	if isTTY(os.Stdout) {
		os.Stdout.WriteString(remoteScreenReset)
	}
}

func stoppedHint(ctx context.Context, c *client.Client, sandbox, id, target string, unprompted bool) {
	if sb, err := c.GetSandbox(ctx, sandbox); unprompted && err == nil && sb.State != api.SandboxDeleting {
		info("%s was stopped before this session had a message, so there is nothing to pick up; %s starts it with a new one", bold(sandbox), bold("ent claude "+sandbox))
		return
	}
	afterClaudeHint(ctx, c, sandbox, id, target)
}
