package cli

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/client"
)

type quotaFlags struct {
	cpus     int
	memoryGB int
	diskGB   int
}

func (q *quotaFlags) register(cmd *cobra.Command, defaults api.Quota) {
	cmd.Flags().IntVar(&q.cpus, "cpus", defaults.CPUs, "vCPUs the user's running sandboxes may use together (0 = no limit)")
	cmd.Flags().IntVar(&q.memoryGB, "memory", defaults.MemoryMB/1024, "GB of memory the user's running sandboxes may use together (0 = no limit)")
	cmd.Flags().IntVar(&q.diskGB, "disk", defaults.DiskGB, "GB of disk all of the user's sandboxes may use together (0 = no limit)")
}

func (q quotaFlags) quota() api.Quota {
	return api.Quota{CPUs: q.cpus, MemoryMB: q.memoryGB * 1024, DiskGB: q.diskGB}
}

func limit(used, quota int, show func(int) string, unit string) string {
	if quota == 0 {
		return show(used) + unit + dim(" / no limit")
	}
	return show(used) + "/" + show(quota) + unit
}

func findUser(ctx context.Context, c *client.Client, login string) (api.User, error) {
	users, err := c.ListUsers(ctx)
	if err != nil {
		return api.User{}, err
	}
	login = strings.TrimPrefix(login, "@")
	for _, u := range users {
		if strings.EqualFold(u.Login, login) || u.ID == login {
			return u, nil
		}
	}
	return api.User{}, fmt.Errorf("no user called %s; see ent users ls", login)
}

func usersCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "users",
		Aliases: []string{"user"},
		GroupID: "admin",
		Short:   "Manage who can sign in and their quotas (admin only)",
	}
	lsCmd := &cobra.Command{
		Use:     "ls",
		Aliases: []string{"list"},
		Short:   "List users with their usage and quotas",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			users, err := c.ListUsers(cmd.Context())
			if err != nil {
				return err
			}
			return output(users, func() {
				rows := [][]string{}
				for _, u := range users {
					role := "member"
					switch {
					case u.Admin:
						role = "admin"
					case u.LastLoginAt == nil:
						role = "invited"
					}
					last := dim("never")
					if u.LastLoginAt != nil {
						last = ago(*u.LastLoginAt)
					}
					rows = append(rows, []string{bold(u.Login), role, limit(u.Usage.CPUs, u.Quota.CPUs, strconv.Itoa, ""), limit(u.Usage.MemoryMB, u.Quota.MemoryMB, gb, "G"), limit(u.Usage.DiskGB, u.Quota.DiskGB, strconv.Itoa, "G"), fmt.Sprint(u.Usage.Sandboxes), last})
				}
				table([]string{"user", "role", "vcpu", "memory", "disk", "sandboxes", "last sign-in"}, rows)
			})
		},
	}
	var addQuota quotaFlags
	addCmd := &cobra.Command{
		Use:     "add <github-username>",
		Short:   "Let a GitHub account sign in",
		Long:    "Lets a GitHub account sign in. Without --cpus, --memory or --disk they get the server's default quota: its --default-quota when set, else 8 vCPU, 16 GB of memory and 200 GB of disk.",
		Example: "  ent users add octocat\n  ent users add octocat --cpus 4 --memory 8 --disk 100",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			req := api.AddUserRequest{Login: args[0]}
			if cmd.Flags().Changed("cpus") || cmd.Flags().Changed("memory") || cmd.Flags().Changed("disk") {
				quota := addQuota.quota()
				req.Quota = &quota
			}
			u, err := c.AddUser(cmd.Context(), req)
			if err != nil {
				return err
			}
			return output(u, func() {
				success("%s can now sign in with GitHub", bold(u.Login))
				printSetupCommand(c.URL, u.Login)
			})
		},
	}
	addQuota.register(addCmd, api.InviteQuota)
	var setQuota quotaFlags
	quotaCmd := &cobra.Command{
		Use:               "quota <github-username>",
		Short:             "Change a user's quota",
		Example:           "  ent users quota octocat --cpus 16 --memory 32 --disk 400",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeUser,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			u, err := findUser(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}
			q := u.Quota
			if cmd.Flags().Changed("cpus") {
				q.CPUs = setQuota.cpus
			}
			if cmd.Flags().Changed("memory") {
				q.MemoryMB = setQuota.memoryGB * 1024
			}
			if cmd.Flags().Changed("disk") {
				q.DiskGB = setQuota.diskGB
			}
			u, err = c.UpdateUser(cmd.Context(), u.ID, api.UpdateUserRequest{Quota: &q})
			if err != nil {
				return err
			}
			return output(u, func() { success("updated the quota of %s", bold(u.Login)) })
		},
	}
	setQuota.register(quotaCmd, api.Quota{})
	var yes bool
	rmCmd := &cobra.Command{
		Use:               "rm <github-username>",
		Short:             "Remove a user and delete all of their sandboxes",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeUser,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			u, err := findUser(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}
			if err := confirm(yes, fmt.Sprintf("Remove %s and delete their %d sandboxes?", u.Login, u.Usage.Sandboxes)); err != nil {
				return err
			}
			if err := c.DeleteUser(cmd.Context(), u.ID); err != nil {
				return err
			}
			return output(map[string]string{"deleted": u.Login}, func() { success("removed %s", u.Login) })
		},
	}
	rmCmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	cmd.AddCommand(lsCmd, addCmd, quotaCmd, rmCmd)
	return cmd
}

func printSetupCommand(baseURL, login string) {
	fmt.Fprintf(os.Stderr, "\nSend %s this command. It installs ent and walks them through signing in with GitHub:\n\n", bold("@"+login))
	fmt.Println("  " + cyan("curl -fsSL "+baseURL+"/install-cli.sh | sh"))
	fmt.Fprintf(os.Stderr, "\n%s\n\n", dim("On Windows, in PowerShell:"))
	fmt.Println("  " + cyan("irm "+baseURL+"/install-cli.ps1 | iex"))
	fmt.Println()
}
