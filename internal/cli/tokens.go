package cli

import (
	"fmt"
	"slices"
	"strings"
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
					rows = append(rows, []string{t.ID, bold(t.Name), dim(t.Prefix + "…"), tokenAccess(t), tokenReach(t), ago(t.CreatedAt), last, expires})
				}
				table([]string{"id", "name", "token", "access", "sandboxes", "created", "last used", "expires"}, rows)
			})
		},
	}
	var expiresIn string
	var readOnly, isolated bool
	var sandboxes, permissions []string
	createCmd := &cobra.Command{
		Use:     "create <name>",
		Short:   "Make an API token for a script or CI; it is printed only once",
		Long:    tokenCreateHelp(),
		Example: "  ent tokens create ci --isolated --permission sandboxes:write,sandboxes:exec --expires 90d\n  ent tokens create deploy --sandbox web --permission sandboxes:exec\n  ent tokens create watcher --permission sessions:read\n  ent tokens create dashboard --read-only",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			t, err := c.CreateAPIToken(cmd.Context(), api.CreateAPITokenRequest{Name: args[0], ExpiresIn: expiresIn, ReadOnly: readOnly, Permissions: splitList(strings.Join(permissions, ",")), Limited: isolated, Sandboxes: sandboxes})
			if err != nil {
				return err
			}
			return output(t, func() {
				if t.ExpiresAt != nil {
					success("created token %s (%s, sandboxes: %s), expires %s", bold(t.Name), tokenAccess(t), tokenReach(t), t.ExpiresAt.Local().Format("2 Jan 2006 15:04"))
				} else {
					success("created token %s (%s, sandboxes: %s)", bold(t.Name), tokenAccess(t), tokenReach(t))
				}
				fmt.Println(t.Token)
			})
		},
	}
	createCmd.Flags().StringVar(&expiresIn, "expires", "", "stop working after this long, such as 12h, 30d or 365d (default never)")
	createCmd.Flags().StringArrayVarP(&permissions, "permission", "p", nil, "grant only this permission (repeatable or comma-separated); without any the token has full access")
	createCmd.Flags().BoolVar(&readOnly, "read-only", false, "grant every read permission: "+strings.Join(api.ReadPermissions(), ", "))
	createCmd.Flags().StringArrayVar(&sandboxes, "sandbox", nil, "reach only this sandbox and the ones the token creates (repeatable)")
	createCmd.Flags().BoolVar(&isolated, "isolated", false, "reach only the sandboxes the token creates itself")
	revokeCmd := &cobra.Command{
		Use:     "revoke <id-or-name>",
		Aliases: []string{"rm"},
		Short:   "Revoke one API token",
		Example: "  ent tokens revoke ci\n  ent tokens revoke h5863k8qei",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			tokens, err := c.ListAPITokens(cmd.Context())
			if err != nil {
				return err
			}
			token, err := tokenNamed(tokens, args[0])
			if err != nil {
				return err
			}
			if err := c.DeleteAPIToken(cmd.Context(), token.ID); err != nil {
				return err
			}
			success("revoked %s", bold(token.Name))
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

func tokenCreateHelp() string {
	var b strings.Builder
	b.WriteString("Make an API token for a script or CI; it is printed only once.\n\nWithout --permission a token can do everything you can. Grant only what it needs:\n\n")
	for _, p := range api.TokenPermissions {
		fmt.Fprintf(&b, "  %-17s %s\n", p.Name, p.Description)
	}
	b.WriteString("\nA write permission includes its read, and every sandbox and session permission includes sandboxes:read. Account settings, environment variables, saved logins, apps and tokens stay with full-access tokens.\n\nLimit where it reaches with --sandbox (only the sandboxes you name, plus the ones it creates) or --isolated (only the ones it creates). Such tokens can read the routine runs in their sandboxes with routines:read, but never create, change or run routines.\n\nTokens with limited permissions or sandboxes never carry admin rights, and admin sandboxes are out of their reach.")
	return b.String()
}

func tokenAccess(t api.APIToken) string {
	switch {
	case t.Connector:
		return "connected app"
	case len(t.Permissions) == 0:
		return "full"
	case slices.Equal(t.Permissions, api.ReadPermissions()):
		return "read-only"
	}
	return strings.Join(t.Permissions, " ")
}

func canCreateSandboxes(t api.APIToken) bool {
	return len(t.Permissions) == 0 || slices.Contains(t.Permissions, api.PermSandboxesWrite)
}

func tokenReach(t api.APIToken) string {
	if !t.Limited {
		return "all"
	}
	var granted []string
	created := 0
	for _, sb := range t.Sandboxes {
		if sb.Created {
			created++
		} else {
			granted = append(granted, sb.Name)
		}
	}
	if !canCreateSandboxes(t) {
		return strings.Join(granted, ", ")
	}
	reach := "its own"
	if len(granted) > 0 {
		reach = strings.Join(granted, ", ") + " + its own"
	}
	if created > 0 {
		reach += fmt.Sprintf(" (%d)", created)
	}
	return reach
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

func tokenNamed(tokens []api.APIToken, idOrName string) (api.APIToken, error) {
	var named []api.APIToken
	for _, t := range tokens {
		if t.ID == idOrName {
			return t, nil
		}
		if t.Name == idOrName {
			named = append(named, t)
		}
	}
	switch len(named) {
	case 0:
		return api.APIToken{}, fmt.Errorf("no API token has the id or name %q: ent tokens ls lists yours", idOrName)
	case 1:
		return named[0], nil
	}
	ids := make([]string, len(named))
	for i, t := range named {
		ids[i] = t.ID
	}
	return api.APIToken{}, fmt.Errorf("%d tokens are named %s: revoke one by its id (%s)", len(named), idOrName, strings.Join(ids, ", "))
}
