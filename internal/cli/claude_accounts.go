package cli

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/client"
)

func claudeConfigCmd() *cobra.Command {
	var paste, setupToken, use bool
	var label string
	cmd := &cobra.Command{
		Use:   "claude [token]",
		Short: "Sign sandboxes in to your Claude subscriptions and switch between them",
		Long: "Opens claude.ai in your browser so you can approve access with a Claude account, then asks for the code Claude shows you.\n" +
			"The server keeps a one-year token for every account you add. Sandboxes get the active account as their Claude Code login (~/.claude/.credentials.json), so Claude Code is signed in to that Pro/Max subscription.\n" +
			"Add as many accounts as you like, see their usage with 'bat config claude ls' and switch with 'bat config claude use'.\n" +
			"You can also pass a token from 'claude setup-token' directly.",
		Example: "  bat config claude\n  bat config claude --label work --use\n  bat config claude --paste\n  bat config claude sk-ant-oat01-…\n  bat config claude ls\n  bat config claude use work",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			token := ""
			switch {
			case len(args) == 1:
				token = args[0]
			case setupToken:
				if !hasClaude() {
					return errors.New("Claude Code is not installed on this machine; run 'bat config claude' without --setup-token")
				}
				info("running 'claude setup-token' (sign in with the account to add)")
				if token, err = runSetupToken(); err != nil {
					return fmt.Errorf("%w; run it yourself and pass the token: bat config claude <token>", err)
				}
			case !paste:
				return claudeBrowserLogin(cmd.Context(), c, use)
			default:
				if token, err = readSecret("Paste the token from 'claude setup-token': "); err != nil {
					return err
				}
			}
			integ, err := c.SetClaudeToken(cmd.Context(), api.SetClaudeRequest{Token: token, Label: label, Activate: use})
			if err != nil {
				return err
			}
			return reportClaudeAdded(cmd.Context(), c, integ)
		},
	}
	cmd.Flags().BoolVar(&paste, "paste", false, "paste a token from 'claude setup-token' instead of signing in through the browser")
	cmd.Flags().BoolVar(&setupToken, "setup-token", false, "run 'claude setup-token' locally and upload the token it prints")
	cmd.Flags().BoolVar(&use, "use", false, "make the added account the one sandboxes use")
	cmd.Flags().StringVar(&label, "label", "", "a name for the account, such as work or personal")
	cmd.AddCommand(claudeListCmd(), claudeUseCmd(), claudeRenameCmd(), claudeRemoveCmd())
	return cmd
}

func claudeListCmd() *cobra.Command {
	var refresh, noUsage bool
	cmd := &cobra.Command{
		Use:     "ls",
		Aliases: []string{"list", "usage"},
		Short:   "List Claude accounts with their current usage and limits",
		Long:    "Shows every Claude account the server holds, which one sandboxes use, and how much of each account's 5-hour session and weekly limits is used, with when they reset.\nUsage is cached on the server for two minutes; pass --refresh to ask Claude again.",
		Example: "  bat config claude ls\n  bat config claude usage --refresh",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			accounts, err := c.ClaudeAccounts(cmd.Context(), !noUsage, refresh)
			if err != nil {
				return err
			}
			if wantJSON() {
				printJSON(accounts)
				return nil
			}
			printClaudeAccounts(accounts)
			return nil
		},
	}
	cmd.Flags().BoolVar(&refresh, "refresh", false, "fetch fresh usage from Claude instead of the cached numbers")
	cmd.Flags().BoolVar(&noUsage, "no-usage", false, "list accounts without asking Claude for usage")
	return cmd
}

func claudeUseCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "use <account>",
		Aliases: []string{"switch"},
		Short:   "Switch sandboxes to another Claude account",
		Long:    "Makes the account the one every sandbox is signed in to. Running sandboxes get it right away, and Claude Code sessions that are already running switch on their next message. A sandbox where you ran /login yourself keeps that login.\nName the account by its number in 'bat config claude ls', its label, its email or its id.",
		Example: "  bat config claude use 2\n  bat config claude use work",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			acct, err := findClaudeAccount(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}
			if _, err := c.ActivateClaudeAccount(cmd.Context(), acct.ID); err != nil {
				return err
			}
			success("sandboxes now use %s; running sandboxes are being updated", bold(claudeAccountName(acct)))
			info("running Claude Code sessions switch on their next message")
			return nil
		},
	}
}

func claudeRenameCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "rename <account> <label>",
		Short:   "Give a Claude account a label",
		Example: "  bat config claude rename 2 work",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			acct, err := findClaudeAccount(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}
			if _, err := c.RenameClaudeAccount(cmd.Context(), acct.ID, args[1]); err != nil {
				return err
			}
			success("renamed %s to %s", claudeAccountName(acct), bold(args[1]))
			return nil
		},
	}
}

func claudeRemoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "rm <account>",
		Aliases: []string{"remove"},
		Short:   "Remove a Claude account from the server",
		Long:    "Forgets the account's token. If it was the active account, sandboxes switch to the next account, or are signed out of Claude Code if it was the last one.",
		Example: "  bat config claude rm 2",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			acct, err := findClaudeAccount(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}
			rest, err := c.RemoveClaudeAccount(cmd.Context(), acct.ID)
			if err != nil {
				return err
			}
			success("removed %s", claudeAccountName(acct))
			if acct.Active {
				for _, a := range rest {
					if a.Active {
						info("sandboxes now use %s", bold(claudeAccountName(a)))
					}
				}
				if len(rest) == 0 {
					info("no Claude accounts left; new sandboxes will not be signed in to Claude Code")
				}
			}
			return nil
		},
	}
}

func findClaudeAccount(ctx context.Context, c *client.Client, ref string) (api.ClaudeAccount, error) {
	accounts, err := c.ClaudeAccounts(ctx, false, false)
	if err != nil {
		return api.ClaudeAccount{}, err
	}
	if n, err := strconv.Atoi(ref); err == nil && n >= 1 && n <= len(accounts) {
		return accounts[n-1], nil
	}
	var matches []api.ClaudeAccount
	for _, a := range accounts {
		if a.ID == ref {
			return a, nil
		}
		if strings.EqualFold(a.Label, ref) || strings.EqualFold(a.Account, ref) || (a.Account != "" && strings.HasPrefix(strings.ToLower(a.Account), strings.ToLower(ref)+"@")) {
			matches = append(matches, a)
		}
	}
	if len(matches) == 0 {
		needle := strings.ToLower(ref)
		for _, a := range accounts {
			if strings.Contains(strings.ToLower(a.Label), needle) || strings.Contains(strings.ToLower(a.Account), needle) {
				matches = append(matches, a)
			}
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return api.ClaudeAccount{}, fmt.Errorf("no Claude account matches %q; see 'bat config claude ls'", ref)
	default:
		return api.ClaudeAccount{}, fmt.Errorf("%q matches more than one Claude account; use its number from 'bat config claude ls'", ref)
	}
}

func claudeAccountName(a api.ClaudeAccount) string {
	switch {
	case a.Label != "" && a.Account != "":
		return a.Label + " (" + a.Account + ")"
	case a.Label != "":
		return a.Label
	case a.Account != "":
		return a.Account
	default:
		return a.Hint
	}
}

func printClaudeAccounts(accounts []api.ClaudeAccount) {
	if len(accounts) == 0 {
		fmt.Println("No Claude accounts yet. Add one with 'bat config claude'.")
		return
	}
	for i, a := range accounts {
		marker := "  "
		name := claudeAccountName(a)
		if a.Active {
			marker = green("● ")
			name = bold(name) + green("  in use")
		}
		fmt.Printf("%s%s %s\n", marker, dim(strconv.Itoa(i+1)+"."), name)
		if a.Usage == nil {
			continue
		}
		if a.Usage.Error != "" {
			fmt.Printf("     %s\n", yellow(a.Usage.Error))
		}
		width := 0
		for _, w := range a.Usage.Windows {
			width = max(width, len(w.Label))
		}
		for _, w := range a.Usage.Windows {
			reset := ""
			if w.ResetsAt != nil {
				reset = dim("resets " + untilText(*w.ResetsAt))
			}
			fmt.Printf("     %-*s  %s %s  %s\n", width, w.Label, usageBar(w.Utilization, 20), usagePercent(w.Utilization), reset)
		}
		if a.Usage.Status == "rejected" {
			fmt.Printf("     %s\n", red("limit reached; switch with 'bat config claude use <account>'"))
		}
	}
	fmt.Println()
	fmt.Println(dim("Switch with 'bat config claude use <number>'. Add another with 'bat config claude'."))
}

func usageBar(percent float64, width int) string {
	filled := int(math.Round(math.Min(math.Max(percent, 0), 100) / 100 * float64(width)))
	return usageColor(percent, strings.Repeat("█", filled)) + dim(strings.Repeat("░", width-filled))
}

func usageColor(percent float64, s string) string {
	switch {
	case percent >= 90:
		return red(s)
	case percent >= 70:
		return yellow(s)
	default:
		return s
	}
}

func usagePercent(percent float64) string {
	return usageColor(percent, fmt.Sprintf("%3.0f%%", percent))
}

func untilText(t time.Time) string {
	d := time.Until(t)
	if d <= 0 {
		return "now"
	}
	local := t.Local()
	clock := local.Format("15:04")
	if d >= 24*time.Hour {
		clock = local.Format("Mon 2 Jan 15:04")
	}
	hours := int(d.Hours())
	minutes := int(d.Minutes()) % 60
	switch {
	case hours >= 24:
		return fmt.Sprintf("in %dd %dh (%s)", hours/24, hours%24, clock)
	case hours > 0:
		return fmt.Sprintf("in %dh %dm (%s)", hours, minutes, clock)
	default:
		return fmt.Sprintf("in %dm (%s)", max(minutes, 1), clock)
	}
}

func claudeBrowserLogin(ctx context.Context, c *client.Client, use bool) error {
	start, err := c.StartClaudeLogin(ctx)
	if err != nil {
		return err
	}
	info("sign in with the Claude account to add, then approve access")
	if openBrowser(start.URL) != nil || !isTTY(os.Stdout) {
		fmt.Printf("\n  %s\n\n", start.URL)
	} else {
		fmt.Printf("  %s\n\n", dim("If the browser did not open: "+start.URL))
	}
	code, err := readSecret("Paste the code Claude shows you: ")
	if err != nil {
		return err
	}
	if code == "" {
		return errors.New("no code entered")
	}
	integ, err := c.CompleteClaudeLogin(ctx, api.ClaudeLoginComplete{State: start.State, Code: code, Activate: use})
	if err != nil {
		return err
	}
	return reportClaudeAdded(ctx, c, integ)
}

func reportClaudeAdded(ctx context.Context, c *client.Client, integ api.ClaudeIntegration) error {
	accounts, err := c.ClaudeAccounts(ctx, false, false)
	if err != nil {
		return err
	}
	name := firstNonEmpty(integ.Label, integ.Account, integ.Hint)
	for i, a := range accounts {
		if a.ID != integ.ID {
			continue
		}
		if a.Active {
			success("Claude Code signed in as %s; running sandboxes are being updated", bold(name))
		} else {
			success("added %s as Claude account %d", bold(name), i+1)
			info("sandboxes keep using the active account; switch with 'bat config claude use %d'", i+1)
		}
		return nil
	}
	success("Claude account %s saved", bold(name))
	return nil
}
