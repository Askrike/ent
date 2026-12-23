package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/client"
)

const githubConnectTimeout = 15 * time.Minute

var promptReader = bufio.NewReader(os.Stdin)

func readAnswer() (string, error) {
	line, err := readInterruptibly(func() (string, error) { return promptReader.ReadString('\n') })
	if err != nil && line == "" {
		return "", err
	}
	return strings.ToLower(strings.TrimSpace(line)), nil
}

func isSkip(answer string) bool {
	return answer == "s" || answer == "skip" || answer == "n" || answer == "no"
}

func askEnter(prompt string) (skip bool, err error) {
	fmt.Fprint(os.Stderr, prompt)
	answer, err := readAnswer()
	return isSkip(answer), err
}

func stepTitle(n, of int, title string) {
	fmt.Fprintf(os.Stderr, "\n%s %s\n", cyan(fmt.Sprintf("[%d/%d]", n, of)), bold(title))
}

func stepText(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "      "+format+"\n", a...)
}

func stepDone(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "      "+green("✓ ")+format+"\n", a...)
}

func stepWarn(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "      "+yellow("! ")+format+"\n", a...)
}

type firstSandbox struct {
	sandbox api.Sandbox
	err     error
}

func startFirstSandbox(ctx context.Context, c *client.Client) (<-chan firstSandbox, bool) {
	list, err := c.ListSandboxes(ctx)
	if err != nil || len(list) > 0 {
		return nil, false
	}
	nodes, err := c.ListNodes(ctx)
	if err != nil || !anySchedulable(nodes) {
		return nil, false
	}
	done := make(chan firstSandbox, 1)
	go func() {
		sb, err := createFirstSandbox(ctx, c)
		if err == nil {
			sb, err = c.WaitForState(ctx, sb.ID, api.SandboxRunning, nil)
		}
		done <- firstSandbox{sb, err}
	}()
	return done, true
}

var errSetupStopped = exitError(1)

var errServerFull = errors.New("There's no room for a new sandbox right now. Try again in a few minutes.")

func createFirstSandbox(ctx context.Context, c *client.Client) (api.Sandbox, error) {
	sb, err := c.CreateSandbox(ctx, api.CreateSandboxRequest{})
	if err == nil || !noRoom(err) {
		return sb, err
	}
	sb, err = c.CreateSandbox(ctx, api.CreateSandboxRequest{Size: api.Sizes[0].Name})
	if err == nil || !noRoom(err) {
		return sb, err
	}
	var refusal *client.APIError
	if errors.As(err, &refusal) && refusal.Fits != nil {
		fit := refusal.Fits
		request := api.CreateSandboxRequest{CPUs: fit.CPUs, MemoryMB: fit.MemoryMB, DiskGB: fit.DiskGB}
		if fit.Name != "" && fit.Name != api.CustomSizeName {
			request = api.CreateSandboxRequest{Size: fit.Name}
		}
		sb, err = c.CreateSandbox(ctx, request)
	}
	if err != nil && noRoom(err) {
		return sb, errServerFull
	}
	return sb, err
}

func noRoom(err error) bool {
	var refusal *client.APIError
	if errors.As(err, &refusal) && refusal.Code == api.ErrorNoRoom {
		return true
	}
	return strings.Contains(err.Error(), "no worker can take this sandbox")
}

func anySchedulable(nodes []api.Node) bool {
	for _, n := range nodes {
		if n.Schedulable {
			return true
		}
	}
	return false
}

func githubAccounts(gh api.GitHubIntegration) string {
	if len(gh.Accounts) > 0 {
		return strings.Join(gh.Accounts, ", ")
	}
	return gh.Account
}

func setupGitHub(ctx context.Context, c *client.Client, me api.User) (bool, error) {
	integ, err := c.Integrations(ctx)
	if err != nil {
		return false, err
	}
	gh := integ.GitHub
	switch {
	case gh.Installed:
		stepDone("connected %s", dim("("+githubAccounts(gh)+")"))
		return true, nil
	case !gh.Configured:
		stepWarn("the admin of this server has not set up GitHub yet")
		return false, nil
	case gh.Private && !strings.EqualFold(gh.Owner, me.Login):
		stepWarn("the ent GitHub App is private, so only @%s can install it.", gh.Owner)
		stepText("Ask them to make it public, then run %s", cyan("ent setup"))
		return false, nil
	}
	stepText("So your sandboxes can clone, push and open pull requests")
	stepText("on the repositories you choose.")
	skip, err := askEnter("      " + bold("Press Enter") + " to connect GitHub in your browser " + dim("(s to skip) "))
	if err != nil || skip {
		return false, err
	}
	link := c.URL + "/auth/github/connect"
	openBrowser(link)
	stepText(dim("Browser didn't open? Go to"))
	stepText(cyan(link))
	stepText(dim("Waiting for GitHub… press Enter to skip for now"))
	deadline := time.Now().Add(githubConnectTimeout)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if lineTyped(2 * time.Second) {
			readAnswer()
			stepWarn("skipped; run %s later to connect GitHub", cyan("ent setup"))
			return false, nil
		}
		integ, err := c.Integrations(ctx)
		if err == nil && integ.GitHub.Installed {
			stepDone("connected %s", dim("("+githubAccounts(integ.GitHub)+")"))
			return true, nil
		}
	}
	stepWarn("GitHub was not connected in time; run %s to try again", cyan("ent setup"))
	return false, nil
}

func setupClaude(ctx context.Context, c *client.Client) (bool, error) {
	integ, err := c.Integrations(ctx)
	if err != nil {
		return false, err
	}
	if integ.Claude.Configured {
		stepDone("%s", claudeSignedIn(integ.Claude.Label, integ.Claude.Account, integ.Claude.Hint))
		return true, nil
	}
	stepText("Sandboxes run Claude Code on your own Claude subscription.")
	stepText("Sign in once and every sandbox starts signed in.")
	skip, err := askEnter("      " + bold("Press Enter") + " to sign in to Claude in your browser " + dim("(s to skip) "))
	if err != nil || skip {
		return false, err
	}
	start, err := c.StartClaudeLogin(ctx)
	if err != nil {
		return false, err
	}
	link := firstNonEmpty(start.ShortURL, start.URL)
	openBrowser(link)
	stepText(dim("Browser didn't open? Go to"))
	stepText(cyan(link))
	for {
		fmt.Fprint(os.Stderr, "      Paste the code Claude shows you "+dim("(Enter to skip) "))
		code, err := readAnswerCase()
		if err != nil {
			return false, err
		}
		if code == "" {
			stepWarn("skipped; run %s later to sign in", cyan("ent setup"))
			return false, nil
		}
		added, err := c.CompleteClaudeLogin(ctx, api.ClaudeLoginComplete{State: start.State, Code: code, Activate: true})
		if err != nil {
			stepWarn("%v", err)
			continue
		}
		stepDone("%s", claudeSignedIn(added.Label, added.Account, added.Hint))
		return true, nil
	}
}

func claudeSignedIn(label, account, hint string) string {
	if who := firstNonEmpty(label, account); who != "" {
		return "signed in as " + bold(who)
	}
	if hint != "" {
		return "signed in " + dim("(token "+hint+")")
	}
	return "signed in"
}

func readAnswerCase() (string, error) {
	line, err := readInterruptibly(func() (string, error) { return promptReader.ReadString('\n') })
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func setupAgents() {
	results, _, err := setUpAgents()
	if err != nil {
		stepWarn("%v", err)
		return
	}
	if len(results) == 0 {
		stepText(dim("No Claude Code, Cursor, Gemini CLI or Codex on this machine."))
		stepText(dim("After you install one, run ") + cyan("ent agents"))
		return
	}
	for _, r := range results {
		if r.MCP {
			stepDone("%s can now start sandboxes and hand work to them", r.Agent)
		} else {
			stepWarn("%s got the ent skills but not the MCP server: %s", r.Agent, r.Error)
		}
	}
}

func pickSandbox(ctx context.Context, c *client.Client, list []api.Sandbox) (api.Sandbox, error) {
	if name, _ := selectedName(""); name != "" {
		for _, s := range list {
			if s.Name == name {
				return s, nil
			}
		}
	}
	if len(list) == 1 {
		return list[0], nil
	}
	return chooseSandbox(ctx, c, "")
}

func waitFirstSandbox(ctx context.Context, c *client.Client, pending <-chan firstSandbox, started bool) (api.Sandbox, error) {
	if started {
		stepText(dim("starting it…"))
		select {
		case <-ctx.Done():
			return api.Sandbox{}, ctx.Err()
		case got := <-pending:
			if got.err != nil {
				stepWarn("%v", got.err)
				return api.Sandbox{}, errSetupStopped
			}
			setCurrentSandbox(got.sandbox.Name)
			stepDone("%s is running %s", bold(got.sandbox.Name), dim(fmt.Sprintf("(%d vCPU, %s GB RAM)", got.sandbox.CPUs, gb(got.sandbox.MemoryMB))))
			return got.sandbox, nil
		}
	}
	list, err := c.ListSandboxes(ctx)
	if err != nil {
		return api.Sandbox{}, err
	}
	if len(list) == 0 {
		nodes, _ := c.ListNodes(ctx)
		if len(nodes) == 0 {
			stepWarn("this server has no workers yet, so there is nowhere to run a sandbox; ask the admin to add one")
		} else {
			stepWarn("the workers on this server are still getting ready; run %s again in a few minutes", cyan("ent setup"))
		}
		return api.Sandbox{}, errSetupStopped
	}
	sb, err := pickSandbox(ctx, c, list)
	if errors.Is(err, errPickCancelled) {
		stepWarn("no sandbox picked; run %s again when you want to try it", cyan("ent setup"))
		return sb, errSetupStopped
	}
	if err != nil {
		return sb, err
	}
	setCurrentSandbox(sb.Name)
	stepDone("%s %s", bold(sb.Name), dim("("+string(sb.State)+")"))
	return sb, nil
}

func printCheatSheet(baseURL, sandbox string, github, claude bool) {
	key := func(k string) string { return cyan(fmt.Sprintf("%-14s", k)) }
	fmt.Fprintf(os.Stderr, "\n%s\n\n", bold("That's it. Use ent like you use Claude Code:"))
	fmt.Fprintf(os.Stderr, "  %s Claude Code, but running in %s, not on this machine\n", key("ent claude"), bold(sandbox))
	fmt.Fprintf(os.Stderr, "  %s jump back in, from any terminal\n", key("ent claude -c"))
	fmt.Fprintf(os.Stderr, "  %s end the session\n", key("/exit"))
	fmt.Fprintf(os.Stderr, "\n  Close the terminal whenever you like. Claude keeps working in %s,\n  even with your laptop shut.\n", bold(sandbox))
	fmt.Fprintf(os.Stderr, "\n  Watch and steer your sessions from a browser or your phone:\n  %s\n", cyan(baseURL+"/sessions"))
	fmt.Fprintf(os.Stderr, "\n  Questions? Ask Claude in %s, e.g. %s\n", cyan("ent claude"), bold("\"what can I do with ent?\""))
	if !claude {
		fmt.Fprintf(os.Stderr, "\n  %s Claude isn't signed in yet, so Claude Code will ask you to log in. %s fixes that.\n", yellow("!"), cyan("ent setup"))
	}
	if !github {
		fmt.Fprintf(os.Stderr, "\n  %s GitHub isn't connected, so sandboxes can't reach your private repos. %s fixes that.\n", yellow("!"), cyan("ent setup"))
	}
	if dir := os.Getenv("ENT_NEW_PATH"); dir != "" {
		fmt.Fprintf(os.Stderr, "\n  %s ent works in new terminals. In this one, run first: %s\n", yellow("!"), cyan(fmt.Sprintf("export PATH=\"%s:$PATH\"", dir)))
	}
	fmt.Fprintln(os.Stderr)
}

func setupCmd() *cobra.Command {
	var noClaude bool
	cmd := &cobra.Command{
		Use:     "setup",
		GroupID: "admin",
		Short:   "Connect GitHub and Claude, set up your agents, start a sandbox",
		Long:    "Walks you through everything ent needs, skipping what is already done: connect GitHub, sign in to Claude, add the ent MCP server and skills to the coding agents on this machine, and start your first sandbox. Run it again at any time.",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := mustClient()
			if err != nil {
				return err
			}
			if !isTTY(os.Stdin) {
				return errors.New("ent setup asks questions, so run it in a terminal")
			}
			me, _ := c.Me(ctx)
			hello := "Welcome to ent"
			if me.Login != "" {
				hello += ", @" + me.Login
			}
			fmt.Fprintf(os.Stderr, "\n%s\n", bold(hello+"!"))
			fmt.Fprintln(os.Stderr, "Connect GitHub and Claude, and you can run Claude Code in a cloud sandbox.")
			pending, started := startFirstSandbox(ctx, c)

			stepTitle(1, 4, "GitHub")
			github, err := setupGitHub(ctx, c, me)
			if err != nil {
				return err
			}
			stepTitle(2, 4, "Claude")
			claude, err := setupClaude(ctx, c)
			if err != nil {
				return err
			}
			stepTitle(3, 4, "Your coding agents")
			setupAgents()
			stepTitle(4, 4, "Your sandbox")
			sb, err := waitFirstSandbox(ctx, c, pending, started)
			if err != nil {
				return err
			}
			printCheatSheet(c.URL, sb.Name, github, claude)
			if noClaude {
				return nil
			}
			skip, err := askEnter(bold("Press Enter") + " to try " + cyan("ent claude") + " now " + dim("(s to stop here) "))
			if err != nil || skip {
				return err
			}
			if sb, err = ensureRunning(ctx, c, sb); err != nil {
				return err
			}
			return startSession(ctx, c, sb.Name, "", claudeRequest{mode: claudeNew})
		},
	}
	cmd.Flags().BoolVar(&noClaude, "no-claude", false, "do not offer to start Claude Code at the end")
	return cmd
}
