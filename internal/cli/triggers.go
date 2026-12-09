package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/client"
	"github.com/anforsm/bat.dev/internal/metadata"
)

const (
	exitRunFailed    exitError = 1
	exitRunUndecided exitError = 2
	runPollInterval            = 3 * time.Second
)

func curlSnippet(url string) string {
	return fmt.Sprintf(`curl -X POST -H 'Content-Type: application/json' --data '{"sha":"HEAD","ref":"refs/heads/main"}' %s`, url)
}

func triggerCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "trigger",
		Aliases: []string{"triggers"},
		GroupID: "access",
		Short:   "Run Claude in a sandbox when a webhook fires (for example from GitHub Actions)",
		Long: "A trigger runs a Claude prompt in a sandbox whenever its webhook URL receives a POST.\n" +
			"With --template, every event gets a fresh sandbox made from a saved template's current version; with --fork, a fresh fork of a sandbox as it is right now; both are stopped again afterwards. With --sandbox, Claude works in that sandbox itself.\n" +
			"{{field}} placeholders in the prompt are filled from the JSON the webhook receives, and the payload is always appended as untrusted data.\n" +
			"Claude finishes by reporting pass or fail, which 'bat trigger run --wait' and the GitHub Actions example turn into an exit code.",
		Example: "  bat template save web web-stack --setup 'cd ~/app && git pull && npm ci'\n" +
			"  bat trigger create qa --template web-stack --prompt 'Check out {{sha}}, run the app and test the login flow in the browser'\n" +
			"  bat trigger run qa --data '{\"sha\":\"abc123\"}' --wait\n" +
			"  bat trigger runs qa",
	}
	cmd.AddCommand(triggerListCmd(), triggerCreateCmd(), triggerRunCmd(), triggerRunsCmd(), triggerRemoveCmd(), triggerRotateCmd(),
		triggerToggleCmd("enable", "Let a trigger's webhook start runs again", true), triggerToggleCmd("disable", "Refuse webhook events without deleting the trigger", false), triggerLimitCmd(), triggerReportCmd())
	return cmd
}

func triggerTarget(t api.Trigger) string {
	switch t.Target {
	case api.TriggerTargetFork:
		return "fork of " + t.SandboxName
	case api.TriggerTargetTemplate:
		return "from template " + t.TemplateName
	}
	return "in " + t.SandboxName
}

func runStatusColor(status api.TriggerRunStatus) string {
	switch status {
	case api.TriggerRunFinished:
		return green(string(status))
	case api.TriggerRunFailed:
		return red(string(status))
	case api.TriggerRunSkipped:
		return dim(string(status))
	}
	return yellow(string(status))
}

func outcomeColor(outcome api.TriggerOutcome) string {
	switch outcome {
	case api.TriggerOutcomePass:
		return green(string(outcome))
	case api.TriggerOutcomeFail:
		return red(string(outcome))
	}
	return dim(string(outcome))
}

func triggerListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "ls",
		Aliases: []string{"list"},
		Short:   "List your triggers",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			triggers, err := c.ListTriggers(cmd.Context())
			if err != nil {
				return err
			}
			return output(triggers, func() {
				if len(triggers) == 0 {
					info("no triggers yet; make one with %s", cyan("bat trigger create <name> --template <template> --prompt '...'"))
					return
				}
				rows := make([][]string, len(triggers))
				for i, t := range triggers {
					state := green("enabled")
					if !t.Enabled {
						state = dim("disabled")
					}
					last := "-"
					if t.LastRun != nil {
						last = runStatusColor(t.LastRun.Status) + " " + outcomeColor(t.LastRun.Outcome) + " " + dim(ago(t.LastRun.CreatedAt))
					}
					limit := "-"
					if t.MaxRunsPerDay > 0 {
						limit = strconv.Itoa(t.MaxRunsPerDay)
					}
					rows[i] = []string{t.Name, state, triggerTarget(t), limit, last, clip(t.Prompt, 50)}
				}
				table([]string{"name", "state", "target", "runs/day", "last run", "prompt"}, rows)
			})
		},
	}
}

func readPrompt(prompt, file string) (string, error) {
	if file == "" {
		return prompt, nil
	}
	if prompt != "" {
		return "", errors.New("pass either --prompt or --prompt-file, not both")
	}
	var b []byte
	var err error
	if file == "-" {
		b, err = io.ReadAll(os.Stdin)
	} else {
		b, err = os.ReadFile(file)
	}
	return string(b), err
}

func printHookURL(t api.Trigger) {
	fmt.Println(t.URL)
	if !isTTY(os.Stdout) {
		return
	}
	info("this URL is the trigger's only credential and is shown once; %s makes a new one", cyan("bat trigger rotate "+t.Name))
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, bold("Try it:"))
	fmt.Fprintln(os.Stderr, "  "+curlSnippet(t.URL))
	fmt.Fprintln(os.Stderr)
	fmt.Fprintln(os.Stderr, bold("Run it on every push with GitHub Actions")+dim(" (store the URL as the repository secret "+api.TriggerSecretName+", save as .github/workflows/bat-qa.yml):"))
	fmt.Fprint(os.Stderr, api.GitHubWorkflow)
}

func triggerCreateCmd() *cobra.Command {
	var req api.CreateTriggerRequest
	var fork, sandbox, template, promptFile string
	var parallel bool
	cmd := &cobra.Command{
		Use:     "create <name> (--template <template> | --fork <sandbox> | --sandbox <sandbox>) --prompt <text>",
		Aliases: []string{"new"},
		Short:   "Make a trigger and print its webhook URL",
		Long: "Makes a trigger and prints its webhook URL once, with a curl line and a GitHub Actions workflow to paste.\n" +
			"--template gives every event a fresh sandbox made from the template's current version (save one with 'bat template save'; prepare the sandbox first: clone the repo, install dependencies, sign in to the app in the browser). The template's setup command runs before Claude starts, and a failed setup fails the run. The sandbox is stopped when Claude is done (--cleanup).\n" +
			"--fork does the same with a fork of a sandbox as it is at that moment, so later changes to it reach the next run.\n" +
			"--sandbox runs Claude in that sandbox itself, starting it if it is stopped.\n" +
			"Placeholders like {{sha}} or {{head_commit.message}} are filled from the event's JSON.",
		Example: "  bat trigger create qa --template web-stack --prompt 'git fetch && git checkout {{sha}}, start the app, test sign-up and checkout in the browser'\n" +
			"  bat trigger create triage --sandbox work --prompt-file triage.md --parallel\n" +
			"  bat trigger create nightly --template web-stack --cleanup delete --cwd ~/app --prompt 'Run the full test suite'",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := setTriggerTarget(&req, template, fork, sandbox); err != nil {
				return err
			}
			prompt, err := readPrompt(req.Prompt, promptFile)
			if err != nil {
				return err
			}
			req.Prompt, req.Name = prompt, args[0]
			if parallel {
				req.Concurrency = api.TriggerConcurrencyParallel
			}
			c, err := mustClient()
			if err != nil {
				return err
			}
			t, err := c.CreateTrigger(cmd.Context(), req)
			if err != nil {
				return err
			}
			if wantJSON() {
				printJSON(t)
				return nil
			}
			success("made trigger %s (%s)", bold(t.Name), triggerTarget(t))
			printHookURL(t)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&template, "template", "", "create a sandbox from this template for every event")
	f.StringVar(&fork, "fork", "", "fork this sandbox for every event")
	f.StringVar(&sandbox, "sandbox", "", "run Claude in this sandbox itself")
	f.StringVarP(&req.Prompt, "prompt", "p", "", "what Claude should do; {{path.to.field}} is filled from the event")
	f.StringVar(&promptFile, "prompt-file", "", "read the prompt from a file (- for stdin)")
	f.StringVar(&req.Cleanup, "cleanup", "", "what happens to a template sandbox or fork when Claude is done: stop (default), delete or keep")
	f.BoolVar(&parallel, "parallel", false, "start a run for every event, even while one is active (default: skip)")
	f.IntVar(&req.MaxRunsPerDay, "max-runs-per-day", 0, "skip webhook events once this many runs started in the last 24 hours (default: no limit)")
	f.StringVar(&req.Cwd, "cwd", "", "folder Claude starts in (default: home)")
	f.StringVar(&req.Model, "model", "", "Claude model (default: your session model setting)")
	cmd.RegisterFlagCompletionFunc("template", completeTemplateFlag)
	cmd.RegisterFlagCompletionFunc("fork", completeSandboxFlag)
	cmd.RegisterFlagCompletionFunc("sandbox", completeSandboxFlag)
	return cmd
}

func readPayload(data, file string) (json.RawMessage, error) {
	if data != "" && file != "" {
		return nil, errors.New("pass either --data or --data-file, not both")
	}
	raw := []byte(data)
	if file != "" {
		var err error
		if file == "-" {
			raw, err = io.ReadAll(os.Stdin)
		} else {
			raw, err = os.ReadFile(file)
		}
		if err != nil {
			return nil, err
		}
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil, nil
	}
	if !json.Valid(raw) {
		return nil, errors.New("the event data must be JSON")
	}
	return raw, nil
}

func triggerRunCmd() *cobra.Command {
	var data, dataFile string
	var wait bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "run <trigger>",
		Short: "Fire a trigger now, optionally with event JSON, and wait for Claude's verdict",
		Long: "Fires a trigger as if its webhook received the given JSON.\n" +
			"With --wait it follows the run and exits 0 when Claude reports pass, 1 on fail and 2 when the run fails, times out or ends without a verdict.",
		Example: "  bat trigger run qa\n  bat trigger run qa --data '{\"sha\":\"abc123\"}' --wait\n  bat trigger run qa --data-file event.json --wait --timeout 45m",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			payload, err := readPayload(data, dataFile)
			if err != nil {
				return err
			}
			c, err := mustClient()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			t, err := c.GetTrigger(ctx, args[0])
			if err != nil {
				return err
			}
			run, err := c.RunTrigger(ctx, t.ID, payload)
			if err != nil {
				return err
			}
			if run.Status == api.TriggerRunSkipped {
				info("skipped: a run of %s is still active (use --parallel on the trigger to allow overlapping runs)", t.Name)
				if wantJSON() {
					printJSON(run)
				}
				return exitRunUndecided
			}
			if !wait {
				return output(run, func() {
					success("started run %s of %s", run.ID, t.Name)
					info("follow it with %s", cyan("bat trigger runs "+t.Name))
				})
			}
			return waitForRun(ctx, c, t, run, timeout)
		},
	}
	f := cmd.Flags()
	f.StringVarP(&data, "data", "d", "", "event JSON")
	f.StringVar(&dataFile, "data-file", "", "read the event JSON from a file (- for stdin)")
	f.BoolVarP(&wait, "wait", "w", false, "wait for the run to finish and exit with its outcome")
	f.DurationVar(&timeout, "timeout", 30*time.Minute, "how long --wait waits")
	return cmd
}

func runProgress(before, now api.TriggerRun, target string) []string {
	var lines []string
	if now.SandboxName != "" && before.SandboxName == "" {
		if target == api.TriggerTargetFork {
			lines = append(lines, "forked "+now.SandboxName)
		} else if target == api.TriggerTargetTemplate {
			lines = append(lines, fmt.Sprintf("created %s from template version %d", now.SandboxName, now.TemplateVersion))
		} else {
			lines = append(lines, "starting in "+now.SandboxName)
		}
	}
	if now.SessionID != "" && before.SessionID == "" {
		lines = append(lines, "Claude session started: "+now.SessionURL)
	}
	if now.Outcome != before.Outcome && now.Outcome != api.TriggerOutcomeUnknown {
		lines = append(lines, "Claude reported "+string(now.Outcome))
	}
	if now.Status.Done() && !before.Status.Done() {
		lines = append(lines, "run "+string(now.Status))
	}
	return lines
}

func runExit(run api.TriggerRun) error {
	switch {
	case run.Status == api.TriggerRunFinished && run.Outcome == api.TriggerOutcomePass:
		return nil
	case run.Status == api.TriggerRunFinished && run.Outcome == api.TriggerOutcomeFail:
		return exitRunFailed
	}
	return exitRunUndecided
}

func waitForRun(ctx context.Context, c *client.Client, t api.Trigger, run api.TriggerRun, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	info("run %s of %s started; waiting up to %s", run.ID, t.Name, timeout)
	run, err := c.WaitForTriggerRun(ctx, t.ID, run, runPollInterval, func(before, now api.TriggerRun) {
		for _, line := range runProgress(before, now, t.Target) {
			info("%s", line)
		}
	})
	if errors.Is(err, context.DeadlineExceeded) {
		fmt.Fprintln(os.Stderr, red("timed out")+" after "+timeout.String()+"; the run goes on: "+cyan("bat trigger runs "+t.Name))
		if wantJSON() {
			printJSON(run)
		}
		return exitRunUndecided
	}
	if err != nil {
		return err
	}
	if wantJSON() {
		printJSON(run)
	} else {
		fmt.Println(bold("outcome: ") + outcomeColor(run.Outcome))
		if text := firstNonEmpty(run.Summary, run.Error); text != "" {
			fmt.Println(text)
		}
		if run.SessionURL != "" {
			fmt.Println(dim("session: ") + run.SessionURL)
		}
	}
	return runExit(run)
}

func triggerRunsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "runs <trigger>",
		Short: "Show a trigger's recent runs, newest first",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			runs, err := c.TriggerRuns(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return output(runs, func() {
				if len(runs) == 0 {
					info("no runs yet; fire one with %s", cyan("bat trigger run "+args[0]))
					return
				}
				rows := make([][]string, len(runs))
				for i, r := range runs {
					rows[i] = []string{r.ID, runStatusColor(r.Status), outcomeColor(r.Outcome), ago(r.CreatedAt), runDuration(r), firstNonEmpty(r.SandboxName, "-"), runVersion(r), clip(firstNonEmpty(r.Summary, r.Error, r.Event), 60)}
				}
				table([]string{"run", "status", "outcome", "started", "took", "sandbox", "template", "summary"}, rows)
			})
		},
	}
}

func runVersion(r api.TriggerRun) string {
	if r.TemplateVersion == 0 {
		return "-"
	}
	return fmt.Sprintf("v%d", r.TemplateVersion)
}

func setTriggerTarget(req *api.CreateTriggerRequest, template, fork, sandbox string) error {
	given := 0
	for _, v := range []string{template, fork, sandbox} {
		if v != "" {
			given++
		}
	}
	switch {
	case given > 1:
		return errors.New("pass only one of --template, --fork and --sandbox")
	case template != "":
		req.Target, req.Template = api.TriggerTargetTemplate, template
	case fork != "":
		req.Target, req.Sandbox = api.TriggerTargetFork, fork
	case sandbox != "":
		req.Target, req.Sandbox = api.TriggerTargetSandbox, sandbox
	default:
		return errors.New("say where Claude runs: --template <template> for a fresh sandbox from a template per event, --fork <sandbox> for a fresh fork, or --sandbox <sandbox>")
	}
	return nil
}

func runDuration(r api.TriggerRun) string {
	if r.FinishedAt == nil {
		return "-"
	}
	return r.FinishedAt.Sub(r.CreatedAt).Round(time.Second).String()
}

func triggerRemoveCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:     "rm <trigger>",
		Aliases: []string{"delete"},
		Short:   "Delete a trigger and its run history",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			t, err := c.GetTrigger(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if err := confirm(yes, fmt.Sprintf("Delete trigger %s? Its webhook URL stops working.", t.Name)); err != nil {
				return err
			}
			if err := c.DeleteTrigger(cmd.Context(), t.ID); err != nil {
				return err
			}
			success("deleted trigger %s", t.Name)
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}

func triggerRotateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "rotate <trigger>",
		Short: "Make a new webhook URL; the old one stops working",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			t, err := c.RotateTrigger(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if wantJSON() {
				printJSON(t)
				return nil
			}
			success("new webhook URL for %s; update the "+api.TriggerSecretName+" secret wherever the old one was used", bold(t.Name))
			printHookURL(t)
			return nil
		},
	}
}

func triggerToggleCmd(use, short string, enabled bool) *cobra.Command {
	return &cobra.Command{
		Use:   use + " <trigger>",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			t, err := c.UpdateTrigger(cmd.Context(), args[0], api.UpdateTriggerRequest{Enabled: &enabled})
			if err != nil {
				return err
			}
			return output(t, func() { success("%sd trigger %s", use, t.Name) })
		},
	}
}

func triggerLimitCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "limit <trigger> <runs-per-day>",
		Short:   "Cap how many runs webhook events start in any 24 hours (0 removes the cap)",
		Long:    "Webhook events over the cap are recorded as skipped runs. Manual runs with 'bat trigger run' always start, and they count toward the cap.",
		Example: "  bat trigger limit flows 5\n  bat trigger limit flows 0",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			limit, err := strconv.Atoi(args[1])
			if err != nil {
				return fmt.Errorf("runs per day must be a whole number, not %q", args[1])
			}
			c, err := mustClient()
			if err != nil {
				return err
			}
			t, err := c.UpdateTrigger(cmd.Context(), args[0], api.UpdateTriggerRequest{MaxRunsPerDay: &limit})
			if err != nil {
				return err
			}
			return output(t, func() {
				if t.MaxRunsPerDay == 0 {
					success("%s has no daily limit", t.Name)
					return
				}
				success("%s starts at most %d runs from webhook events in any 24 hours", t.Name, t.MaxRunsPerDay)
			})
		},
	}
}

func triggerReportCmd() *cobra.Command {
	var run string
	cmd := &cobra.Command{
		Use:   "report (pass|fail) <summary>",
		Short: "From inside a triggered run's sandbox, report whether the task passed",
		Long: "Claude runs this at the end of a triggered run. It only works inside the sandbox the run uses,\n" +
			"which identifies itself through the sandbox metadata service, so it needs no login.",
		Example: "  bat trigger report pass \"Sign-up, login and checkout all work on abc123.\"\n" +
			"  bat trigger report --run runabc123 fail \"Checkout returns a 500 after adding a coupon.\"",
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			outcome := api.TriggerOutcome(strings.ToLower(args[0]))
			if outcome != api.TriggerOutcomePass && outcome != api.TriggerOutcomeFail {
				return errors.New("the first argument must be pass or fail")
			}
			var reported api.TriggerRun
			req := api.TriggerReport{Run: run, Outcome: outcome, Summary: strings.Join(args[1:], " ")}
			if err := metadata.Request(http.MethodPost, "/v1/trigger-report", req, &reported); err != nil {
				return fmt.Errorf("could not report: %w (this only works inside the sandbox of a triggered run)", err)
			}
			return output(reported, func() {
				success("reported %s for run %s of %s", outcomeColor(outcome), reported.ID, reported.TriggerName)
			})
		},
	}
	cmd.Flags().StringVar(&run, "run", "", "the run to report on (default: the newest active run in this sandbox)")
	return cmd
}
