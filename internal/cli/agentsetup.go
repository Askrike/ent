package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Askrike/ent/skills"
)

type agentHarness struct {
	name      string
	detect    string
	skillsDir string
	claudeCLI bool
	jsonFile  string
	tomlFile  string
}

var agentHarnesses = []agentHarness{
	{name: "Claude Code", detect: "~/.claude", skillsDir: "~/.claude/skills", claudeCLI: true},
	{name: "Cursor", detect: "~/.cursor", skillsDir: "~/.agents/skills", jsonFile: "~/.cursor/mcp.json"},
	{name: "Gemini CLI", detect: "~/.gemini", skillsDir: "~/.agents/skills", jsonFile: "~/.gemini/settings.json"},
	{name: "Codex", detect: "~/.codex", skillsDir: "~/.agents/skills", tomlFile: "~/.codex/config.toml"},
}

type agentSetupResult struct {
	Agent string `json:"agent"`
	MCP   bool   `json:"mcp"`
	Error string `json:"error,omitempty"`
}

func batExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	if strings.Contains(exe, "go-build") {
		return "", fmt.Errorf("%s is a temporary go run build: install ent first", exe)
	}
	return exe, nil
}

func expandHome(home, p string) string {
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		return filepath.Join(home, filepath.FromSlash(rest))
	}
	return p
}

func setUpAgents() ([]agentSetupResult, []string, error) {
	exe, err := batExecutable()
	if err != nil {
		return nil, nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, nil, err
	}
	var results []agentSetupResult
	skillDirs := map[string]bool{}
	for _, h := range agentHarnesses {
		if info, err := os.Stat(expandHome(home, h.detect)); err != nil || !info.IsDir() {
			continue
		}
		var err error
		switch {
		case h.claudeCLI:
			err = addClaudeCodeServer(exe)
		case h.jsonFile != "":
			err = addJSONMCPServer(expandHome(home, h.jsonFile), exe)
		case h.tomlFile != "":
			err = addTOMLMCPServer(expandHome(home, h.tomlFile), exe)
		}
		result := agentSetupResult{Agent: h.name, MCP: err == nil}
		if err != nil {
			result.Error = err.Error()
		}
		results = append(results, result)
		skillDirs[expandHome(home, h.skillsDir)] = true
	}
	dirs := slices.Sorted(maps.Keys(skillDirs))
	for _, d := range dirs {
		if err := writeBatSkills(d); err != nil {
			return results, dirs, err
		}
	}
	return results, dirs, nil
}

func addClaudeCodeServer(exe string) error {
	if _, err := exec.LookPath("claude"); err != nil {
		return errors.New("the claude command is not on your PATH")
	}
	exec.Command("claude", "mcp", "remove", "--scope", "user", "bat").Run()
	out, err := exec.Command("claude", "mcp", "add", "--scope", "user", "bat", "--", exe, "mcp").CombinedOutput()
	if err != nil {
		return fmt.Errorf("claude mcp add: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func mcpServerEntry(exe string) map[string]any {
	return map[string]any{"command": exe, "args": []string{"mcp"}}
}

func backUpFile(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return b, os.WriteFile(path+".bak", b, 0o600)
}

func addJSONMCPServer(path, exe string) error {
	old, err := backUpFile(path)
	if err != nil {
		return err
	}
	cfg := map[string]any{}
	if len(bytes.TrimSpace(old)) > 0 {
		decoder := json.NewDecoder(bytes.NewReader(old))
		decoder.UseNumber()
		if err := decoder.Decode(&cfg); err != nil {
			return fmt.Errorf("could not read %s: %v", path, err)
		}
	}
	servers, _ := cfg["mcpServers"].(map[string]any)
	if servers == nil {
		servers = map[string]any{}
	}
	servers["bat"] = mcpServerEntry(exe)
	cfg["mcpServers"] = servers
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o600)
}

var tomlBatTable = regexp.MustCompile(`(?m)^[ \t]*\[[ \t]*mcp_servers[ \t]*\.[ \t]*("bat"|bat)[ \t]*\][ \t]*(#.*)?\r?\n(([ \t]*[^\[\s].*)?\r?\n)*`)

var tomlBatElsewhere = regexp.MustCompile(`(?m)^[ \t]*(mcp_servers[ \t]*\.[ \t]*)?("bat"|bat)[ \t]*=`)

func addTOMLMCPServer(path, exe string) error {
	old, err := backUpFile(path)
	if err != nil {
		return err
	}
	table := fmt.Sprintf("[mcp_servers.bat]\ncommand = %q\nargs = [\"mcp\"]\n", exe)
	rest := tomlBatTable.ReplaceAllString(string(old)+"\n", "")
	if tomlBatElsewhere.MatchString(rest) {
		return fmt.Errorf("%s already defines the bat MCP server in a form ent cannot edit; replace it with:\n%s", path, table)
	}
	rest = strings.TrimRight(rest, "\r\n")
	if rest != "" {
		rest += "\n\n"
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(rest+table), 0o600)
}

func batSkillNames() []string {
	entries, _ := fs.ReadDir(skills.FS, ".")
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names
}

var retiredSkillNames = []string{"bat-desktop", "bat-parallel-agents", "bat-preview-apps", "bat-sandboxes"}

func removeRetiredSkills(dir string) {
	for _, name := range retiredSkillNames {
		skill, err := os.ReadFile(filepath.Join(dir, name, "SKILL.md"))
		if err == nil && strings.Contains(string(skill), "b\u00e5t") {
			os.RemoveAll(filepath.Join(dir, name))
		}
	}
}

func writeBatSkills(dir string) error {
	removeRetiredSkills(dir)
	for _, name := range batSkillNames() {
		if err := os.RemoveAll(filepath.Join(dir, name)); err != nil {
			return err
		}
		err := fs.WalkDir(skills.FS, name, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			b, err := skills.FS.ReadFile(p)
			if err != nil {
				return err
			}
			out := filepath.Join(dir, filepath.FromSlash(p))
			if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
				return err
			}
			return os.WriteFile(out, b, 0o644)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func reportAgents(results []agentSetupResult, dirs []string) {
	if len(results) == 0 {
		info("no coding agent found on this machine (Claude Code, Cursor, Gemini CLI, Codex); run %s after installing one", cyan("ent agents"))
		return
	}
	for _, r := range results {
		if r.MCP {
			success("%s: Ent MCP server and skills added", r.Agent)
		} else {
			fmt.Fprintf(os.Stderr, "%s %s: skills added, MCP server not: %s\n", yellow("!"), r.Agent, r.Error)
		}
	}
}

func agentsCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "agents",
		GroupID: "admin",
		Short:   "Teach the coding agents on this machine to use Ent (MCP server and skills)",
		Long:    "Finds Claude Code, Cursor, Gemini CLI and Codex on this machine, registers the Ent MCP server with each and writes the Ent skills where they read them. Run it again after installing another agent or updating ent.",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			results, dirs, err := setUpAgents()
			if err != nil {
				return err
			}
			return output(map[string]any{"agents": results, "skillDirs": dirs}, func() {
				reportAgents(results, dirs)
				if len(results) > 0 {
					info("restart your agent, then ask it: %s", bold("\"start an Ent sandbox and run the tests there\""))
				}
			})
		},
	}
}
