package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/brand"
	"github.com/Askrike/ent/internal/client"
	"github.com/Askrike/ent/internal/desktop"
	"github.com/Askrike/ent/internal/version"
)

const instructions = `ent gives you persistent Linux microVM sandboxes (Ubuntu 24.04, 'user' with passwordless sudo, Docker, Node, Python, Go, Rust, gh, git, Chrome and Claude Code preinstalled; GitHub and Claude credentials are injected automatically).
Typical flow: create_sandbox (optionally with repos to clone into /home/user/<repo>), then exec commands, fork_sandbox to copy a prepared sandbox for parallel work or risky experiments, write_file/read_file, host_port to get a URL for a dev server, start_session to hand a task to Claude Code in the sandbox as a live session the user can watch and join, send_message to talk to a session (or schedule a message with at). Every sandbox has a desktop: use desktop_screenshot and the other desktop_* tools to see and control any GUI application in it (launch it, click, type, press keys), checking with a screenshot after each step. Sandboxes persist until deleted, though a server can be set to stop idle ones and delete ones stopped for long; stop them when idle. save_template freezes a prepared sandbox's disk as a named, versioned template; create_sandbox with from starts new sandboxes from it, and create_routine runs a prompt on a schedule, once at a time, on a webhook, or on pushes, pull requests or tags in a GitHub repository, in a sandbox, a fresh fork, a fresh sandbox from a template, or an existing session.`

type sandboxRef struct {
	Sandbox string `json:"sandbox" jsonschema:"sandbox name or id"`
}

type createInput struct {
	Name     string            `json:"name,omitempty" jsonschema:"optional name (lowercase letters, digits, dashes)"`
	Size     string            `json:"size,omitempty" jsonschema:"small (2 vCPU/4 GB), medium (4/8) or large (8/16), default set by the server, usually medium; or leave it out and give cpus, memoryMB and diskGB"`
	CPUs     int               `json:"cpus,omitempty" jsonschema:"custom size: vCPUs (at least 1)"`
	MemoryMB int               `json:"memoryMB,omitempty" jsonschema:"custom size: memory in MB (at least 1024; the desktop and Chrome need 2048)"`
	DiskGB   int               `json:"diskGB,omitempty" jsonschema:"custom size: disk in GB (at least 20)"`
	Repos    []string          `json:"repos,omitempty" jsonschema:"GitHub repositories (owner/name) to clone into /home/user"`
	Env      map[string]string `json:"env,omitempty" jsonschema:"extra environment variables"`
	Worker   string            `json:"worker,omitempty" jsonschema:"optional worker to place the sandbox on (see list_workers)"`
	Group    string            `json:"group,omitempty" jsonschema:"optional worker group to place the sandbox in (default: default; see list_workers)"`
	From     string            `json:"from,omitempty" jsonschema:"optional template name or id to start from (see list_templates); the sandbox gets the template's disk, worker group and size, and repos and env must be left out"`
	Without  []string          `json:"without,omitempty" jsonschema:"tools to leave out of Claude Code in the sandbox; every tool is on by default: browser, devtools, android, desktop"`
	AutoStop string            `json:"auto_stop,omitempty" jsonschema:"stop the sandbox after this long idle, such as 30m, 2h or 3d (up to 30d), or never; leave out to follow the user's default"`
	Clean    bool              `json:"clean,omitempty" jsonschema:"give the sandbox none of the user's credentials: no Claude sign-in, GitHub access, Settings environment variables, connected apps or saved logins; forks and templates of it stay clean, and with from the template must be clean too"`
}

type toolsInput struct {
	Sandbox string   `json:"sandbox" jsonschema:"sandbox name or id"`
	On      []string `json:"on,omitempty" jsonschema:"tools to turn on: browser, devtools, android, desktop"`
	Off     []string `json:"off,omitempty" jsonschema:"tools to turn off: browser, devtools, android, desktop"`
}

type saveTemplateInput struct {
	Sandbox string  `json:"sandbox" jsonschema:"sandbox name or id whose disk becomes the template"`
	Name    string  `json:"name" jsonschema:"template name (lowercase letters, digits, dashes); saving under an existing name makes its next version"`
	Setup   *string `json:"setup,omitempty" jsonschema:"optional shell command run once as 'user' after each new sandbox's first boot, e.g. 'cd ~/app && git pull && npm ci'; leave it out to keep the previous version's, or give an empty string to remove it"`
}

type forkInput struct {
	Sandbox string `json:"sandbox" jsonschema:"sandbox name or id to copy"`
	Name    string `json:"name,omitempty" jsonschema:"optional name for the copy (default <sandbox>-fork)"`
}

type execInput struct {
	Sandbox string `json:"sandbox" jsonschema:"sandbox name or id"`
	Command string `json:"command" jsonschema:"bash command to run (login shell, as 'user' unless user=root)"`
	Cwd     string `json:"cwd,omitempty" jsonschema:"working directory, relative to /home/user unless absolute"`
	Timeout int    `json:"timeout,omitempty" jsonschema:"seconds before the command is killed (default 120, max 1800)"`
	User    string `json:"user,omitempty" jsonschema:"'user' (default) or 'root'"`
}

type writeInput struct {
	Sandbox string `json:"sandbox" jsonschema:"sandbox name or id"`
	Path    string `json:"path" jsonschema:"file path, relative to /home/user unless absolute"`
	Content string `json:"content" jsonschema:"full file contents"`
}

type readInput struct {
	Sandbox string `json:"sandbox" jsonschema:"sandbox name or id"`
	Path    string `json:"path" jsonschema:"file path, relative to /home/user unless absolute"`
	Offset  int    `json:"offset,omitempty" jsonschema:"byte to start reading at (default 0)"`
	Limit   int    `json:"limit,omitempty" jsonschema:"most bytes to return (default and max 1048576)"`
}

type portInput struct {
	Sandbox string `json:"sandbox" jsonschema:"sandbox name or id"`
	Port    int    `json:"port" jsonschema:"TCP port the app listens on inside the sandbox"`
	Public  bool   `json:"public,omitempty" jsonschema:"true to allow access without a token"`
	TCP     bool   `json:"tcp,omitempty" jsonschema:"true to also get a public host:port address for raw TCP (game servers, databases, anything not HTTP); anyone with the address can connect"`
}

type unhostInput struct {
	Sandbox string `json:"sandbox" jsonschema:"sandbox name or id"`
	Port    int    `json:"port" jsonschema:"published port to take down"`
}

type startSessionInput struct {
	Sandbox       string `json:"sandbox" jsonschema:"sandbox name or id"`
	Prompt        string `json:"prompt" jsonschema:"what Claude should do"`
	Cwd           string `json:"cwd,omitempty" jsonschema:"folder to start in, relative to /home/user"`
	Model         string `json:"model,omitempty" jsonschema:"model such as claude-fable-5-2, claude-opus-5-5, claude-sonnet-5-5 or claude-haiku-5-5 (or an alias: fable, opus, sonnet, haiku); leave out for the user's default"`
	SubagentModel string `json:"subagentModel,omitempty" jsonschema:"model the session's subagents use, such as claude-opus-5-5 under a claude-fable-5-2 session; leave out for the user's default"`
	Wait          bool   `json:"wait,omitempty" jsonschema:"wait for Claude's answer to this first turn"`
	Timeout       int    `json:"timeout,omitempty" jsonschema:"seconds to wait (default and max 1800)"`
}

type sendMessageInput struct {
	Sandbox   string `json:"sandbox" jsonschema:"sandbox name or id"`
	Session   string `json:"session" jsonschema:"Claude session id"`
	Text      string `json:"text" jsonschema:"the message"`
	Interrupt bool   `json:"interrupt,omitempty" jsonschema:"stop the current turn and send everything queued now instead of waiting for the turn to end"`
	At        string `json:"at,omitempty" jsonschema:"send it later instead: 16:00, tomorrow 9:00, in 2h or ISO 8601 (creates a one-shot routine)"`
	Wait      bool   `json:"wait,omitempty" jsonschema:"wait for Claude's answer"`
	Timeout   int    `json:"timeout,omitempty" jsonschema:"seconds to wait (default and max 1800)"`
}

type sessionInput struct {
	Sandbox string `json:"sandbox" jsonschema:"sandbox name or id"`
	Session string `json:"session" jsonschema:"Claude session id"`
}

type listSessionsInput struct {
	Sandbox string `json:"sandbox,omitempty" jsonschema:"only this sandbox; leave out for all"`
}

type routineInput struct {
	Name       string   `json:"name,omitempty" jsonschema:"short name (lowercase letters, digits, dashes)"`
	Title      string   `json:"title,omitempty" jsonschema:"a human name shown in the dashboard, such as Check CI on main; the name is made from it when left out"`
	Prompt     string   `json:"prompt" jsonschema:"what Claude does on each run, self-contained"`
	Cron       string   `json:"cron,omitempty" jsonschema:"five-field cron schedule in the routine's time zone, such as 0 9 * * 1-5"`
	Every      string   `json:"every,omitempty" jsonschema:"fixed interval such as 30m, 6h or 1d"`
	At         string   `json:"at,omitempty" jsonschema:"one time: 16:00, tomorrow 9:00, in 2h or ISO 8601"`
	Webhook    bool     `json:"webhook,omitempty" jsonschema:"also run on POSTs to a webhook URL (returned once)"`
	GitHub     string   `json:"github,omitempty" jsonschema:"also run on events in this GitHub repository, such as acme/web; the GitHub App must reach it for the routine's owner, and no webhook needs adding"`
	On         []string `json:"on,omitempty" jsonschema:"with github: push, pull_request and/or tag (default push); pull requests from forks never run"`
	Branch     string   `json:"branch,omitempty" jsonschema:"with github: only pushes to, and pull requests into, this branch or pattern such as main or release/*"`
	Sandbox    string   `json:"sandbox,omitempty" jsonschema:"start a new session in this sandbox on each run"`
	Fork       string   `json:"fork,omitempty" jsonschema:"start each run in a fresh fork of this sandbox"`
	Template   string   `json:"template,omitempty" jsonschema:"start each run in a fresh sandbox from this template"`
	Cleanup    string   `json:"cleanup,omitempty" jsonschema:"for fork and template: stop (default), delete or keep the run's sandbox"`
	Session    string   `json:"session,omitempty" jsonschema:"instead of a new session, message this existing Claude session (with sandbox)"`
	Cwd        string   `json:"cwd,omitempty" jsonschema:"folder new sessions start in"`
	Model      string   `json:"model,omitempty" jsonschema:"model for new sessions, such as claude-fable-5-2 or claude-opus-5-5; leave out for the user's default"`
	Subagents  string   `json:"subagentModel,omitempty" jsonschema:"model new sessions' subagents use; leave out for the user's default"`
	Timezone   string   `json:"timezone,omitempty" jsonschema:"IANA time zone; leave out for the user's own"`
	Consult    bool     `json:"consult,omitempty" jsonschema:"only if the user asked to be asked first; otherwise runs decide on their own and explain"`
	Tries      int      `json:"tries,omitempty" jsonschema:"attempts per firing: a failed run (fail verdict, error or time limit) is tried again until one succeeds; 1 means no retries (default 1, max 10)"`
	RetryAfter string   `json:"retryAfter,omitempty" jsonschema:"wait between attempts, such as 10m or 1h (default 10m, 1m to 24h)"`
}

type updateRoutineInput struct {
	Routine    string `json:"routine" jsonschema:"routine name or id"`
	Prompt     string `json:"prompt,omitempty" jsonschema:"new prompt; leave out to keep it"`
	Title      string `json:"title,omitempty" jsonschema:"new human name shown in the dashboard; leave out to keep it"`
	Timeout    string `json:"timeout,omitempty" jsonschema:"time limit per run, such as 2h"`
	Tries      int    `json:"tries,omitempty" jsonschema:"attempts per firing: a failed run (fail verdict, error or time limit) is tried again until one succeeds; 1 means no retries (default 1, max 10)"`
	RetryAfter string `json:"retryAfter,omitempty" jsonschema:"wait between attempts, such as 10m or 1h (default 10m, 1m to 24h)"`
	Cron       string `json:"cron,omitempty" jsonschema:"new five-field cron schedule; cron, every and at together replace the schedule and keep its webhook"`
	Every      string `json:"every,omitempty" jsonschema:"new fixed interval such as 30m, 6h or 1d"`
	At         string `json:"at,omitempty" jsonschema:"new one-time run: 16:00, tomorrow 9:00, in 2h or ISO 8601"`
	Timezone   string `json:"timezone,omitempty" jsonschema:"new IANA time zone, such as Europe/Stockholm"`
}

func newSchedule(ctx context.Context, c *client.Client, routine string, in updateRoutineInput) ([]api.RoutineTriggerInput, error) {
	if in.Cron == "" && in.Every == "" && in.At == "" {
		return nil, nil
	}
	current, err := c.GetRoutine(ctx, routine)
	if err != nil {
		return nil, err
	}
	out := []api.RoutineTriggerInput{}
	if in.Cron != "" {
		out = append(out, api.RoutineTriggerInput{Kind: api.TriggerCron, Cron: in.Cron})
	}
	if in.Every != "" {
		out = append(out, api.RoutineTriggerInput{Kind: api.TriggerInterval, Every: in.Every})
	}
	if in.At != "" {
		out = append(out, api.RoutineTriggerInput{Kind: api.TriggerOnce, At: in.At})
	}
	for _, t := range current.Triggers {
		if t.Kind == api.TriggerWebhook {
			out = append(out, api.RoutineTriggerInput{ID: t.ID, Kind: api.TriggerWebhook})
		}
	}
	return out, nil
}

func retryPolicy(tries int, after string) *api.Policy {
	if tries == 0 && after == "" {
		return nil
	}
	return &api.Policy{Tries: tries, RetryAfter: after}
}

type routineRefInput struct {
	Routine string `json:"routine" jsonschema:"routine name or id"`
	Wait    bool   `json:"wait,omitempty" jsonschema:"for run_routine: wait until the run finishes"`
	Timeout int    `json:"timeout,omitempty" jsonschema:"seconds to wait (default 1800, max 7200)"`
}

func routineRequest(in routineInput) (api.RoutineInput, error) {
	out := api.RoutineInput{Prompt: &in.Prompt, Consult: &in.Consult}
	if in.Name != "" {
		out.Name = &in.Name
	}
	if in.Title != "" {
		out.Title = &in.Title
	}
	if in.Timezone != "" {
		out.Timezone = &in.Timezone
	}
	switch {
	case in.Session != "":
		out.Action = api.ActionMessage
		out.Session = &api.SessionRef{SandboxName: in.Sandbox, ClaudeID: in.Session}
	case in.Fork != "":
		out.Action, out.Place = api.ActionStart, &api.Place{Kind: "fork", Sandbox: in.Fork, Cleanup: in.Cleanup}
	case in.Template != "":
		out.Action, out.Place = api.ActionStart, &api.Place{Kind: "template", Template: in.Template, Cleanup: in.Cleanup}
	case in.Sandbox != "":
		out.Action, out.Place = api.ActionStart, &api.Place{Kind: "sandbox", Sandbox: in.Sandbox}
	default:
		return out, fmt.Errorf("give sandbox, fork, template, or session with sandbox")
	}
	if in.Cwd != "" || in.Model != "" || in.Subagents != "" {
		out.SessionOpts = &api.SessionOpts{Cwd: in.Cwd, Model: in.Model, SubagentModel: in.Subagents}
	}
	out.Policy = retryPolicy(in.Tries, in.RetryAfter)
	out.Triggers = []api.RoutineTriggerInput{}
	if in.Cron != "" {
		out.Triggers = append(out.Triggers, api.RoutineTriggerInput{Kind: api.TriggerCron, Cron: in.Cron})
	}
	if in.Every != "" {
		out.Triggers = append(out.Triggers, api.RoutineTriggerInput{Kind: api.TriggerInterval, Every: in.Every})
	}
	if in.At != "" {
		out.Triggers = append(out.Triggers, api.RoutineTriggerInput{Kind: api.TriggerOnce, At: in.At})
	}
	if in.GitHub != "" {
		out.Triggers = append(out.Triggers, api.RoutineTriggerInput{Kind: api.TriggerGitHub, Repo: in.GitHub, Events: in.On, Branch: in.Branch})
	}
	if in.Webhook {
		out.Triggers = append(out.Triggers, api.RoutineTriggerInput{Kind: api.TriggerWebhook})
	}
	return out, nil
}

func waitSeconds(seconds, fallback, limit int) int {
	if seconds <= 0 {
		return fallback
	}
	return min(seconds, limit)
}

func text(v any) *sdk.CallToolResult {
	var s string
	switch t := v.(type) {
	case string:
		s = t
	default:
		b, _ := json.MarshalIndent(v, "", "  ")
		s = string(b)
	}
	return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: s}}}
}

func Serve(ctx context.Context) error {
	c, err := client.FromEnv()
	if err != nil {
		return err
	}
	return newServer(c).Run(ctx, &sdk.StdioTransport{})
}

type versionWatch struct {
	c       *client.Client
	mu      sync.Mutex
	checked time.Time
	note    string
}

func (v *versionWatch) staleNote(ctx context.Context) string {
	v.mu.Lock()
	defer v.mu.Unlock()
	if time.Since(v.checked) < 10*time.Minute {
		return v.note
	}
	v.checked = time.Now()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	st, err := v.c.Status(ctx)
	if err != nil {
		return v.note
	}
	v.note = staleVersionNote(version.Version, st.Version)
	return v.note
}

func staleVersionNote(mine, server string) string {
	if mine == "dev" || server == "" || server == "dev" || mine == server {
		return ""
	}
	return fmt.Sprintf("note: this ent MCP server is version %s but the ent server runs %s, so some tools may be missing or behave differently; run `ent update` and restart Claude Code", mine, server)
}

func newServer(c *client.Client) *sdk.Server {
	s := NewServer()
	Register(s, c)
	return s
}

func NewServer() *sdk.Server {
	return sdk.NewServer(&sdk.Implementation{Name: "ent", Title: "ent sandboxes", Version: version.Version, Icons: brand.MCPIcons()}, &sdk.ServerOptions{Instructions: instructions})
}

type Options struct {
	MaxWaitSeconds int
}

func (o Options) wait(requested, fallback, limit int) int {
	if o.MaxWaitSeconds > 0 {
		limit = min(limit, o.MaxWaitSeconds)
		fallback = min(fallback, o.MaxWaitSeconds)
	}
	return waitSeconds(requested, fallback, limit)
}

func Register(s *sdk.Server, c *client.Client) {
	RegisterWith(s, c, Options{})
}

func RegisterWith(s *sdk.Server, c *client.Client, opts Options) {
	versions := &versionWatch{c: c}

	addTool(s, &sdk.Tool{Name: "list_sandboxes", Description: "List your sandboxes and the ones shared with you, with their state, size, worker and published ports."},
		func(ctx context.Context, _ *sdk.CallToolRequest, _ struct{}) (*sdk.CallToolResult, any, error) {
			list, err := c.ListSandboxes(ctx)
			if err != nil {
				return nil, nil, err
			}
			out := text(list)
			if note := versions.staleNote(ctx); note != "" {
				out.Content = append(out.Content, &sdk.TextContent{Text: note})
			}
			return out, nil, nil
		})

	addTool(s, &sdk.Tool{Name: "create_sandbox", Description: "Create a sandbox and wait until it is running (usually under a minute). Pick a named size or a custom one that fits a worker's free memory (see list_workers)."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in createInput) (*sdk.CallToolResult, any, error) {
			sb, err := c.CreateSandbox(ctx, api.CreateSandboxRequest{Name: in.Name, Size: in.Size, CPUs: in.CPUs, MemoryMB: in.MemoryMB, DiskGB: in.DiskGB, Repos: in.Repos, Env: in.Env, Node: in.Worker, Group: in.Group, From: in.From, Tools: toolSwitches(nil, in.Without), AutoStop: in.AutoStop, Clean: in.Clean})
			if err != nil {
				return nil, nil, withLargestFit(err)
			}
			wctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
			defer cancel()
			sb, err = c.WaitForState(wctx, sb.ID, api.SandboxRunning, nil)
			if err != nil {
				return nil, nil, err
			}
			sctx, scancel := context.WithTimeout(ctx, 35*time.Minute)
			defer scancel()
			sb, err = waitForSetup(sctx, c, sb)
			if err != nil {
				return nil, nil, err
			}
			out := text(sb)
			if sb.Setup != nil && sb.Setup.State == api.SetupFailed {
				out.Content = append(out.Content, &sdk.TextContent{Text: "note: the template's setup command failed; its output is in setup.log. The sandbox is running, so you can fix it with exec."})
			}
			if sb.MemoryMB < api.DesktopMemoryMB {
				out.Content = append(out.Content, &sdk.TextContent{Text: fmt.Sprintf("note: with %d MB of memory the desktop and Chrome leave little room for anything else; use %d MB or more for browser work", sb.MemoryMB, api.DesktopMemoryMB)})
			}
			return out, nil, nil
		})

	addTool(s, &sdk.Tool{Name: "set_sandbox_tools", Description: "Turn the tools Claude Code gets inside a sandbox on or off. browser: Playwright MCP on the desktop Chrome plus agent-browser and playwright-cli with WebKit and Firefox. devtools: Chrome DevTools MCP. android: an Android 14 phone (ent-android, agent-device). desktop: the desktop MCP server. Every tool is on in a new sandbox; a running sandbox is updated right away, and Claude Code picks the change up in its next session."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in toolsInput) (*sdk.CallToolResult, any, error) {
			sb, err := c.SetSandboxTools(ctx, in.Sandbox, toolSwitches(in.On, in.Off))
			if err != nil {
				return nil, nil, err
			}
			return text(sb), nil, nil
		})

	addTool(s, &sdk.Tool{Name: "fork_sandbox", Description: "Copy a sandbox, disk and all, into a new sandbox and wait until the copy is running. Files, installed packages, git checkouts and Claude Code history carry over; running processes do not. Use it to set an environment up once and fan out several agents from it, or to try something risky on a copy."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in forkInput) (*sdk.CallToolResult, any, error) {
			sb, err := c.ForkSandbox(ctx, in.Sandbox, api.ForkSandboxRequest{Name: in.Name})
			if err != nil {
				return nil, nil, err
			}
			wctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
			defer cancel()
			sb, err = c.WaitForState(wctx, sb.ID, api.SandboxRunning, nil)
			if err != nil {
				return nil, nil, err
			}
			return text(sb), nil, nil
		})

	addTool(s, &sdk.Tool{Name: "get_sandbox", Description: "Get details about one sandbox."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in sandboxRef) (*sdk.CallToolResult, any, error) {
			sb, err := c.GetSandbox(ctx, in.Sandbox)
			if err != nil {
				return nil, nil, err
			}
			return text(sb), nil, nil
		})

	for _, action := range []struct {
		name, verb, desc string
		wait             time.Duration
	}{
		{"start_sandbox", "start", "Start a stopped sandbox and wait until it is running. When its worker is full or draining, it first moves to another worker in its group, which takes a few minutes for a large disk.", time.Hour},
		{"stop_sandbox", "stop", "Shut a sandbox down. Its disk is kept; start it again later.", 5 * time.Minute},
	} {
		action := action
		addTool(s, &sdk.Tool{Name: action.name, Description: action.desc},
			func(ctx context.Context, _ *sdk.CallToolRequest, in sandboxRef) (*sdk.CallToolResult, any, error) {
				sb, err := c.SandboxAction(ctx, in.Sandbox, action.verb, false)
				if err != nil {
					return nil, nil, err
				}
				want := api.SandboxRunning
				if action.verb == "stop" {
					want = api.SandboxStopped
				}
				wctx, cancel := context.WithTimeout(ctx, action.wait)
				defer cancel()
				sb, err = c.WaitForState(wctx, sb.ID, want, nil)
				if err != nil {
					return nil, nil, err
				}
				return text(sb), nil, nil
			})
	}

	addTool(s, &sdk.Tool{Name: "delete_sandbox", Description: "Permanently delete a sandbox and its disk, and wait until it is gone."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in sandboxRef) (*sdk.CallToolResult, any, error) {
			if err := c.DeleteSandbox(ctx, in.Sandbox, false); err != nil {
				return nil, nil, err
			}
			wctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			defer cancel()
			if err := waitUntilGone(wctx, c, in.Sandbox); err != nil {
				return text(fmt.Sprintf("deleting %s; it is still being removed in the background", in.Sandbox)), nil, nil
			}
			return text("deleted " + in.Sandbox), nil, nil
		})

	addTool(s, &sdk.Tool{Name: "exec", Description: "Run a bash command in a sandbox and return stdout, stderr and the exit code. For long-running servers, start them in the background (e.g. 'nohup npm run dev > dev.log 2>&1 &')."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in execInput) (*sdk.CallToolResult, any, error) {
			if in.Timeout <= 0 {
				in.Timeout = 120
			}
			res, err := c.Exec(ctx, in.Sandbox, api.ExecRequest{Command: in.Command, Cwd: in.Cwd, Timeout: in.Timeout, User: in.User})
			if err != nil {
				return nil, nil, err
			}
			var b strings.Builder
			fmt.Fprintf(&b, "exit code: %d", res.ExitCode)
			if res.TimedOut {
				b.WriteString(" (timed out)")
			}
			if res.Stdout != "" {
				b.WriteString("\n--- stdout ---\n" + clipOutput(res.Stdout))
			}
			if res.Stderr != "" {
				b.WriteString("\n--- stderr ---\n" + clipOutput(res.Stderr))
			}
			out := text(b.String())
			out.IsError = res.ExitCode != 0
			return out, nil, nil
		})

	addTool(s, &sdk.Tool{Name: "write_file", Description: "Create or overwrite a file in a sandbox (parent directories are created)."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in writeInput) (*sdk.CallToolResult, any, error) {
			if err := writeFile(ctx, c, in.Sandbox, in.Path, in.Content); err != nil {
				return nil, nil, err
			}
			return text(fmt.Sprintf("wrote %d bytes to %s", len(in.Content), in.Path)), nil, nil
		})

	addTool(s, &sdk.Tool{Name: "read_file", Description: "Read a text file from a sandbox, up to 1 MB at a time; use offset to read further."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in readInput) (*sdk.CallToolResult, any, error) {
			limit := in.Limit
			if limit <= 0 || limit > readFileMax {
				limit = readFileMax
			}
			offset := max(in.Offset, 0)
			res, err := c.Exec(ctx, in.Sandbox, api.ExecRequest{Command: readFileScript(in.Path, offset, limit), Timeout: 60})
			if err != nil {
				return nil, nil, err
			}
			if res.ExitCode != 0 {
				return nil, nil, fmt.Errorf("cannot read %s: %s", in.Path, readFileError(res.Stderr))
			}
			sizeLine, content, _ := strings.Cut(res.Stdout, "\n")
			size, _ := strconv.Atoi(sizeLine)
			out := text(content)
			if end := min(offset+limit, size); end < size {
				out.Content = append(out.Content, &sdk.TextContent{Text: fmt.Sprintf("[returned bytes %d to %d of %d; call again with offset %d for more]", offset, end, size, end)})
			}
			return out, nil, nil
		})

	addTool(s, &sdk.Tool{Name: "host_port", Description: "Publish a port of a sandbox at an HTTPS URL. Private URLs carry a signed token valid for 7 days. With tcp, also get a public host:port address (tcpAddress) for services that do not speak HTTP, when the server has public TCP ports."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in portInput) (*sdk.CallToolResult, any, error) {
			p, err := c.Share(ctx, in.Sandbox, api.HostPortRequest{Port: in.Port, Public: in.Public, TCP: in.TCP})
			if err != nil {
				return nil, nil, err
			}
			out := text(p)
			if !p.Public {
				out.Content = append(out.Content, &sdk.TextContent{Text: "The private URL signs you in with a cookie and then redirects. Browsers handle this; with curl keep the cookie: curl -sL -c jar.txt -b jar.txt '<url>'"})
			}
			if listening, err := c.ListeningPorts(ctx, in.Sandbox); err == nil && api.ServesHomeFolder(listening, in.Port) {
				out.Content = append(out.Content, &sdk.TextContent{Text: fmt.Sprintf("Warning: the server on port %d shares the whole home folder, including ~/.claude with the Claude login. Serve a project folder instead, for example python3 -m http.server %d -d dist, and tell the user.", in.Port, in.Port)})
			}
			return out, nil, nil
		})

	addTool(s, &sdk.Tool{Name: "unhost_port", Description: "Stop publishing a port: its URL stops working at once, including open connections."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in unhostInput) (*sdk.CallToolResult, any, error) {
			if err := c.UnhostPort(ctx, in.Sandbox, in.Port); err != nil {
				return nil, nil, err
			}
			return text(fmt.Sprintf("port %d of %s is no longer published", in.Port, in.Sandbox)), nil, nil
		})

	addTool(s, &sdk.Tool{Name: "start_session", Description: "Start a Claude Code session in a sandbox with a first prompt. It runs as the interactive Claude Code in tmux, so the user can watch and join it live from the dashboard, a phone or ent claude. With wait, returns Claude's answer to that first turn."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in startSessionInput) (*sdk.CallToolResult, any, error) {
			sess, err := c.StartSession(ctx, in.Sandbox, api.NewSession{Prompt: in.Prompt, Cwd: in.Cwd, Model: in.Model, SubagentModel: in.SubagentModel, Wait: in.Wait, TimeoutSeconds: opts.wait(in.Timeout, 1800, 1800)})
			if err != nil {
				return nil, nil, err
			}
			return withSessionLink(text(sess), c, sess.SandboxID, sess.ID), nil, nil
		})

	addTool(s, &sdk.Tool{Name: "send_message", Description: "Send a message to a Claude session. It is delivered when Claude finishes its turn (never mixed into one in progress), together with everything else people queued as one turn, starting the sandbox and resuming the session if needed. With at, it is sent later as a one-shot routine. With wait, returns Claude's reply."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in sendMessageInput) (*sdk.CallToolResult, any, error) {
			req := api.SendMessage{Text: in.Text, At: in.At, Wait: in.Wait, TimeoutSeconds: opts.wait(in.Timeout, 1800, 1800)}
			if in.Interrupt {
				req.Mode = api.DeliverInterrupt
			}
			res, err := c.SendMessage(ctx, in.Sandbox, in.Session, req)
			if err != nil {
				return nil, nil, err
			}
			return text(res), nil, nil
		})

	addTool(s, &sdk.Tool{Name: "get_session", Description: "Show a Claude session's state and its recent messages: queued, delivered, answered (with Claude's reply), expired or failed."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in sessionInput) (*sdk.CallToolResult, any, error) {
			sessions, err := c.ListSessions(ctx, in.Sandbox)
			if err != nil {
				return nil, nil, err
			}
			messages, err := c.ListMessages(ctx, in.Sandbox, in.Session)
			if err != nil {
				return nil, nil, err
			}
			out := struct {
				Session  *api.ClaudeSession `json:"session,omitempty"`
				Messages []api.Message      `json:"messages"`
			}{Messages: messages}
			for i := range sessions {
				if sessions[i].ID == in.Session {
					out.Session = &sessions[i]
				}
			}
			if out.Session == nil {
				return text(out), nil, nil
			}
			return withSessionLink(text(out), c, out.Session.SandboxID, out.Session.ID), nil, nil
		})

	addTool(s, &sdk.Tool{Name: "list_sessions", Description: "List Claude sessions, in one sandbox or all, with whether each is working, waiting for the user or idle, and whether it is unread for the user."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in listSessionsInput) (*sdk.CallToolResult, any, error) {
			var list []api.ClaudeSession
			var err error
			if in.Sandbox != "" {
				list, err = c.ListSessions(ctx, in.Sandbox)
			} else {
				list, err = c.ListAllSessions(ctx)
			}
			if err != nil {
				return nil, nil, err
			}
			return text(list), nil, nil
		})

	addTool(s, &sdk.Tool{Name: "mark_read", Description: "Mark a Claude session as read for the user, so it no longer shows as unread (waiting for them) in the dashboard. Use it for sessions you orchestrate once you have handled their reply, so finished work does not look like a to-do. It shows as unread again when the session replies after this."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in sessionInput) (*sdk.CallToolResult, any, error) {
			if err := c.MarkSessionRead(ctx, in.Sandbox, in.Session); err != nil {
				return nil, nil, err
			}
			return text("marked read"), nil, nil
		})

	addTool(s, &sdk.Tool{Name: "stop_session", Description: "Stop a running Claude session. Its transcript stays, and a later message resumes it."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in sessionInput) (*sdk.CallToolResult, any, error) {
			if err := c.StopSession(ctx, in.Sandbox, in.Session); err != nil {
				return nil, nil, err
			}
			return text("stopped"), nil, nil
		})

	addTool(s, &sdk.Tool{Name: "list_routines", Description: "List routines: prompts that run on a schedule, once at a time, or on a webhook, each either starting a new Claude session (in a sandbox, a fork or a template) or messaging an existing session. Includes suggested ones waiting for the user."},
		func(ctx context.Context, _ *sdk.CallToolRequest, _ struct{}) (*sdk.CallToolResult, any, error) {
			list, err := c.ListRoutines(ctx)
			if err != nil {
				return nil, nil, err
			}
			return text(list), nil, nil
		})

	addTool(s, &sdk.Tool{Name: "create_routine", Description: "Create a routine. Give when (cron, every, at, webhook and/or github; none means run by hand only) and where (sandbox, fork or template for a new session per run, or session with sandbox to message an existing one). Runs are unattended: Claude decides on its own and explains, unless consult is set. A webhook URL is returned only this once."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in routineInput) (*sdk.CallToolResult, any, error) {
			req, err := routineRequest(in)
			if err != nil {
				return nil, nil, err
			}
			r, err := c.CreateRoutine(ctx, req)
			if err != nil {
				return nil, nil, err
			}
			return text(r), nil, nil
		})

	addTool(s, &sdk.Tool{Name: "update_routine", Description: "Change an existing routine's schedule (cron, every, at: together they replace it, and its webhook stays), time zone, retries (tries, retryAfter), time limit, prompt or title. Fields left out stay as they are."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in updateRoutineInput) (*sdk.CallToolResult, any, error) {
			req := api.RoutineInput{Policy: retryPolicy(in.Tries, in.RetryAfter)}
			if in.Timeout != "" {
				if req.Policy == nil {
					req.Policy = &api.Policy{}
				}
				req.Policy.Timeout = in.Timeout
			}
			if in.Prompt != "" {
				req.Prompt = &in.Prompt
			}
			if in.Title != "" {
				req.Title = &in.Title
			}
			if in.Timezone != "" {
				req.Timezone = &in.Timezone
			}
			triggers, err := newSchedule(ctx, c, in.Routine, in)
			if err != nil {
				return nil, nil, err
			}
			req.Triggers = triggers
			if req.Policy == nil && req.Prompt == nil && req.Title == nil && req.Timezone == nil && req.Triggers == nil {
				return nil, nil, fmt.Errorf("give cron, every, at, timezone, tries, retryAfter, timeout, prompt or title")
			}
			r, err := c.UpdateRoutine(ctx, in.Routine, req)
			if err != nil {
				return nil, nil, err
			}
			return text(r), nil, nil
		})

	addTool(s, &sdk.Tool{Name: "run_routine", Description: "Run a routine now. A routine with a webhook runs with the last payload its link received, or with empty placeholders if it has not been called yet. With wait, returns the finished run with its outcome and Claude's summary, following retries to the last attempt."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in routineRefInput) (*sdk.CallToolResult, any, error) {
			run, err := c.RunRoutine(ctx, in.Routine)
			if err != nil {
				return nil, nil, err
			}
			if !in.Wait {
				return text(run), nil, nil
			}
			wctx, cancel := context.WithTimeout(ctx, time.Duration(opts.wait(in.Timeout, 1800, 7200))*time.Second)
			defer cancel()
			for run.FinishedAt == nil || run.RetryAt != nil || run.NextRunID != "" {
				if run.NextRunID != "" {
					if run, err = c.GetRun(wctx, run.NextRunID); err != nil {
						return nil, nil, err
					}
					continue
				}
				select {
				case <-wctx.Done():
					return nil, nil, fmt.Errorf("run %s is still %s", run.ID, run.Status)
				case <-time.After(5 * time.Second):
				}
				if run, err = c.GetRun(wctx, run.ID); err != nil {
					return nil, nil, err
				}
			}
			return text(run), nil, nil
		})

	addTool(s, &sdk.Tool{Name: "delete_routine", Description: "Delete a routine and cancel its queued runs and messages."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in routineRefInput) (*sdk.CallToolResult, any, error) {
			if err := c.DeleteRoutine(ctx, in.Routine); err != nil {
				return nil, nil, err
			}
			return text("deleted"), nil, nil
		})

	addTool(s, &sdk.Tool{Name: "list_workers", Description: "List the servers (workers) that run sandboxes, with their group, capacity and health. New sandboxes go to a worker in the default group unless create_sandbox names another group."},
		func(ctx context.Context, _ *sdk.CallToolRequest, _ struct{}) (*sdk.CallToolResult, any, error) {
			nodes, err := c.ListNodes(ctx)
			if err != nil {
				return nil, nil, err
			}
			type workerView struct {
				api.Node
				FreeMemoryMB int `json:"freeMemoryMB"`
			}
			views := make([]workerView, len(nodes))
			for i, n := range nodes {
				views[i] = workerView{Node: n, FreeMemoryMB: max(n.FreeMemoryMB(), 0)}
			}
			return text(views), nil, nil
		})

	addTool(s, &sdk.Tool{Name: "save_template", Description: "Save a sandbox's disk as a named template, or as the next version of an existing one, and wait until the copy is done. The copy never boots and changing the sandbox later never changes it; a running sandbox pauses disk writes for a moment while it is copied. If saving a new version fails, the previous version stays."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in saveTemplateInput) (*sdk.CallToolResult, any, error) {
			tpl, err := c.SaveTemplate(ctx, api.SaveTemplateRequest{Sandbox: in.Sandbox, Name: in.Name, Setup: in.Setup})
			if err != nil {
				return nil, nil, err
			}
			before := tpl.Version
			wctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
			defer cancel()
			tpl, err = c.WaitForTemplate(wctx, tpl, 3*time.Second)
			if err != nil {
				return nil, nil, err
			}
			if tpl.Version == before {
				return nil, nil, fmt.Errorf("saving template %s failed: %s", tpl.Name, tpl.Error)
			}
			return text(tpl), nil, nil
		})

	addTool(s, &sdk.Tool{Name: "list_templates", Description: "List your templates: frozen, versioned sandbox disks that create_sandbox (from) and routines start from, with version, source sandbox, size, worker and setup command."},
		func(ctx context.Context, _ *sdk.CallToolRequest, _ struct{}) (*sdk.CallToolResult, any, error) {
			list, err := c.ListTemplates(ctx)
			if err != nil {
				return nil, nil, err
			}
			return text(list), nil, nil
		})

	desktop.Register(s, func(_ context.Context, sandbox string) (desktop.Desktop, error) {
		if sandbox == "" {
			return desktop.Desktop{}, fmt.Errorf("sandbox is required")
		}
		return desktop.Desktop{Run: desktop.RemoteRunner(c, sandbox)}, nil
	}, true)
}

func waitForSetup(ctx context.Context, c *client.Client, sb api.Sandbox) (api.Sandbox, error) {
	for sb.Setup != nil && !sb.Setup.State.Finished() {
		select {
		case <-ctx.Done():
			return sb, fmt.Errorf("the template's setup command in %s is still %s: %w", sb.Name, sb.Setup.State, ctx.Err())
		case <-time.After(3 * time.Second):
		}
		next, err := c.GetSandbox(ctx, sb.ID)
		if err != nil {
			return sb, err
		}
		sb = next
	}
	return sb, nil
}

func writeFileScript(path string) string {
	q := shellQuote(path)
	return fmt.Sprintf("mkdir -p \"$(dirname %s)\" && cat > %s", q, q)
}

func writeFile(ctx context.Context, c *client.Client, sandbox, path, content string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	conn, err := c.Connect(ctx, sandbox)
	if err != nil {
		return err
	}
	defer conn.Close()
	go func() {
		<-ctx.Done()
		conn.Close()
	}()
	var stderr strings.Builder
	code, err := agentproto.RunExec(conn, agentproto.Exec{Shell: writeFileScript(path)}, agentproto.ExecIO{Stdin: strings.NewReader(content), Stdout: io.Discard, Stderr: &stderr})
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("write failed: %s", strings.TrimSpace(stderr.String()))
	}
	return nil
}

const (
	readFileMax   = 1 << 20
	execOutputMax = 64 << 10
)

func readFileScript(path string, offset, limit int) string {
	q := shellQuote(path)
	return fmt.Sprintf("stat -c %%s -- %s && dd if=%s iflag=skip_bytes,count_bytes skip=%d count=%d status=none", q, q, offset, limit)
}

func readFileError(stderr string) string {
	msg := strings.TrimSpace(stderr)
	if _, after, found := strings.Cut(msg, "': "); found {
		return after
	}
	return msg
}

func clipOutput(out string) string {
	if len(out) <= execOutputMax {
		return out
	}
	keep := execOutputMax / 2
	return strings.ToValidUTF8(out[:keep], "") + fmt.Sprintf("\n[... %d bytes omitted; redirect to a file and use read_file for all of it ...]\n", len(out)-2*keep) + strings.ToValidUTF8(out[len(out)-keep:], "")
}

func waitUntilGone(ctx context.Context, c *client.Client, sandbox string) error {
	for {
		if _, err := c.GetSandbox(ctx, sandbox); client.IsNotFound(err) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

func shellQuote(v string) string {
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

func toolSwitches(on, off []string) map[string]bool {
	if len(on)+len(off) == 0 {
		return nil
	}
	switches := map[string]bool{}
	for _, tool := range on {
		switches[tool] = true
	}
	for _, tool := range off {
		switches[tool] = false
	}
	return switches
}

func withLargestFit(err error) error {
	var refusal *client.APIError
	if !errors.As(err, &refusal) || refusal.Fits == nil {
		return err
	}
	fit := refusal.Fits
	return fmt.Errorf("%w. The largest size that fits now is cpus %d, memoryMB %d, diskGB %d", err, fit.CPUs, fit.MemoryMB, fit.DiskGB)
}

var readOnlyTools = map[string]string{
	"list_sandboxes": "List sandboxes",
	"get_sandbox":    "Get a sandbox",
	"read_file":      "Read a file",
	"get_session":    "Read a Claude session",
	"list_sessions":  "List Claude sessions",
	"list_routines":  "List routines",
	"list_workers":   "List workers",
	"list_templates": "List templates",
}

var destructiveTools = map[string]string{
	"delete_sandbox": "Delete a sandbox",
	"delete_routine": "Delete a routine",
	"stop_sandbox":   "Stop a sandbox",
	"stop_session":   "Stop a Claude session",
	"unhost_port":    "Stop sharing a port",
	"exec":           "Run a command",
	"write_file":     "Write a file",
}

var additiveTools = map[string]string{
	"create_sandbox":    "Create a sandbox",
	"fork_sandbox":      "Fork a sandbox",
	"start_sandbox":     "Start a sandbox",
	"set_sandbox_tools": "Set a sandbox's tools",
	"host_port":         "Share a port",
	"start_session":     "Start a Claude session",
	"send_message":      "Message a Claude session",
	"mark_read":         "Mark a Claude session read",
	"create_routine":    "Create a routine",
	"update_routine":    "Change a routine",
	"run_routine":       "Run a routine",
	"save_template":     "Save a template",
}

func toolAnnotations(name string) *sdk.ToolAnnotations {
	if title, ok := readOnlyTools[name]; ok {
		return &sdk.ToolAnnotations{Title: title, ReadOnlyHint: true}
	}
	if title, ok := destructiveTools[name]; ok {
		return &sdk.ToolAnnotations{Title: title, DestructiveHint: boolPtr(true)}
	}
	if title, ok := additiveTools[name]; ok {
		return &sdk.ToolAnnotations{Title: title, DestructiveHint: boolPtr(false)}
	}
	return nil
}

func boolPtr(v bool) *bool {
	return &v
}

func addTool[In, Out any](s *sdk.Server, t *sdk.Tool, h sdk.ToolHandlerFor[In, Out]) {
	if t.Annotations == nil {
		t.Annotations = toolAnnotations(t.Name)
	}
	sdk.AddTool(s, t, h)
}

func withSessionLink(res *sdk.CallToolResult, c *client.Client, sandboxID, sessionID string) *sdk.CallToolResult {
	if c.URL == "" || sandboxID == "" || sessionID == "" {
		return res
	}
	link := strings.TrimSuffix(c.URL, "/") + "/sandboxes/" + url.PathEscape(sandboxID) + "/sessions/" + url.PathEscape(sessionID)
	res.Content = append(res.Content, &sdk.TextContent{Text: "The user can watch and join this session live at " + link})
	return res
}
