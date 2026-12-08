package server

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
)

const (
	commandListTTL     = 5 * time.Minute
	commandListTimeout = 10 * time.Second
	commandDescription = 160
)

type commandCache struct {
	mu      sync.Mutex
	entries map[string]cachedCommands
}

type cachedCommands struct {
	at       time.Time
	commands []api.SlashCommand
}

func (c *commandCache) get(key string, now time.Time) ([]api.SlashCommand, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok || now.Sub(entry.at) > commandListTTL {
		return nil, false
	}
	return entry.commands, true
}

func (c *commandCache) put(key string, now time.Time, commands []api.SlashCommand) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]cachedCommands{}
	}
	for stale, entry := range c.entries {
		if now.Sub(entry.at) > commandListTTL {
			delete(c.entries, stale)
		}
	}
	c.entries[key] = cachedCommands{at: now, commands: commands}
}

var builtinCommands = []struct{ name, description string }{
	{"add-dir", "Add a working directory"},
	{"advisor", "Let Claude consult a stronger model at key moments"},
	{"artifact-capabilities", "Runtime capabilities for published Artifacts"},
	{"artifact-diagramming", "Diagramming guidance for Artifacts"},
	{"artifacts", "Browse your published and shared artifacts"},
	{"auto-mode-setup", "Teach auto mode about your environment"},
	{"autocompact", "Set how full the context gets before auto-summarizing"},
	{"autofix-pr", "Monitor and autofix any issues with the current PR"},
	{"batch", "Plan a large change; background agents each open a PR"},
	{"branch", "Create a branch of the current conversation at this point"},
	{"btw", "Ask a side question without interrupting Claude"},
	{"bug", "Report a bug or share your session"},
	{"cd", "Move this session to a new working directory"},
	{"claude-api", "Build and debug apps that use the Claude API"},
	{"clear", "Start a new session with empty context; loops carry over, and the old one stays in /resume"},
	{"code-review", "Review the current diff or a PR for bugs"},
	{"compact", "Free up context by summarizing the conversation so far"},
	{"config", "Open settings"},
	{"context", "Show what fills the context"},
	{"dataviz", "Chart and dashboard design guidance"},
	{"debug", "Turn on debug logging and investigate problems"},
	{"deep-research", "[dynamic workflow] Deep research harness — fan-out web searches, fetch sources, adversarially verify…"},
	{"design", "Make a new Design artifact from a brief"},
	{"design-login", "Authorize design-system access for /design-sync with your claude.ai account"},
	{"design-sync", "Sync your design system to Claude Design"},
	{"doctor", "Health-check your setup and fix issues: installation, unused extensions, duplicated or bloated memory…"},
	{"effort", "Set the model's effort level"},
	{"exit", "Exit the CLI"},
	{"export", "Export this session to a file or clipboard"},
	{"fast", "Toggle fast mode (Opus 5.5)"},
	{"feedback", "Send feedback to Anthropic or report a bug"},
	{"fewer-permission-prompts", "Pre-approve safe read-only commands based on your usage"},
	{"fork", "Copy this conversation into a new background session and keep working here"},
	{"goal", "Set a goal Claude checks before stopping"},
	{"help", "Show help and available commands"},
	{"hooks", "View hook configurations for tool events"},
	{"import", "Import config from another AI coding agent"},
	{"init", "Initialize a new CLAUDE.md file with codebase documentation"},
	{"insights", "Generate a report analyzing your Claude Code sessions"},
	{"install-github-app", "Set up Claude GitHub Actions for a repository"},
	{"list-agents", "List subagents, teammates, and other Claude sessions you can message"},
	{"login", "Sign in with your Anthropic account"},
	{"logout", "Sign out from your Anthropic account"},
	{"loop", "Repeat a prompt or command on an interval (e.g. /loop 5m /foo)"},
	{"mcp", "Manage MCP servers"},
	{"memory", "Edit CLAUDE.md files and memory settings"},
	{"model", "Switch model"},
	{"output-style", "List output styles or switch to one"},
	{"permissions", "Manage allow and deny tool permission rules"},
	{"plan", "Turn on plan mode or view the plan"},
	{"plugin", "Manage Claude Code plugins"},
	{"plugin-authoring", "Write a mod: a live pane, view or behaviour change in Claude Code"},
	{"powerup", "Learn Claude Code features in short lessons"},
	{"recap", "Generate a one-line session recap now"},
	{"release-notes", "View release notes"},
	{"reload-plugins", "Activate pending plugin changes in the current session"},
	{"reload-skills", "Pick up skills added or changed on disk during this session"},
	{"rename", "Rename the current conversation"},
	{"resume", "Resume a previous session"},
	{"rewind", "Restore earlier code, conversation, or both"},
	{"run", "Launch this project’s app to see your change working"},
	{"run-skill-generator", "Create a skill that knows how to run this project’s app"},
	{"schedule", "Create and manage scheduled tasks that run in the cloud"},
	{"security-review", "Complete a security review of the pending changes on the current branch"},
	{"simplify", "Clean up the changed code without changing behavior"},
	{"skill-doctor", "Show which loaded skills are unused and costing context"},
	{"skills", "List available skills"},
	{"slides", "Make a new Slides deck artifact from a brief"},
	{"status", "Show version, account, model, MCP servers, and setup warnings"},
	{"subtask", "Send a subagent off with your full context; its result comes back here"},
	{"tasks", "View and manage this session's background work"},
	{"team-onboarding", "Help teammates ramp on Claude Code with a guide from your usage"},
	{"ultrareview", "Start a cloud agent that finds and verifies bugs in your branch (~5-15 min, $5-$25 USD) · Runs in a cloud…"},
	{"update-config", "Change settings: hooks, permissions, environment variables"},
	{"usage", "Show session cost, plan usage, and activity stats"},
	{"verify", "Try your change and report if it works"},
	{"whiteboard", "Make a new Whiteboard artifact from a brief"},
	{"workflow-authoring", "Load the reference for writing Workflow tool scripts"},
	{"workflows", "Browse running and completed workflows"},
}

const customCommandsScript = `python3 - "$1" <<'PY'
import glob, os, re, sys
home = os.path.expanduser("~")
dirs = [home]
here = os.path.abspath(sys.argv[1] or home)
chain = []
while here.startswith(home + "/"):
    chain.append(here)
    here = os.path.dirname(here)
dirs += reversed(chain)

def description(path):
    try:
        text = open(path, errors="ignore").read(20000)
    except OSError:
        return ""
    front = re.match(r"---\s*\n(.*?)\n---", text, re.S)
    if not front:
        for line in text.splitlines():
            line = line.strip().lstrip("#").strip()
            if line:
                return line
        return ""
    found = re.search(r"^description:[ \t]*(.*)$", front.group(1), re.M)
    if not found:
        return ""
    value = found.group(1).strip()
    if value in (">", "|", ">-", "|-", ""):
        parts = []
        for line in front.group(1)[found.end():].splitlines():
            if line[:1] in (" ", "\t"):
                parts.append(line.strip())
            elif line.strip():
                break
        value = " ".join(parts)
    return value.strip("\"'")

def emit(kind, name, path):
    text = " ".join(description(path).split())
    print(kind + "\t" + name + "\t" + text)

for base in dirs:
    for path in sorted(glob.glob(base + "/.claude/skills/*/SKILL.md")):
        emit("skill", os.path.basename(os.path.dirname(path)), path)
    root = base + "/.claude/commands"
    for path in sorted(glob.glob(root + "/**/*.md", recursive=True)):
        emit("command", os.path.relpath(path, root)[:-3].replace(os.sep, ":"), path)
PY`

func parseCustomCommands(out string) []api.SlashCommand {
	var commands []api.SlashCommand
	for _, line := range strings.Split(out, "\n") {
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 || parts[1] == "" || strings.ContainsAny(parts[1], " /") {
			continue
		}
		commands = append(commands, api.SlashCommand{Name: parts[1], Description: clip(parts[2], commandDescription), Source: parts[0]})
	}
	return commands
}

func mergeCommands(custom []api.SlashCommand) []api.SlashCommand {
	byName := map[string]api.SlashCommand{}
	for _, builtin := range builtinCommands {
		byName[builtin.name] = api.SlashCommand{Name: builtin.name, Description: builtin.description, Source: "built-in"}
	}
	for _, command := range custom {
		byName[command.Name] = command
	}
	commands := make([]api.SlashCommand, 0, len(byName))
	for _, command := range byName {
		commands = append(commands, command)
	}
	slices.SortFunc(commands, func(a, b api.SlashCommand) int { return strings.Compare(a.Name, b.Name) })
	return commands
}

func (s *Server) handleSlashCommands(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	cwd := r.URL.Query().Get("cwd")
	if cwd != "" && !strings.HasPrefix(cwd, sandboxHome) {
		cwd = sandboxHome
	}
	key := rec.ID + "\x00" + cwd
	now := time.Now()
	if commands, ok := s.slashCommands.get(key, now); ok {
		writeJSON(w, http.StatusOK, commands)
		return
	}
	var custom []api.SlashCommand
	if rec.State == api.SandboxRunning {
		ctx, cancel := context.WithTimeout(r.Context(), commandListTimeout)
		defer cancel()
		if out, err := s.sandboxOutput(ctx, rec.ID, "set -- "+shellQuote(cwd)+"\n"+customCommandsScript, 1<<20); err == nil {
			custom = parseCustomCommands(out)
		}
	}
	commands := mergeCommands(custom)
	s.slashCommands.put(key, now, commands)
	writeJSON(w, http.StatusOK, commands)
}
