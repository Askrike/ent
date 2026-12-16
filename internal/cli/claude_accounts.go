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

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/client"
)

func claudeConfigCmd() *cobra.Command {
	var paste, setupToken, use bool
	var label string
	cmd := &cobra.Command{
		Use:   "claude [token]",
		Short: "Sign sandboxes in to your Claude subscriptions and switch between them",
		Long: "Opens claude.ai in your browser so you can approve access with a Claude account, then asks for the code Claude shows you.\n" +
			"The server keeps a one-year token for every account you add. Sandboxes get the active account as their Claude Code login (~/.claude/.credentials.json), so Claude Code is signed in to that Pro/Max subscription.\n" +
			"Add as many accounts as you like, see their usage with 'ent config claude ls' and switch with 'ent config claude use'.\n" +
			"You can also pass a token from 'claude setup-token' directly.",
		Example: "  ent config claude\n  ent config claude --label work --use\n  ent config claude --paste\n  ent config claude sk-ant-oat01-…\n  ent config claude ls\n  ent config claude use work",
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
					return errors.New("claude is not installed on this machine; run 'ent config claude' without --setup-token")
				}
				info("running 'claude setup-token' (sign in with the account to add)")
				if token, err = runSetupToken(); err != nil {
					return fmt.Errorf("%w; run it yourself and pass the token: ent config claude <token>", err)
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
	cmd.AddCommand(claudeListCmd(), claudeUseCmd(), claudeAutoSwitchCmd(), claudeMoveCmd(), claudeRenameCmd(), claudeRemoveCmd())
	return cmd
}

func claudeListCmd() *cobra.Command {
	var refresh, noUsage bool
	cmd := &cobra.Command{
		Use:     "ls",
		Aliases: []string{"list", "usage"},
		Short:   "List Claude accounts with their current usage and limits",
		Long:    "Shows every Claude account the server holds, which one sandboxes use, and how much of each account's 5-hour session and weekly limits is used, with when they reset.\nUsage is cached on the server for two minutes; pass --refresh to ask Claude again.",
		Example: "  ent config claude ls\n  ent config claude usage --refresh",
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
		Long:    "Makes the account the one every sandbox is signed in to. Running sandboxes get it right away, and Claude Code sessions that are already running switch on their next message. A sandbox where you ran /login yourself keeps that login.\nName the account by its number in 'ent config claude ls', its label, its email or its id.",
		Example: "  ent config claude use 2\n  ent config claude use work",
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

func claudeAutoSwitchCmd() *cobra.Command {
	return &cobra.Command{
		Use:       "auto-switch [on|off]",
		Aliases:   []string{"autoswitch", "balance"},
		Short:     "Switch Claude accounts automatically before one runs out",
		Long:      "With auto-switch on, the server watches the usage of the account in use while you have a running sandbox. When any of its limits passes 90%, or Claude stops accepting it, sandboxes move to the next account in the list that still has room (wrapping round to the top; reorder with 'ent config claude move'), as if you had run 'ent config claude use'. It needs at least two accounts.\nWithout an argument, shows whether it is on and the last automatic switch.",
		Example:   "  ent config claude auto-switch on\n  ent config claude auto-switch",
		Args:      cobra.MaximumNArgs(1),
		ValidArgs: []string{"on", "off"},
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			if len(args) == 0 {
				integ, err := c.Integrations(cmd.Context())
				if err != nil {
					return err
				}
				return reportClaudeAutoSwitch(cmd.Context(), c, integ.ClaudeSwitch)
			}
			enabled := args[0] == "on"
			if !enabled && args[0] != "off" {
				return errors.New("use 'on' or 'off'")
			}
			settings, err := c.SetClaudeAutoSwitch(cmd.Context(), enabled)
			if err != nil {
				return err
			}
			if !enabled {
				return output(settings, func() { success("auto-switch is off; sandboxes stay on the account you choose") })
			}
			if !wantJSON() {
				success("auto-switch is on; sandboxes move to another account when the one in use passes 90%% of a limit")
			}
			return reportClaudeAutoSwitch(cmd.Context(), c, settings)
		},
	}
}

func reportClaudeAutoSwitch(ctx context.Context, c *client.Client, settings api.ClaudeAutoSwitch) error {
	if wantJSON() {
		printJSON(settings)
		return nil
	}
	accounts, err := c.ClaudeAccounts(ctx, false, false)
	if err != nil {
		return err
	}
	if settings.Enabled && len(accounts) < 2 {
		info("add another account with 'ent config claude' so there is one to switch to")
	}
	if !settings.Enabled {
		fmt.Println("Auto-switch is off. Turn it on with 'ent config claude auto-switch on'.")
	} else if len(accounts) >= 2 {
		fmt.Println("Auto-switch is on.")
	}
	if last := settings.LastSwitch; last != nil {
		name := func(id string) string {
			for _, a := range accounts {
				if a.ID == id {
					return claudeAccountName(a)
				}
			}
			return id
		}
		fmt.Printf("Last switch %s: %s to %s, because %s.\n", dim(last.At.Local().Format("Mon 2 Jan 15:04")), name(last.From), bold(name(last.To)), last.Reason)
	}
	return nil
}

func claudeRenameCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "rename <account> <label>",
		Short:   "Give a Claude account a label",
		Example: "  ent config claude rename 2 work",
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

func claudeMoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "move <account> <position>",
		Aliases: []string{"mv"},
		Short:   "Move a Claude account to another place in the list",
		Long:    "Auto-switch goes down the list in order: when the account in use runs low, sandboxes move to the next account below it that still has room, wrapping round to the top. Moving accounts sets that order.",
		Example: "  ent config claude move work 1",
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
			position, err := strconv.Atoi(args[1])
			if err != nil || position < 1 {
				return fmt.Errorf("position must be a number from 1, got %q", args[1])
			}
			accounts, err := c.MoveClaudeAccount(cmd.Context(), acct.ID, position)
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
}

func claudeRemoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "rm <account>",
		Aliases: []string{"remove"},
		Short:   "Remove a Claude account from the server",
		Long:    "Forgets the account's token. If it was the active account, sandboxes switch to the next account, or are signed out of Claude Code if it was the last one.",
		Example: "  ent config claude rm 2",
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
		return api.ClaudeAccount{}, fmt.Errorf("no Claude account matches %q; see 'ent config claude ls'", ref)
	default:
		return api.ClaudeAccount{}, fmt.Errorf("%q matches more than one Claude account; use its number from 'ent config claude ls'", ref)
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
		fmt.Println("No Claude accounts yet. Add one with 'ent config claude'.")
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
			fmt.Printf("     %s\n", red("limit reached; switch with 'ent config claude use <account>'"))
		}
	}
	fmt.Println()
	fmt.Println(dim("Switch with 'ent config claude use <number>', or let ent do it in list order with 'ent config claude auto-switch on'; reorder with 'ent config claude move'. Add another with 'ent config claude'."))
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
			info("sandboxes keep using the active account; switch with 'ent config claude use %d'", i+1)
		}
		return nil
	}
	success("Claude account %s saved", bold(name))
	return nil
}
