package cli

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/client"
)

func consoleCmd() *cobra.Command {
	sandboxAdmin := adminCmd()
	cmd := &cobra.Command{
		Use:               "admin",
		GroupID:           "admin",
		Short:             "Look after users, suspensions and the audit log (admin only)",
		Long:              "Look after the people using this server: users, suspensions and the audit log (admin only).\n\nent admin <sandbox> on|off makes a sandbox an admin sandbox: " + sandboxAdmin.Long,
		Example:           "  ent admin users list --status suspended\n  ent admin audit --since 7d\n  ent admin my-sandbox on",
		ValidArgsFunction: completeSandboxThenOnOff,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 || len(args) == 2 && (args[1] == "on" || args[1] == "off") {
				return nil
			}
			return unknownSubcommand(cmd, args[0])
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return cmd.Help()
			}
			return sandboxAdmin.RunE(cmd, args)
		},
	}
	cmd.AddCommand(consoleUsersCmd(), auditCmd())
	return cmd
}

func findAdminUser(ctx context.Context, c *client.Client, login string) (api.AdminUser, error) {
	login = strings.TrimPrefix(strings.TrimSpace(login), "@")
	page, err := c.AdminUsers(ctx, url.Values{"q": {login}, "limit": {"200"}})
	if err != nil {
		return api.AdminUser{}, err
	}
	for _, u := range page.Users {
		if strings.EqualFold(u.Login, login) || u.ID == login {
			return u, nil
		}
	}
	return api.AdminUser{}, fmt.Errorf("no user called %s; see ent admin users list", login)
}

func statusText(s api.UserStatus) string {
	switch s {
	case api.UserSuspended:
		return red(string(s))
	case api.UserInvited:
		return yellow(string(s))
	}
	return string(s)
}

func hours(h float64) string {
	if h < 10 {
		return strconv.FormatFloat(h, 'f', 1, 64)
	}
	return strconv.FormatFloat(h, 'f', 0, 64)
}

func consoleUsersCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "users",
		Aliases: []string{"user"},
		Short:   "Find, inspect, promote and suspend users",
	}
	var search, status, sortBy string
	var limit, page int
	listCmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List users, newest first",
		Example: "  ent admin users list --status suspended\n  ent admin users list --sort hours --limit 20\n  ent admin users list --search octo",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			q := url.Values{"limit": {strconv.Itoa(limit)}, "offset": {strconv.Itoa(max(page-1, 0) * limit)}}
			for key, value := range map[string]string{"q": search, "status": status, "sort": sortBy} {
				if value != "" {
					q.Set(key, value)
				}
			}
			out, err := c.AdminUsers(cmd.Context(), q)
			if err != nil {
				return err
			}
			return output(out, func() {
				if len(out.Users) == 0 {
					if search != "" || status != "" {
						fmt.Println(dim("Nobody matches these filters."))
					} else {
						fmt.Println(dim(fmt.Sprintf("Page %d is past the end: %d users in all.", page, out.Total)))
					}
					return
				}
				rows := [][]string{}
				for _, u := range out.Users {
					seen := dim("never")
					if u.LastSeenAt != nil {
						seen = ago(*u.LastSeenAt)
					}
					rows = append(rows, []string{bold(u.Login), statusText(u.Status), ago(u.CreatedAt), seen, fmt.Sprintf("%d/%d", u.Running, u.Sandboxes), hours(u.RunningHours30d)})
				}
				table([]string{"user", "status", "signed up", "last seen", "running", "hours (30d)"}, rows)
				if shown := out.Offset + len(out.Users); shown < out.Total {
					info("%d of %d users; --page %d for more", shown, out.Total, page+1)
				}
			})
		},
	}
	listCmd.Flags().StringVar(&search, "search", "", "part of a GitHub login or name")
	listCmd.Flags().StringVar(&status, "status", "", "active, invited or suspended")
	listCmd.Flags().StringVar(&sortBy, "sort", "", "created, login, seen, hours, sandboxes or running")
	listCmd.Flags().IntVar(&limit, "limit", 50, "users per page (at most 200)")
	listCmd.Flags().IntVar(&page, "page", 1, "page to show")

	showCmd := &cobra.Command{
		Use:               "show <github-username>",
		Short:             "Show a user's sandboxes, usage, sign-ins and flags",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeUser,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			found, err := findAdminUser(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}
			u, err := c.AdminUser(cmd.Context(), found.ID)
			if err != nil {
				return err
			}
			var panels []api.AdminPanel
			if u.Panels {
				panels, _ = c.AdminUserPanels(cmd.Context(), found.ID)
			}
			var pages []api.Page
			if st, err := c.Status(cmd.Context()); err == nil {
				for _, ref := range st.Pages {
					if ref.Place != "admin-user" {
						continue
					}
					if page, err := c.AdminUserPage(cmd.Context(), found.ID, ref); err == nil {
						pages = append(pages, page)
					}
				}
			}
			return output(struct {
				api.AdminUserDetail
				ExtensionPanels []api.AdminPanel `json:"extensionPanels,omitempty"`
				ExtensionPages  []api.Page       `json:"extensionPages,omitempty"`
			}{u, panels, pages}, func() {
				printAdminUser(u, panels, func() { printUserPages(pages, c.URL+"/users/"+url.PathEscape(u.ID)) })
			})
		},
	}

	var reason string
	suspendCmd := &cobra.Command{
		Use:               "suspend <github-username> --reason <text>",
		Short:             "Stop a user's sandboxes, sign them out everywhere and block them",
		Example:           "  ent admin users suspend octocat --reason \"Crypto mining is against the rules\"",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeUser,
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(reason) == "" {
				return fmt.Errorf("give a --reason; they see it when they try to sign in")
			}
			c, err := mustClient()
			if err != nil {
				return err
			}
			found, err := findAdminUser(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}
			u, err := c.SuspendUser(cmd.Context(), found.ID, reason)
			if err != nil {
				return err
			}
			return output(u, func() { success("suspended %s and stopped their sandboxes", bold(u.Login)) })
		},
	}
	suspendCmd.Flags().StringVar(&reason, "reason", "", "why, shown to them when they try to sign in")

	unsuspendCmd := &cobra.Command{
		Use:               "unsuspend <github-username>",
		Short:             "Let a suspended user sign in again",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeUser,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			found, err := findAdminUser(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}
			u, err := c.UnsuspendUser(cmd.Context(), found.ID)
			if err != nil {
				return err
			}
			return output(u, func() {
				success("%s can sign in again; their old tokens stay revoked", bold(u.Login))
			})
		},
	}
	roleCmd := func(use, short, done string, admin bool) *cobra.Command {
		return &cobra.Command{
			Use:               use + " <github-username>",
			Short:             short,
			Args:              cobra.ExactArgs(1),
			ValidArgsFunction: completeUser,
			RunE: func(cmd *cobra.Command, args []string) error {
				c, err := mustClient()
				if err != nil {
					return err
				}
				found, err := findAdminUser(cmd.Context(), c, args[0])
				if err != nil {
					return err
				}
				u, err := c.SetUserAdmin(cmd.Context(), found.ID, admin)
				if err != nil {
					return err
				}
				return output(u, func() { success("%s %s", bold(u.Login), done) })
			},
		}
	}
	promoteCmd := roleCmd("promote", "Make a user an admin of this server", "is now an admin", true)
	demoteCmd := roleCmd("demote", "Take a user's admin role away", "is no longer an admin", false)
	cmd.AddCommand(listCmd, showCmd, promoteCmd, demoteCmd, suspendCmd, unsuspendCmd)
	return cmd
}

func printAdminUser(u api.AdminUserDetail, panels []api.AdminPanel, extra ...func()) {
	fmt.Printf("%s  %s  https://github.com/%s\n", bold(u.Login), statusText(u.Status), u.Login)
	if u.Suspended() {
		fmt.Printf("suspended %s: %s\n", ago(*u.SuspendedAt), u.SuspendReason)
	}
	fmt.Printf("signed up %s", ago(u.CreatedAt))
	if u.GitHubCreatedAt != nil {
		fmt.Printf(", on GitHub since %s", u.GitHubCreatedAt.Format("2006-01-02"))
	}
	fmt.Printf(", %s running hours in 30 days\n", hours(u.RunningHours30d))
	fmt.Printf("quota: %s vCPU, %s memory, %s disk\n\n", limit(u.Usage.CPUs, u.Quota.CPUs, strconv.Itoa, ""), limit(u.Usage.MemoryMB, u.Quota.MemoryMB, gb, "G"), limit(u.Usage.DiskGB, u.Quota.DiskGB, strconv.Itoa, "G"))
	for _, p := range panels {
		fmt.Println(bold(p.Title))
		if p.Error != "" {
			fmt.Println(dim(p.Error))
		}
		width := 0
		for _, r := range p.Rows {
			width = max(width, len(r.Label))
		}
		for _, r := range p.Rows {
			fmt.Printf("  %s  %s\n", dim(fmt.Sprintf("%-*s", width, r.Label)), r.Value)
		}
		if p.Link != nil {
			fmt.Printf("%s: %s\n", p.Link.Label, p.Link.Href)
		}
		fmt.Println()
	}
	for _, print := range extra {
		print()
	}
	rows := [][]string{}
	for _, sb := range u.SandboxList {
		active := dim("never")
		if sb.LastActiveAt != nil {
			active = ago(*sb.LastActiveAt)
		}
		rows = append(rows, []string{bold(sb.Name), sandboxState(api.Sandbox{State: sb.State, WorkerOffline: sb.WorkerOffline}), sb.Size, sb.NodeName, ago(sb.CreatedAt), active})
	}
	if len(rows) > 0 {
		table([]string{"sandbox", "state", "size", "worker", "created", "last active"}, rows)
		fmt.Println()
	}
	open := u.Flags[:0:0]
	for _, f := range u.Flags {
		if f.DismissedAt == nil {
			open = append(open, f)
		}
	}
	for _, f := range open {
		fmt.Printf("%s %s: %s (%s)\n", red("flagged"), f.SandboxName, f.Reason, ago(f.LastAt))
	}
	if len(open) > 0 {
		fmt.Println()
	}
	rows = [][]string{}
	for i, in := range u.SignIns {
		if i == 5 {
			break
		}
		rows = append(rows, []string{ago(in.At), in.Method, in.IP, in.UserAgent})
	}
	if len(rows) > 0 {
		table([]string{"signed in", "how", "ip", "user agent"}, rows)
	}
}

func auditCmd() *cobra.Command {
	var actor, action, target, since string
	var limit int
	cmd := &cobra.Command{
		Use:     "audit",
		Short:   "Show what admins changed, newest first",
		Example: "  ent admin audit --since 7d\n  ent admin audit --action user.suspend\n  ent admin audit --target octocat",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			q := url.Values{"limit": {strconv.Itoa(limit)}}
			for key, value := range map[string]string{"actor": actor, "action": action, "target": target, "since": since} {
				if value != "" {
					q.Set(key, value)
				}
			}
			page, err := c.Audit(cmd.Context(), q)
			if err != nil {
				return err
			}
			return output(page, func() {
				if len(page.Entries) == 0 {
					if len(q) > 1 {
						fmt.Println(dim("No audit entries match these filters."))
					} else {
						fmt.Println(dim("No audit entries yet."))
					}
					return
				}
				rows := [][]string{}
				for _, e := range page.Entries {
					rows = append(rows, []string{ago(e.At), e.ActorLogin, bold(e.Action), firstNonBlank(e.TargetLabel, e.TargetID), detailsText(e.Details)})
				}
				table([]string{"when", "who", "action", "target", "details"}, rows)
			})
		},
	}
	cmd.Flags().StringVar(&actor, "actor", "", "only what this admin did")
	cmd.Flags().StringVar(&action, "action", "", "an action like user.suspend, or a prefix like user.")
	cmd.Flags().StringVar(&target, "target", "", "a user, sandbox or worker name or ID")
	cmd.Flags().StringVar(&since, "since", "", "a date like 2026-12-01, or a time back from now like 24h or 7d")
	cmd.Flags().IntVar(&limit, "limit", 50, "entries to show (at most 200)")
	return cmd
}

func firstNonBlank(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func detailsText(details map[string]any) string {
	keys := make([]string, 0, len(details))
	for k := range details {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%v", k, details[k]))
	}
	return strings.Join(parts, " ")
}

func printUserPages(pages []api.Page, link string) {
	for _, page := range pages {
		if len(page.Sections) == 0 {
			continue
		}
		summary := page.Sections[0]
		title := page.Title
		if summary.Note != "" {
			title += "  " + dim(summary.Note)
		}
		fmt.Println(bold(title))
		if summary.Text != "" {
			fmt.Println("  " + summary.Text)
		}
		var rows [][2]string
		for _, stat := range summary.Stats {
			value := stat.Value
			if stat.Note != "" {
				value += dim(" (" + stat.Note + ")")
			}
			rows = append(rows, [2]string{stat.Label, value})
		}
		if summary.Table != nil && len(summary.Table.Columns) == 2 {
			for _, row := range summary.Table.Rows {
				if len(row.Cells) == 2 {
					rows = append(rows, [2]string{row.Cells[0], row.Cells[1]})
				}
			}
		}
		width := 0
		for _, r := range rows {
			width = max(width, len(r[0]))
		}
		for _, r := range rows {
			fmt.Printf("  %s  %s\n", dim(fmt.Sprintf("%-*s", width, r[0])), r[1])
		}
		fmt.Printf("  %s\n\n", dim("More, and the buttons, on "+link))
	}
}
