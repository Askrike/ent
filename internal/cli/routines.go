package cli

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/client"
)

func sessionStartCmd() *cobra.Command {
	var sandboxFlag, cwd, model, subagentModel, engine string
	var wait bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "start <prompt>",
		Short: "Start a Claude session with a prompt, without attaching",
		Long: "Starts Claude Code in tmux in the sandbox, the same live session you get from ent claude or the dashboard.\n" +
			"With --wait it prints Claude's answer to the first turn.",
		Example: "  ent sessions start 'run the tests and fix what fails'\n  ent sessions start --wait --cwd app 'summarize the open TODOs'",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkModel("--model", model); err != nil {
				return err
			}
			if err := checkModel("--subagent-model", subagentModel); err != nil {
				return err
			}
			if engine != "" && engine != "terminal" && engine != "acp" {
				return fmt.Errorf("--engine must be terminal or acp")
			}
			ctx := cmd.Context()
			c, err := mustClient()
			if err != nil {
				return err
			}
			sb, err := resolveSandbox(ctx, c, sandboxFlag)
			if err != nil {
				return withSandboxHint(err, "pass --sandbox")
			}
			s, err := c.StartSession(ctx, sb.Name, api.NewSession{Prompt: strings.Join(args, " "), Cwd: cwd, Model: model, SubagentModel: subagentModel, Engine: engine, Wait: wait, TimeoutSeconds: int(timeout.Seconds())})
			if err != nil {
				if wait {
					stoppedWaiting(ctx, "the session keeps going without you (ent sessions -s "+sb.Name+" lists it)")
				}
				return err
			}
			if err := output(s, func() {
				if wait && s.LastMessage != "" {
					fmt.Println(s.LastMessage)
					if isTTY(os.Stderr) {
						info("session %s in %s: ent sessions send %s MESSAGE continues it, ent sessions %s opens it", bold(s.ID[:8]), bold(sb.Name), s.ID[:8], s.ID[:8])
					}
					return
				}
				success("started session %s in %s; open it with %s", bold(s.ID[:8]), bold(sb.Name), cyan("ent sessions "+s.ID[:8]))
			}); err != nil {
				return err
			}
			if wait && s.LastMessage == "" {
				return noReplyInTime(s.ID)
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVarP(&sandboxFlag, "sandbox", "s", "", "sandbox to use instead of the selected one")
	f.StringVar(&cwd, "cwd", "", "folder to start in, relative to /home/user")
	f.StringVar(&model, "model", "", "model, such as claude-fable-5-2, claude-opus-5-5 or an alias like sonnet")
	f.StringVar(&subagentModel, "subagent-model", "", "model the session's subagents use, such as claude-opus-5-5")
	f.BoolVarP(&wait, "wait", "w", false, "wait for Claude's answer and print it")
	f.DurationVar(&timeout, "timeout", 30*time.Minute, "how long --wait waits")
	f.StringVar(&engine, "engine", "", "terminal (default) runs Claude Code in tmux; acp runs it over the Agent Client Protocol (experimental)")
	cmd.RegisterFlagCompletionFunc("sandbox", completeSandboxFlag)
	return cmd
}

func sessionSendCmd() *cobra.Command {
	var sandboxFlag, at string
	var wait, interrupt bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "send <session-id> <message>",
		Short: "Send a message to a session, now or later",
		Long: "The message is delivered when Claude finishes its turn, together with everything else people queued for the session, as one turn, starting the sandbox and resuming the session if needed.\n" +
			"--interrupt stops the current turn and sends everything queued at once. --at sends it later instead (16:00, tomorrow 9:00, in 2h or ISO 8601) as a one-shot routine.",
		Example: "  ent sessions send 3f9a 'also update the changelog'\n  ent sessions send 3f9a --at 16:00 'check whether CI is green and merge if it is'\n  ent sessions send 3f9a --wait 'what is left to do?'",
		Args:    cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := mustClient()
			if err != nil {
				return err
			}
			s, err := sessionToMessage(ctx, c, sandboxFlag, args[0])
			if err != nil {
				return err
			}
			req := api.SendMessage{Text: strings.Join(args[1:], " "), At: at, Wait: wait, TimeoutSeconds: int(timeout.Seconds())}
			if interrupt {
				req.Mode = api.DeliverInterrupt
			}
			res, err := c.SendMessage(ctx, firstNonEmpty(s.SandboxName, s.SandboxID), s.ID, req)
			if err != nil {
				if wait {
					stoppedWaiting(ctx, "Claude still answers your message (ent sessions "+s.ID[:8]+" opens the session)")
				}
				return err
			}
			if err := output(res, func() {
				switch {
				case res.Routine != nil:
					when := ""
					if res.Routine.NextFireAt != nil {
						when = inRoutineZone(*res.Routine.NextFireAt, res.Routine.Timezone).Format("Mon 2 Jan 15:04 MST")
					}
					success("scheduled for %s as routine %s; cancel it with %s", bold(when), bold(res.Routine.Name), cyan("ent routine rm "+res.Routine.Name))
				case res.Message != nil && res.Message.Reply != "":
					fmt.Println(res.Message.Reply)
				case res.Message != nil:
					success("%s", sentMessageStatus(res.Message.Status, s))
				}
			}); err != nil {
				return err
			}
			if wait && res.Message != nil && res.Message.Reply == "" && stillOpen(res.Message.Status) {
				return noReplyInTime(s.ID)
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVarP(&sandboxFlag, "sandbox", "s", "", "sandbox to use instead of the selected one")
	f.StringVar(&at, "at", "", "send later: 16:00, tomorrow 9:00, in 2h or ISO 8601")
	f.BoolVarP(&wait, "wait", "w", false, "wait for Claude's reply and print it")
	f.BoolVar(&interrupt, "interrupt", false, "stop the current turn and send everything queued now")
	f.DurationVar(&timeout, "timeout", 30*time.Minute, "how long --wait waits")
	cmd.RegisterFlagCompletionFunc("sandbox", completeSandboxFlag)
	return cmd
}

func routineCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "routine",
		Aliases: []string{"routines"},
		GroupID: "access",
		Short:   "Run Claude on a schedule, once, or on a webhook or GitHub push",
		Long: "A routine runs a prompt when one of its triggers fires: a cron schedule, a fixed interval, a one-time time, a webhook POST, " +
			"or a push, pull request or tag in a GitHub repository the GitHub App can reach.\n" +
			"Each run either starts a new Claude session (in a sandbox, a fresh fork of one, or a fresh sandbox from a template) or messages an existing session.\n" +
			"Runs are unattended: Claude decides on its own and explains, unless --consult is set.",
		Example: "  ent routine create nightly --cron '0 3 * * *' --sandbox web --prompt 'run the e2e suite and fix what broke'\n" +
			"  ent routine create qa --webhook --template web-stack --prompt 'test {{sha}} in the browser'\n" +
			"  ent routine create ci --github acme/web --on push,pull_request --branch main --sandbox ci --prompt 'run the tests at {{sha}}'\n" +
			"  ent routine edit nightly --tries 3 --retry-after 1h\n" +
			"  ent routine run nightly\n  ent routine runs nightly",
	}
	cmd.AddCommand(routineListCmd(), routineCreateCmd(), routineEditCmd(), routineShowCmd(), routineRunCmd(), routineRunsCmd(),
		routineStatusCmd("pause", "Stop a routine from firing until you resume it", api.RoutinePaused),
		routineStatusCmd("resume", "Let a paused routine fire again, or add a suggested one", api.RoutineActive),
		routineRemoveCmd())
	return cmd
}

func routineWhen(r api.Routine) string {
	if r.NextFireAt != nil && r.Status == api.RoutineActive && !onlyOnce(r) {
		layout := "Mon 15:04"
		if time.Until(*r.NextFireAt) > 6*24*time.Hour {
			layout = "Mon 2 Jan 15:04"
		}
		return r.Describe + dim(" · next "+inRoutineZone(*r.NextFireAt, r.Timezone).Format(layout))
	}
	return r.Describe
}

func onlyOnce(r api.Routine) bool {
	for _, t := range r.Triggers {
		if t.Kind != api.TriggerOnce {
			return false
		}
	}
	return len(r.Triggers) > 0
}

func inRoutineZone(t time.Time, zone string) time.Time {
	if loc, err := time.LoadLocation(zone); zone != "" && err == nil {
		return t.In(loc)
	}
	return t.Local()
}

func routineListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "ls",
		Aliases: []string{"list"},
		Short:   "List your routines",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			list, err := c.ListRoutines(cmd.Context())
			if err != nil {
				return err
			}
			return output(list, func() {
				if len(list) == 0 {
					info("no routines yet: create one with %s", cyan("ent routine create"))
					return
				}
				rows := make([][]string, 0, len(list))
				for _, r := range list {
					last := ""
					if r.LastRun != nil {
						last = runColor(r.LastRun.Status) + " " + ago(r.LastRun.CreatedAt)
					}
					rows = append(rows, []string{bold(r.Name), r.Title, string(r.Status), routineWhen(r), strings.TrimPrefix(r.Target, "→ "), last})
				}
				table(withoutEmptyColumns([]string{"NAME", "TITLE", "STATUS", "WHEN", "WHERE", "LAST RUN"}, rows, "TITLE"))
			})
		},
	}
}

func runColor(status api.RunStatus) string {
	switch status {
	case api.RunSucceeded:
		return green(string(status))
	case api.RunFailed, api.RunExpired:
		return red(string(status))
	case api.RunSkipped, api.RunMissed, api.RunCancelled:
		return dim(string(status))
	}
	return yellow(string(status))
}

const signatureHeader = "X-Hub-Signature-256"

func routineCreateCmd() *cobra.Command {
	var in struct {
		prompt, title, cron, every, at, sandbox, fork, template, cleanup, session, cwd, model, subagentModel, tz, overlap, timeout, retryAfter, webhookSecret string
		github, branch                                                                                                                                        string
		on                                                                                                                                                    []string
		webhook, consult                                                                                                                                      bool
		maxPerDay, pauseAfter, tries                                                                                                                          int
	}
	cmd := &cobra.Command{
		Use:   "create [name]",
		Short: "Create a routine",
		Long: "Give when (--cron, --every, --at, --webhook and/or --github; none means it runs only by hand) and where:\n" +
			"--sandbox starts a new session in that sandbox, --fork in a fresh fork of it, --template in a fresh sandbox from a template,\n" +
			"and --session (with --sandbox) messages an existing session instead.\n" +
			"Times use your time zone (set in the dashboard's Settings) unless --timezone is given. A webhook URL is printed only once.",
		Example: "  ent routine create standup --cron '0 9 * * 1-5' --sandbox web --prompt 'summarize yesterday’s commits'\n" +
			"  ent routine create reminder --at 'tomorrow 9:00' --sandbox web --session 3f9a --prompt 'check the deploy'",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := mustClient()
			if err != nil {
				return err
			}
			req := api.RoutineInput{Prompt: &in.prompt, Consult: &in.consult}
			if len(args) == 1 {
				req.Name = &args[0]
			}
			if in.title != "" {
				req.Title = &in.title
			}
			if in.tz != "" {
				req.Timezone = &in.tz
			}
			switch {
			case in.session != "":
				s, err := sessionToMessage(ctx, c, in.sandbox, in.session)
				if err != nil {
					return err
				}
				req.Action = api.ActionMessage
				req.Session = &api.SessionRef{SandboxName: firstNonEmpty(s.SandboxName, s.SandboxID), ClaudeID: s.ID}
			case in.fork != "":
				req.Action, req.Place = api.ActionStart, &api.Place{Kind: "fork", Sandbox: in.fork, Cleanup: in.cleanup}
			case in.template != "":
				req.Action, req.Place = api.ActionStart, &api.Place{Kind: "template", Template: in.template, Cleanup: in.cleanup}
			default:
				sb, err := resolveSandbox(ctx, c, in.sandbox)
				if err != nil {
					return withSandboxHint(err, "pass --sandbox, --fork or --template")
				}
				req.Action, req.Place = api.ActionStart, &api.Place{Kind: "sandbox", Sandbox: sb.Name}
			}
			if err := checkModel("--model", in.model); err != nil {
				return err
			}
			if err := checkModel("--subagent-model", in.subagentModel); err != nil {
				return err
			}
			if in.cwd != "" || in.model != "" || in.subagentModel != "" {
				req.SessionOpts = &api.SessionOpts{Cwd: in.cwd, Model: in.model, SubagentModel: in.subagentModel}
			}
			if in.overlap != "" || in.maxPerDay != 0 || in.timeout != "" || in.pauseAfter != 0 || in.tries != 0 || in.retryAfter != "" {
				req.Policy = &api.Policy{Overlap: in.overlap, MaxRunsPerDay: in.maxPerDay, Timeout: in.timeout, PauseAfter: in.pauseAfter, Tries: in.tries, RetryAfter: in.retryAfter}
			}
			req.Triggers = scheduleInputs(in.cron, in.every, in.at)
			if in.webhook || in.webhookSecret != "" {
				hook := api.RoutineTriggerInput{Kind: api.TriggerWebhook}
				if in.webhookSecret != "" {
					hook.Secret = &in.webhookSecret
				}
				req.Triggers = append(req.Triggers, hook)
			}
			if in.github != "" {
				req.Triggers = append(req.Triggers, api.RoutineTriggerInput{Kind: api.TriggerGitHub, Repo: in.github, Events: in.on, Branch: in.branch})
			} else if len(in.on) > 0 || in.branch != "" {
				return fmt.Errorf("--on and --branch go with --github <owner/repo>")
			}
			r, err := c.CreateRoutine(ctx, req)
			if err != nil {
				return err
			}
			return output(r, func() {
				success("created routine %s: %s %s", bold(r.Name), routineWhen(r), r.Target)
				for _, t := range r.Triggers {
					if t.URL != "" {
						fmt.Println("webhook URL (shown only now): " + t.URL)
					}
					if t.Secret != "" {
						fmt.Println("webhook secret (shown only now; callers sign each body with it in " + signatureHeader + "): " + t.Secret)
					}
				}
			})
		},
	}
	f := cmd.Flags()
	f.StringVarP(&in.prompt, "prompt", "p", "", "what Claude does on each run")
	f.StringVar(&in.title, "title", "", "a human name shown in the dashboard, such as 'Check CI on main'")
	f.StringVar(&in.cron, "cron", "", "five-field cron schedule, such as '0 9 * * 1-5'")
	f.StringVar(&in.every, "every", "", "fixed interval, such as 30m, 6h or 1d")
	f.StringVar(&in.at, "at", "", "one time: 16:00, tomorrow 9:00, in 2h or ISO 8601")
	f.BoolVar(&in.webhook, "webhook", false, "also run on POSTs to a webhook URL")
	f.StringVar(&in.webhookSecret, "webhook-secret", "", "require GitHub-style "+signatureHeader+" signatures made with this secret (random makes one); implies --webhook")
	f.StringVar(&in.github, "github", "", "also run on GitHub events in this repository, such as acme/web (the GitHub App must reach it)")
	f.StringSliceVar(&in.on, "on", nil, "with --github: push, pull_request and/or tag (default push)")
	f.StringVar(&in.branch, "branch", "", "with --github: only pushes to, and pull requests into, this branch or pattern, such as main or release/*")
	f.StringVarP(&in.sandbox, "sandbox", "s", "", "sandbox for new sessions (or the session's sandbox with --session)")
	f.StringVar(&in.fork, "fork", "", "start each run in a fresh fork of this sandbox")
	f.StringVar(&in.template, "template", "", "start each run in a fresh sandbox from this template")
	f.StringVar(&in.cleanup, "cleanup", "", "for --fork and --template: stop (default), delete or keep the run's sandbox")
	f.StringVar(&in.session, "session", "", "message this existing session instead of starting new ones")
	f.StringVar(&in.cwd, "cwd", "", "folder new sessions start in")
	f.StringVar(&in.model, "model", "", "model for new sessions")
	f.StringVar(&in.subagentModel, "subagent-model", "", "model new sessions' subagents use")
	f.StringVar(&in.tz, "timezone", "", "IANA time zone, such as Europe/Stockholm")
	f.StringVar(&in.overlap, "overlap", "", "when a run is still going: skip, queue or parallel")
	f.IntVar(&in.maxPerDay, "max-runs-per-day", 0, "skip runs past this many a day")
	f.StringVar(&in.timeout, "timeout", "", "stop a run after this long, such as 3h (default 60m)")
	f.IntVar(&in.pauseAfter, "pause-after", 0, "pause after this many failed runs in a row (default 3)")
	f.IntVar(&in.tries, "tries", 0, "attempts per firing: a failed run is tried again until one succeeds (default 1, no retries)")
	f.StringVar(&in.retryAfter, "retry-after", "", "wait this long before trying a failed run again, such as 30m (default 10m)")
	f.BoolVar(&in.consult, "consult", false, "ask before acting instead of deciding alone")
	cmd.MarkFlagRequired("prompt")
	cmd.RegisterFlagCompletionFunc("sandbox", completeSandboxFlag)
	return cmd
}

func retrySummary(p api.Policy) string {
	if p.Tries <= 1 {
		return "none (1 try)"
	}
	return fmt.Sprintf("up to %d tries, %s apart", p.Tries, p.RetryAfter)
}

func scheduleInputs(cron, every, at string) []api.RoutineTriggerInput {
	out := []api.RoutineTriggerInput{}
	if cron != "" {
		out = append(out, api.RoutineTriggerInput{Kind: api.TriggerCron, Cron: cron})
	}
	if every != "" {
		out = append(out, api.RoutineTriggerInput{Kind: api.TriggerInterval, Every: every})
	}
	if at != "" {
		out = append(out, api.RoutineTriggerInput{Kind: api.TriggerOnce, At: at})
	}
	return out
}

func keptTrigger(t api.RoutineTrigger) api.RoutineTriggerInput {
	in := api.RoutineTriggerInput{ID: t.ID, Kind: t.Kind, Cron: t.Cron, Every: t.Every, Repo: t.Repo, Events: t.Events, Branch: t.Branch}
	if t.At != nil {
		in.At = t.At.Format(time.RFC3339)
	}
	return in
}

func routineEditCmd() *cobra.Command {
	var in struct {
		prompt, title, overlap, timeout, retryAfter string
		cron, every, at, tz                         string
		maxPerDay, pauseAfter, tries                int
		webhook, newLink, noWebhookSecret, noGitHub bool
		webhookSecret, github, branch               string
		on                                          []string
	}
	cmd := &cobra.Command{
		Use:     "edit <routine>",
		Aliases: []string{"update", "set"},
		Short:   "Change a routine's prompt, title, schedule, time zone or policy",
		Long: "Only the flags you give change; everything else stays as it is.\n" +
			"--cron, --every and --at together replace its schedule; its webhook and GitHub trigger stay. --webhook adds a webhook, and --new-link makes a new URL for it, which stops the old one.\n" +
			"--github replaces its GitHub trigger (with --on and --branch), and --no-github removes it.",
		Example: "  ent routine edit nightly --tries 3 --retry-after 1h\n  ent routine edit nightly --cron '0 7 * * 1-5' --timezone Europe/Stockholm\n  ent routine edit deploy-check --new-link",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			f := cmd.Flags()
			req := api.RoutineInput{}
			if f.Changed("prompt") {
				req.Prompt = &in.prompt
			}
			if f.Changed("title") {
				req.Title = &in.title
			}
			policy := api.Policy{Overlap: in.overlap, Timeout: in.timeout, RetryAfter: in.retryAfter}
			if f.Changed("tries") {
				if in.tries < 1 {
					return fmt.Errorf("--tries must be at least 1")
				}
				policy.Tries = in.tries
			}
			if f.Changed("max-runs-per-day") {
				policy.MaxRunsPerDay = in.maxPerDay
			}
			if f.Changed("pause-after") {
				policy.PauseAfter = in.pauseAfter
			}
			if policy != (api.Policy{}) {
				req.Policy = &policy
			}
			if f.Changed("timezone") {
				req.Timezone = &in.tz
			}
			rescheduling := in.cron != "" || in.every != "" || in.at != ""
			signing := in.webhookSecret != "" || in.noWebhookSecret
			regithub := in.github != "" || in.noGitHub
			if !regithub && (len(in.on) > 0 || in.branch != "") {
				return fmt.Errorf("--on and --branch go with --github <owner/repo>")
			}
			if !rescheduling && !regithub && !in.webhook && !in.newLink && !signing && req.Prompt == nil && req.Title == nil && req.Policy == nil && req.Timezone == nil {
				return fmt.Errorf("nothing to change: give --cron, --every, --at, --webhook, --new-link, --webhook-secret, --no-webhook-secret, --github, --no-github, --timezone, --prompt, --title, --tries, --retry-after, --timeout, --overlap, --max-runs-per-day or --pause-after")
			}
			ctx := cmd.Context()
			current, err := c.GetRoutine(ctx, args[0])
			if err != nil {
				return err
			}
			var hooks []api.RoutineTrigger
			for _, t := range current.Triggers {
				if t.Kind == api.TriggerWebhook {
					hooks = append(hooks, t)
				}
			}
			if (in.newLink || signing) && len(hooks) == 0 && !in.webhook {
				return fmt.Errorf("%s has no webhook: add one with --webhook", current.Name)
			}
			if rescheduling || regithub || in.webhook && len(hooks) == 0 {
				req.Triggers = []api.RoutineTriggerInput{}
				if rescheduling {
					req.Triggers = append(req.Triggers, scheduleInputs(in.cron, in.every, in.at)...)
				} else {
					for _, t := range current.Triggers {
						if t.Kind != api.TriggerWebhook && t.Kind != api.TriggerGitHub {
							req.Triggers = append(req.Triggers, keptTrigger(t))
						}
					}
				}
				switch {
				case in.github != "":
					req.Triggers = append(req.Triggers, api.RoutineTriggerInput{Kind: api.TriggerGitHub, Repo: in.github, Events: in.on, Branch: in.branch})
				case !in.noGitHub:
					for _, t := range current.Triggers {
						if t.Kind == api.TriggerGitHub {
							req.Triggers = append(req.Triggers, keptTrigger(t))
						}
					}
				}
				for _, t := range hooks {
					req.Triggers = append(req.Triggers, api.RoutineTriggerInput{ID: t.ID, Kind: api.TriggerWebhook})
				}
				if in.webhook && len(hooks) == 0 {
					req.Triggers = append(req.Triggers, api.RoutineTriggerInput{Kind: api.TriggerWebhook})
				}
			}
			r := current
			if req.Prompt != nil || req.Title != nil || req.Policy != nil || req.Timezone != nil || req.Triggers != nil {
				if r, err = c.UpdateRoutine(ctx, current.ID, req); err != nil {
					return err
				}
			}
			var urls []string
			shown := map[string]api.RoutineTrigger{}
			for _, t := range r.Triggers {
				if t.URL != "" {
					urls = append(urls, "webhook URL (shown only now): "+t.URL)
				} else if in.newLink && t.Kind == api.TriggerWebhook {
					rotated, err := c.RotateWebhook(ctx, r.ID, t.ID)
					if err != nil {
						return err
					}
					urls = append(urls, "new webhook URL (shown only now; the old one no longer works): "+rotated.URL)
					shown[t.ID] = api.RoutineTrigger{URL: rotated.URL}
				}
			}
			if signing {
				for _, t := range r.Triggers {
					if t.Kind != api.TriggerWebhook {
						continue
					}
					signed, err := c.SetWebhookSecret(ctx, r.ID, t.ID, in.webhookSecret)
					if err != nil {
						return err
					}
					if signed.Secret != "" {
						keep := shown[t.ID]
						keep.Secret = signed.Secret
						shown[t.ID] = keep
						urls = append(urls, "webhook secret (shown only now; callers sign each body with it in "+signatureHeader+"): "+signed.Secret)
					} else {
						urls = append(urls, "the webhook no longer needs a signature")
					}
				}
			}
			if in.newLink || signing {
				if fresh, err := c.GetRoutine(ctx, r.ID); err == nil {
					r = fresh
				}
				for i, t := range r.Triggers {
					if once, ok := shown[t.ID]; ok {
						r.Triggers[i].URL = cmpOr(once.URL, t.URL)
						r.Triggers[i].Secret = cmpOr(once.Secret, t.Secret)
					}
				}
			}
			return output(r, func() {
				success("updated %s: %s %s, retries %s, timeout %s", bold(r.Name), routineWhen(r), r.Target, retrySummary(r.Policy), r.Policy.Timeout)
				for _, u := range urls {
					fmt.Println(u)
				}
			})
		},
	}
	f := cmd.Flags()
	f.StringVarP(&in.prompt, "prompt", "p", "", "what Claude does on each run")
	f.StringVar(&in.title, "title", "", "a human name shown in the dashboard; empty clears it")
	f.IntVar(&in.tries, "tries", 0, "attempts per firing; 1 turns retries off")
	f.StringVar(&in.retryAfter, "retry-after", "", "wait this long before trying a failed run again, such as 30m or 1h")
	f.StringVar(&in.overlap, "overlap", "", "when a run is still going: skip, queue or parallel")
	f.IntVar(&in.maxPerDay, "max-runs-per-day", 0, "skip runs past this many a day")
	f.StringVar(&in.timeout, "timeout", "", "stop a run after this long, such as 3h")
	f.StringVar(&in.cron, "cron", "", "new five-field cron schedule, such as '0 9 * * 1-5'")
	f.StringVar(&in.every, "every", "", "new fixed interval, such as 30m, 6h or 1d")
	f.StringVar(&in.at, "at", "", "new one-time run: 16:00, tomorrow 9:00, in 2h or ISO 8601")
	f.StringVar(&in.tz, "timezone", "", "IANA time zone, such as Europe/Stockholm")
	f.BoolVar(&in.webhook, "webhook", false, "also run on POSTs to a webhook URL")
	f.BoolVar(&in.newLink, "new-link", false, "make a new webhook URL; the old one stops working")
	f.StringVar(&in.webhookSecret, "webhook-secret", "", "require GitHub-style "+signatureHeader+" signatures made with this secret (random makes one)")
	f.BoolVar(&in.noWebhookSecret, "no-webhook-secret", false, "stop requiring webhook signatures")
	f.StringVar(&in.github, "github", "", "run on GitHub events in this repository instead of its current GitHub trigger, such as acme/web")
	f.StringSliceVar(&in.on, "on", nil, "with --github: push, pull_request and/or tag (default push)")
	f.StringVar(&in.branch, "branch", "", "with --github: only pushes to, and pull requests into, this branch or pattern")
	f.BoolVar(&in.noGitHub, "no-github", false, "stop running on GitHub events")
	f.IntVar(&in.pauseAfter, "pause-after", 0, "pause after this many failed runs in a row")
	return cmd
}

const fieldIndent = "         "

func printField(label, value string) {
	cols, _, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || cols <= len(fieldIndent)+20 {
		fmt.Printf("%-8s %s\n", label, value)
		return
	}
	fmt.Print(fieldLines(label, value, cols-1))
}

func fieldLines(label, value string, width int) string {
	var b strings.Builder
	prefix := fmt.Sprintf("%-8s ", label)
	for _, paragraph := range strings.Split(value, "\n") {
		lines := wrap(paragraph, width-len(fieldIndent))
		if len(lines) == 0 {
			lines = []string{""}
		}
		for _, line := range lines {
			b.WriteString(strings.TrimRight(prefix+line, " ") + "\n")
			prefix = fieldIndent
		}
	}
	return b.String()
}

func routineShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show <routine>",
		Short: "Show a routine",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			r, err := c.GetRoutine(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return output(r, func() {
				fmt.Printf("%s  %s\n", bold(r.Name), dim(r.ID))
				if r.Title != "" {
					fmt.Printf("title    %s\n", r.Title)
				}
				if r.StatusReason != "" {
					fmt.Printf("status   %s %s\n", r.Status, dim(r.StatusReason))
				} else {
					fmt.Printf("status   %s\n", r.Status)
				}
				fmt.Printf("when     %s\n", routineWhen(r))
				printField("where", strings.TrimPrefix(r.Target, "→ "))
				printField("policy", fmt.Sprintf("overlap %s, catch-up %s, max %d runs a day, timeout %s, pause after %d failures", r.Policy.Overlap, r.Policy.Catchup, r.Policy.MaxRunsPerDay, r.Policy.Timeout, r.Policy.PauseAfter))
				printField("retries", retrySummary(r.Policy))
				printField("prompt", r.Prompt)
			})
		},
	}
}

func routineRunCmd() *cobra.Command {
	var wait bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "run <routine>",
		Short: "Run a routine now",
		Long:  "With --wait it waits for the run to finish, prints Claude's summary and exits 1 if the run failed. A routine with a link runs with the last payload its link received, or with empty placeholders if the link has not been called yet.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := mustClient()
			if err != nil {
				return err
			}
			run, err := c.RunRoutine(ctx, args[0])
			if err != nil {
				return err
			}
			if wait {
				run, err = waitRun(cmd, c, run, timeout)
				if err != nil {
					stoppedWaiting(ctx, fmt.Sprintf("run %s keeps going without you (ent routine runs %s shows it)", run.ID, args[0]))
					return err
				}
			}
			if err := output(run, func() {
				success("run %s %s %s", bold(run.ID), runColor(run.Status), dim(run.Reason))
				if run.Manual && run.Event != "" {
					fmt.Println(dim("with the last payload the link received"))
				}
				if run.Summary != "" {
					fmt.Println(run.Summary)
				}
			}); err != nil {
				return err
			}
			if wait && run.Status != api.RunSucceeded {
				return exitError(1)
			}
			return nil
		},
	}
	cmd.Flags().BoolVarP(&wait, "wait", "w", false, "wait for the run to finish")
	cmd.Flags().DurationVar(&timeout, "timeout", 30*time.Minute, "how long --wait waits")
	return cmd
}

func waitRun(cmd *cobra.Command, c *client.Client, run api.Run, timeout time.Duration) (api.Run, error) {
	deadline := time.Now().Add(timeout)
	for run.FinishedAt == nil || run.RetryAt != nil || run.NextRunID != "" {
		if run.NextRunID != "" {
			info("attempt %d of %d %s, trying again", run.Attempt, run.Tries, run.Status)
			next, err := c.GetRun(cmd.Context(), run.NextRunID)
			if err != nil {
				return run, err
			}
			run = next
			continue
		}
		if time.Now().After(deadline) {
			return run, fmt.Errorf("run %s is still %s", run.ID, run.Status)
		}
		select {
		case <-cmd.Context().Done():
			return run, cmd.Context().Err()
		case <-time.After(3 * time.Second):
		}
		next, err := c.GetRun(cmd.Context(), run.ID)
		if err != nil {
			return run, err
		}
		run = next
	}
	return run, nil
}

func routineRunsCmd() *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "runs <routine>",
		Short: "List a routine's recent runs",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			fetch := limit
			if !wantJSON() {
				fetch = max(limit, 50)
			}
			runs, err := c.RoutineRuns(cmd.Context(), args[0], fetch)
			if err != nil {
				return err
			}
			return output(runs, func() {
				if len(runs) == 0 {
					info("%s has not run yet: ent routine run %s runs it now", args[0], args[0])
					return
				}
				entries := foldSkippedRuns(runs)
				if len(entries) > limit {
					entries = entries[:limit]
				}
				rows := make([][]string, 0, len(entries))
				for _, entry := range entries {
					r := entry.run
					where := ""
					if r.Session != nil {
						where = r.Session.SandboxName + "/" + r.Session.ClaudeID[:8]
					}
					detail := firstNonEmpty(r.Reason, clipLine(r.Summary, 60))
					if entry.alsoSkipped > 0 {
						detail = fmt.Sprintf("%d times · %s", entry.alsoSkipped+1, detail)
					}
					rows = append(rows, []string{r.ID, runColor(r.Status), runAttempt(r), ago(r.CreatedAt), where, detail})
				}
				table(withoutEmptyColumns([]string{"RUN", "STATUS", "TRY", "WHEN", "SESSION", "DETAIL"}, rows, "TRY"))
			})
		},
	}
	cmd.Flags().IntVarP(&limit, "limit", "n", 20, "how many runs")
	return cmd
}

func runAttempt(r api.Run) string {
	if r.Tries <= 1 && r.Attempt <= 1 {
		return ""
	}
	out := fmt.Sprintf("%d/%d", r.Attempt, r.Tries)
	if r.RetryAt != nil {
		out += dim(" retry " + r.RetryAt.Local().Format("15:04"))
	}
	return out
}

func clipLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func routineStatusCmd(use, short string, status api.RoutineStatus) *cobra.Command {
	return &cobra.Command{
		Use:   use + " <routine>",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			r, err := c.UpdateRoutine(cmd.Context(), args[0], api.RoutineInput{Status: &status})
			if err != nil {
				return err
			}
			return output(r, func() { success("%s is %s", bold(r.Name), r.Status) })
		},
	}
}

func routineRemoveCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:     "rm <routine>",
		Aliases: []string{"delete"},
		Short:   "Delete a routine and cancel its queued runs",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			if !yes {
				if _, err := c.GetRoutine(cmd.Context(), args[0]); err != nil {
					return err
				}
			}
			if err := confirm(yes, fmt.Sprintf("Delete routine %s and cancel its queued runs?", args[0])); err != nil {
				return err
			}
			if err := c.DeleteRoutine(cmd.Context(), args[0]); err != nil {
				return err
			}
			success("deleted %s", bold(args[0]))
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}

func stillOpen(status api.MessageStatus) bool {
	switch status {
	case api.MessagePending, api.MessageDelivering, api.MessageDelivered:
		return true
	}
	return false
}

func noReplyInTime(session string) error {
	if !jsonOutput {
		info("no reply yet, so it stopped waiting; Claude is still on it (ent sessions %s opens the session)", session[:min(8, len(session))])
	}
	return exitError(1)
}

func sentMessageStatus(status api.MessageStatus, to api.ClaudeSession) string {
	switch {
	case status == api.MessagePending && (to.Working || to.Waiting || to.Starting):
		return "queued: Claude gets it, with anything else queued, when its turn ends"
	case status == api.MessagePending && !to.Running:
		return "sent: Claude resumes the session to answer it"
	}
	switch status {
	case api.MessagePending:
		return "sent to Claude"
	case api.MessageDelivering, api.MessageDelivered:
		return "sent to Claude"
	case api.MessageAnswered:
		return "Claude answered"
	}
	return "message " + string(status)
}

type runEntry struct {
	run         api.Run
	alsoSkipped int
}

func foldSkippedRuns(runs []api.Run) []runEntry {
	var entries []runEntry
	for _, run := range runs {
		if n := len(entries); n > 0 && run.Status == api.RunSkipped && entries[n-1].run.Status == api.RunSkipped && run.Reason == entries[n-1].run.Reason {
			entries[n-1].alsoSkipped++
			continue
		}
		entries = append(entries, runEntry{run: run})
	}
	return entries
}
