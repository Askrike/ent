package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/Askrike/ent/internal/api"
)

func shareCommands() []*cobra.Command {
	return []*cobra.Command{shareCmd(), unshareCmd(), leaveCmd()}
}

func roleLabel(role api.SandboxRole) string {
	if role == api.RoleUse {
		return "can use"
	}
	return "can view"
}

func printMembers(sandbox string, members []api.SandboxMember) {
	if len(members) == 0 {
		fmt.Println(dim("Only you have access to " + sandbox + ". Share it with ") + cyan("ent share "+sandbox+" <github-login>"))
		return
	}
	rows := [][]string{}
	for _, m := range members {
		rows = append(rows, []string{bold(m.Login), m.Name, roleLabel(m.Role), ago(m.CreatedAt)})
	}
	table([]string{"login", "name", "access", "added"}, rows)
}

func shareCmd() *cobra.Command {
	var role string
	cmd := &cobra.Command{
		Use:     "share <sandbox> [github-login]",
		GroupID: "sandbox",
		Short:   "Share a sandbox with another person on this server, or list who has access",
		Long: "Shares one of your sandboxes with another person who uses this ent server. With --role view (the default) they can watch its desktop and Claude sessions. With --role use they can also open its terminal, use its desktop, run commands, start and message Claude sessions and open its ports.\n\n" +
			"A person who can use a sandbox gets a shell in it, so they can read everything inside it: your Settings → Environment values, your GitHub access and Claude sign-in, and anything on its disk. Share use only with people you would give those to. Nobody you share with can delete, rename, fork, move or share the sandbox, or see your saved logins.\n\n" +
			"Without a login, lists the people who have access. Take access away with ent unshare.",
		Example:           "  ent share mossy-oak\n  ent share mossy-oak octocat\n  ent share mossy-oak octocat --role use",
		Args:              cobra.RangeArgs(1, 2),
		ValidArgsFunction: completeSandbox,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			if len(args) == 1 {
				members, err := c.SandboxMembers(cmd.Context(), args[0])
				if err != nil {
					return err
				}
				return output(members, func() { printMembers(args[0], members) })
			}
			r := api.SandboxRole(role)
			if !r.Valid() {
				return fmt.Errorf("--role must be view or use, not %q", role)
			}
			members, err := c.ShareSandbox(cmd.Context(), args[0], api.ShareSandboxRequest{Login: args[1], Role: r})
			if err != nil {
				return err
			}
			return output(members, func() {
				success("%s %s %s", args[1], roleLabel(r), args[0])
				if r == api.RoleUse {
					info("they can read everything in the sandbox, including your environment variables and GitHub access")
				}
			})
		},
	}
	cmd.Flags().StringVar(&role, "role", string(api.RoleView), "view (watch the desktop and sessions) or use (terminal, desktop, commands, sessions, ports)")
	return cmd
}

func unshareCmd() *cobra.Command {
	return &cobra.Command{
		Use:               "unshare <sandbox> <github-login>",
		GroupID:           "sandbox",
		Short:             "Take away someone's access to your sandbox",
		Long:              "Takes away the access you gave someone with ent share. Their open terminals, desktops and session streams close at once. Preview links they already opened keep working for up to an hour.",
		Example:           "  ent unshare mossy-oak octocat",
		Args:              cobra.ExactArgs(2),
		ValidArgsFunction: completeSandbox,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			if err := c.UnshareSandbox(cmd.Context(), args[0], args[1]); err != nil {
				return err
			}
			return output(map[string]string{"unshared": args[1]}, func() {
				success("%s no longer has access to %s", args[1], args[0])
			})
		},
	}
}

func leaveCmd() *cobra.Command {
	return &cobra.Command{
		Use:               "leave <sandbox>",
		GroupID:           "sandbox",
		Short:             "Give up access to a sandbox someone shared with you",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeSandbox,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			if err := c.LeaveSandbox(cmd.Context(), args[0]); err != nil {
				return err
			}
			return output(map[string]string{"left": args[0]}, func() {
				success("you no longer have access to %s", args[0])
			})
		},
	}
}
