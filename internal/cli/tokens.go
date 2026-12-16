package cli

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/client"
)

func tokensCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "tokens",
		Aliases: []string{"token"},
		GroupID: "admin",
		Short:   "Manage your API tokens and sign out everywhere",
	}
	lsCmd := &cobra.Command{
		Use:     "ls",
		Aliases: []string{"list"},
		Short:   "List your API tokens with when they were last used",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			tokens, err := c.ListAPITokens(cmd.Context())
			if err != nil {
				return err
			}
			return output(tokens, func() {
				rows := [][]string{}
				for _, t := range tokens {
					last := dim("never")
					if t.LastUsedAt != nil {
						last = ago(*t.LastUsedAt)
					}
					expires := dim("never")
					if t.ExpiresAt != nil {
						expires = until(*t.ExpiresAt)
					}
					rows = append(rows, []string{t.ID, bold(t.Name), dim(t.Prefix + "…"), ago(t.CreatedAt), last, expires})
				}
				table([]string{"id", "name", "token", "created", "last used", "expires"}, rows)
			})
		},
	}
	var expiresIn string
	createCmd := &cobra.Command{
		Use:     "create <name>",
		Short:   "Make an API token for a script or CI; it is printed only once",
		Example: "  ent tokens create ci --expires 90d",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			t, err := c.CreateAPIToken(cmd.Context(), api.CreateAPITokenRequest{Name: args[0], ExpiresIn: expiresIn})
			if err != nil {
				return err
			}
			return output(t, func() {
				if t.ExpiresAt != nil {
					success("created token %s, expires %s", bold(t.Name), t.ExpiresAt.Local().Format("2 Jan 2006 15:04"))
				} else {
					success("created token %s", bold(t.Name))
				}
				fmt.Println(t.Token)
			})
		},
	}
	createCmd.Flags().StringVar(&expiresIn, "expires", "", "stop working after this long, such as 12h, 30d or 365d (default never)")
	revokeCmd := &cobra.Command{
		Use:     "revoke <id>",
		Aliases: []string{"rm"},
		Short:   "Revoke one API token",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			if err := c.DeleteAPIToken(cmd.Context(), args[0]); err != nil {
				return err
			}
			success("revoked %s", bold(args[0]))
			return nil
		},
	}
	var keepThis bool
	everywhereCmd := &cobra.Command{
		Use:   "revoke-all",
		Short: "Sign out everywhere: every browser, app and API token",
		Long:  "Signs you out of every browser and app, turns off notifications on every device and revokes all your API tokens and connected apps, this CLI's token included unless --keep-this is given. Your sandboxes and Claude sessions keep running.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			result, err := c.SignOutEverywhere(cmd.Context(), keepThis)
			if err != nil {
				return err
			}
			if cfg, err := client.LoadConfig(); err == nil && !keepThis && cfg.Token != "" {
				cfg.Token = ""
				client.SaveConfig(cfg)
			}
			return output(result, func() {
				success("signed out of %s and revoked %s", plural(result.EndedSessions, "browser"), plural(result.RevokedTokens, "API token"))
				if !keepThis {
					fmt.Println(dim("  This CLI is signed out too: run ent login to sign in again."))
				}
			})
		},
	}
	everywhereCmd.Flags().BoolVar(&keepThis, "keep-this", false, "keep the token this CLI uses")
	cmd.AddCommand(lsCmd, createCmd, revokeCmd, everywhereCmd)
	return cmd
}

func until(t time.Time) string {
	d := time.Until(t)
	switch {
	case d <= 0:
		return "expired"
	case d < time.Hour:
		return fmt.Sprintf("in %dm", int(d.Minutes())+1)
	case d < 48*time.Hour:
		return fmt.Sprintf("in %dh", int(d.Hours()))
	default:
		return fmt.Sprintf("in %dd", int(d.Hours()/24))
	}
}
