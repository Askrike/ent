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

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/client"
)

const githubConnectTimeout = 15 * time.Minute

var promptReader = bufio.NewReader(os.Stdin)

func askEnter(prompt string) (skip bool, err error) {
	fmt.Fprint(os.Stderr, prompt)
	line, err := promptReader.ReadString('\n')
	if err != nil && line == "" {
		return false, err
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "s" || answer == "skip" || answer == "n" || answer == "no", nil
}

func stepTitle(n int, title string) {
	fmt.Fprintf(os.Stderr, "\n%s %s\n", cyan(fmt.Sprintf("%d.", n)), bold(title))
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
		sb, err := c.CreateSandbox(ctx, api.CreateSandboxRequest{})
		if err == nil {
			sb, err = c.WaitForState(ctx, sb.ID, api.SandboxRunning, nil)
		}
		done <- firstSandbox{sb, err}
	}()
	return done, true
}

func anySchedulable(nodes []api.Node) bool {
	for _, n := range nodes {
		if n.Schedulable {
			return true
		}
	}
	return false
}

func setupGitHub(ctx context.Context, c *client.Client, me api.User) error {
	integ, err := c.Integrations(ctx)
	if err != nil {
		return err
	}
	gh := integ.GitHub
	switch {
	case gh.Installed:
		success("connected %s", dim("("+strings.Join(firstNonEmptyList(gh.Accounts, gh.Account), ", ")+")"))
		return nil
	case !gh.Configured:
		info("the admin of this server has not set up GitHub yet, so sandboxes cannot clone private repositories")
		return nil
	case gh.Private && !strings.EqualFold(gh.Owner, me.Login):
		fmt.Fprintf(os.Stderr, "%s the båt GitHub App is private, so only %s can install it. Ask them to make it public, then run %s\n", yellow("!"), gh.Owner, cyan("bat setup"))
		return nil
	}
	fmt.Fprintln(os.Stderr, "   Lets your sandboxes clone, push and open pull requests on the repositories you pick.")
	skip, err := askEnter(dim("   Press Enter to open GitHub in your browser, or s to skip: "))
	if err != nil || skip {
		return err
	}
	link := c.URL + "/auth/github/connect"
	if openBrowser(link) != nil {
		fmt.Fprintf(os.Stderr, "   Open this link: %s\n", cyan(link))
	} else {
		fmt.Fprintf(os.Stderr, "   %s\n", dim("If no browser opened: "+link))
	}
	fmt.Fprintln(os.Stderr, dim("   Waiting for GitHub… (ctrl-c to stop; bat setup carries on where you left off)"))
	deadline := time.Now().Add(githubConnectTimeout)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
		integ, err := c.Integrations(ctx)
		if err == nil && integ.GitHub.Installed {
			success("connected %s", dim("("+strings.Join(firstNonEmptyList(integ.GitHub.Accounts, integ.GitHub.Account), ", ")+")"))
			return nil
		}
	}
	return errors.New("GitHub was not connected in time; run bat setup to try again")
}

func firstNonEmptyList(list []string, fallback string) []string {
	if len(list) > 0 {
		return list
	}
	return []string{fallback}
}

func setupClaude(ctx context.Context, c *client.Client) error {
	integ, err := c.Integrations(ctx)
	if err != nil {
		return err
	}
	if integ.Claude.Configured {
		success("signed in as %s", bold(firstNonEmpty(integ.Claude.Label, integ.Claude.Account, integ.Claude.Hint)))
		return nil
	}
	fmt.Fprintln(os.Stderr, "   Sandboxes run Claude Code on your own Claude subscription. Sign in once and every sandbox starts signed in.")
	skip, err := askEnter(dim("   Press Enter to sign in with Claude in your browser, or s to skip: "))
	if err != nil || skip {
		return err
	}
	return claudeBrowserLogin(ctx, c, true)
}

func setupAgents() {
	fmt.Fprintln(os.Stderr, "   So the agents on this machine can start sandboxes and hand work to them.")
	results, dirs, err := setUpAgents()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", yellow("!"), err)
		return
	}
	reportAgents(results, dirs)
}

func waitFirstSandbox(ctx context.Context, c *client.Client, pending <-chan firstSandbox, started bool) (api.Sandbox, error) {
	if started {
		info("starting your first sandbox…")
		select {
		case <-ctx.Done():
			return api.Sandbox{}, ctx.Err()
		case got := <-pending:
			if got.err != nil {
				return api.Sandbox{}, got.err
			}
			setCurrentSandbox(got.sandbox.Name)
			success("%s is running %s", bold(got.sandbox.Name), dim(fmt.Sprintf("(%d vCPU, %s GB RAM, a Linux VM on %s)", got.sandbox.CPUs, gb(got.sandbox.MemoryMB), got.sandbox.NodeName)))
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
			return api.Sandbox{}, errors.New("this server has no workers yet, so there is nowhere to run a sandbox; ask the admin to add one")
		}
		return api.Sandbox{}, errors.New("the workers on this server are still getting ready; run bat setup again in a few minutes")
	}
	sb := list[0]
	if name, _ := selectedName(""); name != "" {
		for _, s := range list {
			if s.Name == name {
				sb = s
			}
		}
	}
	setCurrentSandbox(sb.Name)
	success("%s %s", bold(sb.Name), dim("("+string(sb.State)+")"))
	return sb, nil
}

func printCheatSheet(baseURL, sandbox string) {
	key := func(k string) string { return cyan(fmt.Sprintf("%-15s", k)) }
	fmt.Fprintf(os.Stderr, "\n%s\n\n", bold("You're set up. Here is everything you need:"))
	fmt.Fprintf(os.Stderr, "  %s Claude Code, running in %s instead of on this machine\n", key("bat claude"), bold(sandbox))
	fmt.Fprintf(os.Stderr, "  %s leave Claude working in the background (it keeps going when you close the laptop)\n", key("ctrl-b d"))
	fmt.Fprintf(os.Stderr, "  %s jump back in\n", key("bat claude -c"))
	fmt.Fprintf(os.Stderr, "  %s end the session, like in any Claude Code\n", key("/exit"))
	fmt.Fprintf(os.Stderr, "\n  Watch and steer your sessions from any browser or your phone:\n  %s\n", cyan(baseURL+"/sessions"))
	fmt.Fprintf(os.Stderr, "\n  Questions? Ask your coding agent, for example %s\n", bold("\"how do I run two sandboxes in parallel with båt?\""))
	if dir := os.Getenv("BAT_NEW_PATH"); dir != "" {
		fmt.Fprintf(os.Stderr, "\n  %s bat works in new terminals. In this one, run first: %s\n", yellow("!"), cyan(fmt.Sprintf("export PATH=\"%s:$PATH\"", dir)))
	}
	fmt.Fprintln(os.Stderr)
}

func setupCmd() *cobra.Command {
	var noClaude bool
	cmd := &cobra.Command{
		Use:     "setup",
		GroupID: "admin",
		Short:   "Get ready in a minute: connect GitHub and Claude, set up your agents, start a sandbox",
		Long:    "Walks you through everything båt needs, skipping what is already done: connect GitHub, sign in to Claude, add the båt MCP server and skills to the coding agents on this machine, and start your first sandbox. Run it again at any time.",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := mustClient()
			if err != nil {
				return err
			}
			if !isTTY(os.Stdin) {
				return errors.New("bat setup asks questions, so run it in a terminal")
			}
			me, _ := c.Me(ctx)
			who := ""
			if me.Login != "" {
				who = " as @" + me.Login
			}
			fmt.Fprintf(os.Stderr, "\n%s %s\n", bold("Welcome to båt."), dim("Signed in to "+c.URL+who+"."))
			fmt.Fprintln(os.Stderr, "Three quick steps and you can run Claude Code in a cloud sandbox with bat claude.")
			pending, started := startFirstSandbox(ctx, c)

			stepTitle(1, "Connect GitHub")
			if err := setupGitHub(ctx, c, me); err != nil {
				return err
			}
			stepTitle(2, "Sign in to Claude")
			if err := setupClaude(ctx, c); err != nil {
				return err
			}
			stepTitle(3, "Teach your coding agents about båt")
			setupAgents()

			stepTitle(4, "Your sandbox")
			sb, err := waitFirstSandbox(ctx, c, pending, started)
			if err != nil {
				return err
			}
			printCheatSheet(c.URL, sb.Name)
			if noClaude {
				return nil
			}
			skip, err := askEnter(bold("Press Enter to start Claude Code in "+sb.Name+" now") + dim(", or s to stop here: "))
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
