package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/Askrike/ent/internal/mcp"
	"github.com/Askrike/ent/skills"
)

func agentCommands() []*cobra.Command {
	return []*cobra.Command{mcpCmd(), skillsCmd(), agentsCmd()}
}

func mcpCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "mcp",
		GroupID: "admin",
		Short:   "Run the Ent MCP server over stdio (for Claude Code and other agents)",
		Long:    "Exposes sandboxes as MCP tools: create, exec, read/write files, host ports, prompt Claude inside a sandbox.\nRegister it with: ent mcp install",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if isTTY(os.Stdin) {
				info("ent mcp speaks MCP over stdin and stdout for an agent to use; register it with Claude Code with %s (ctrl-c to quit)", cyan("ent mcp install"))
			}
			return mcp.Serve(cmd.Context())
		},
	}
	var scope string
	install := &cobra.Command{
		Use:   "install",
		Short: "Register the Ent MCP server with Claude Code",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			exe, err := os.Executable()
			if err != nil {
				return err
			}
			if _, err := exec.LookPath("claude"); err != nil {
				fmt.Printf("Claude Code is not on PATH. Add this MCP server manually:\n  command: %s\n  args: [\"mcp\"]\n", exe)
				return nil
			}
			c := exec.Command("claude", "mcp", "add", "--scope", scope, "bat", "--", exe, "mcp")
			c.Stdout, c.Stderr = os.Stdout, os.Stderr
			if err := c.Run(); err != nil {
				return err
			}
			success("registered the bat MCP server (%s scope)", scope)
			return nil
		},
	}
	install.Flags().StringVar(&scope, "scope", "user", "Claude Code config scope: user, project or local")
	cmd.AddCommand(install)
	return cmd
}

func skillsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "skills",
		GroupID: "admin",
		Short:   "Install agent skills that teach Claude Code how to use Ent",
	}
	var dir string
	var force bool
	install := &cobra.Command{
		Use:   "install",
		Short: "Write the Ent skills to ~/.claude/skills (or --dir)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if dir == "" {
				home, err := os.UserHomeDir()
				if err != nil {
					return err
				}
				dir = filepath.Join(home, ".claude", "skills")
			}
			removeRetiredSkills(dir)
			var written []string
			err := fs.WalkDir(skills.FS, ".", func(p string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				target := filepath.Join(dir, p)
				if _, err := os.Stat(target); err == nil && !force {
					existing, _ := os.ReadFile(target)
					fresh, _ := skills.FS.ReadFile(p)
					if string(existing) != string(fresh) {
						return fmt.Errorf("%s exists and differs; pass --force to overwrite", target)
					}
				}
				b, err := skills.FS.ReadFile(p)
				if err != nil {
					return err
				}
				if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
					return err
				}
				written = append(written, filepath.Dir(p))
				return os.WriteFile(target, b, 0o644)
			})
			if err != nil {
				return err
			}
			if len(written) == 0 {
				return errors.New("no skills embedded in this build")
			}
			return output(map[string]any{"dir": dir, "skills": written}, func() {
				for _, s := range written {
					success("%s", s)
				}
				fmt.Fprintln(os.Stderr, dim("› installed into "+dir))
			})
		},
	}
	install.Flags().StringVar(&dir, "dir", "", "skills directory (default ~/.claude/skills; use .claude/skills for a project)")
	install.Flags().BoolVar(&force, "force", false, "overwrite modified skills")
	list := &cobra.Command{
		Use:   "ls",
		Short: "List the bundled skills",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			entries, _ := fs.ReadDir(skills.FS, ".")
			var names []string
			for _, e := range entries {
				if e.IsDir() {
					names = append(names, e.Name())
				}
			}
			return output(names, func() {
				for _, n := range names {
					fmt.Println(n)
				}
			})
		},
	}
	cmd.AddCommand(install, list)
	return cmd
}
