package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/anforsm/bat.dev/internal/agentproto"
	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/client"
	"github.com/anforsm/bat.dev/internal/desktop"
	"github.com/anforsm/bat.dev/internal/version"
)

const instructions = `båt gives you persistent Linux microVM sandboxes (Ubuntu 24.04, 'user' with passwordless sudo, Docker, Node, Python, Go, Rust, gh, git, Chrome and Claude Code preinstalled; GitHub and Claude credentials are injected automatically).
Typical flow: create_sandbox (optionally with repos to clone into /home/user/<repo>), then exec commands, fork_sandbox to copy a prepared sandbox for parallel work or risky experiments, write_file/read_file, host_port to get a URL for a dev server, prompt_claude to delegate a whole task to Claude Code running inside the sandbox. Every sandbox has a desktop: use desktop_screenshot and the other desktop_* tools to see and control any GUI application in it (launch it, click, type, press keys), checking with a screenshot after each step. Sandboxes persist until deleted; stop them when idle. create_trigger turns a prepared sandbox into a webhook (for example for GitHub Actions on push) that runs Claude in a fresh fork per event.`

type sandboxRef struct {
	Sandbox string `json:"sandbox" jsonschema:"sandbox name or id"`
}

type createInput struct {
	Name   string            `json:"name,omitempty" jsonschema:"optional name (lowercase letters, digits, dashes)"`
	Size   string            `json:"size,omitempty" jsonschema:"small (2 vCPU/4 GB), medium (4/8, default) or large (8/16)"`
	Repos  []string          `json:"repos,omitempty" jsonschema:"GitHub repositories (owner/name) to clone into /home/user"`
	Env    map[string]string `json:"env,omitempty" jsonschema:"extra environment variables"`
	Worker string            `json:"worker,omitempty" jsonschema:"optional worker to place the sandbox on (see list_workers)"`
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
}

type portInput struct {
	Sandbox string `json:"sandbox" jsonschema:"sandbox name or id"`
	Port    int    `json:"port" jsonschema:"TCP port the app listens on inside the sandbox"`
	Public  bool   `json:"public,omitempty" jsonschema:"true to allow access without a token"`
}

type promptInput struct {
	Sandbox  string `json:"sandbox" jsonschema:"sandbox name or id"`
	Prompt   string `json:"prompt" jsonschema:"the task for Claude Code"`
	Cwd      string `json:"cwd,omitempty" jsonschema:"directory to work in, relative to /home/user"`
	Continue bool   `json:"continue,omitempty" jsonschema:"continue the previous conversation in that directory"`
	Timeout  int    `json:"timeout,omitempty" jsonschema:"seconds to wait (default 900, max 1800)"`
}

type createTriggerInput struct {
	Name        string `json:"name" jsonschema:"trigger name (lowercase letters, digits, dashes)"`
	Sandbox     string `json:"sandbox" jsonschema:"sandbox name or id the trigger forks (target fork) or runs in (target sandbox)"`
	Target      string `json:"target,omitempty" jsonschema:"fork (default): a fresh fork per event, stopped afterwards; sandbox: run in the sandbox itself"`
	Prompt      string `json:"prompt" jsonschema:"what Claude should do; {{path.to.field}} is filled from the event JSON"`
	Cwd         string `json:"cwd,omitempty" jsonschema:"folder Claude starts in, relative to /home/user"`
	Cleanup     string `json:"cleanup,omitempty" jsonschema:"for forks: stop (default), delete or keep"`
	Concurrency string `json:"concurrency,omitempty" jsonschema:"skip (default): ignore events while a run is active; parallel: run every event"`
}

type runTriggerInput struct {
	Trigger string `json:"trigger" jsonschema:"trigger name or id"`
	Data    string `json:"data,omitempty" jsonschema:"optional event JSON"`
	Wait    bool   `json:"wait,omitempty" jsonschema:"wait until the run is done and return its outcome and summary"`
	Timeout int    `json:"timeout,omitempty" jsonschema:"seconds to wait (default 1800, max 7200)"`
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

func newServer(c *client.Client) *sdk.Server {
	s := sdk.NewServer(&sdk.Implementation{Name: "bat", Title: "båt sandboxes", Version: version.Version}, &sdk.ServerOptions{Instructions: instructions})

	sdk.AddTool(s, &sdk.Tool{Name: "list_sandboxes", Description: "List all sandboxes with their state, size, worker and published ports."},
		func(ctx context.Context, _ *sdk.CallToolRequest, _ struct{}) (*sdk.CallToolResult, any, error) {
			list, err := c.ListSandboxes(ctx)
			if err != nil {
				return nil, nil, err
			}
			return text(list), nil, nil
		})

	sdk.AddTool(s, &sdk.Tool{Name: "create_sandbox", Description: "Create a sandbox and wait until it is running (usually under a minute)."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in createInput) (*sdk.CallToolResult, any, error) {
			sb, err := c.CreateSandbox(ctx, api.CreateSandboxRequest{Name: in.Name, Size: in.Size, Repos: in.Repos, Env: in.Env, Node: in.Worker})
			if err != nil {
				return nil, nil, err
			}
			wctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
			defer cancel()
			sb, err = c.WaitForState(wctx, sb.ID, api.SandboxRunning, nil)
			if err != nil {
				return nil, nil, err
			}
			return text(sb), nil, nil
		})

	sdk.AddTool(s, &sdk.Tool{Name: "fork_sandbox", Description: "Copy a sandbox, disk and all, into a new sandbox and wait until the copy is running. Files, installed packages, git checkouts and Claude Code history carry over; running processes do not. Use it to set an environment up once and fan out several agents from it, or to try something risky on a copy."},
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

	sdk.AddTool(s, &sdk.Tool{Name: "get_sandbox", Description: "Get details about one sandbox."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in sandboxRef) (*sdk.CallToolResult, any, error) {
			sb, err := c.GetSandbox(ctx, in.Sandbox)
			if err != nil {
				return nil, nil, err
			}
			return text(sb), nil, nil
		})

	for _, action := range []struct{ name, verb, desc string }{
		{"start_sandbox", "start", "Start a stopped sandbox and wait until it is running."},
		{"stop_sandbox", "stop", "Shut a sandbox down. Its disk is kept; start it again later."},
	} {
		action := action
		sdk.AddTool(s, &sdk.Tool{Name: action.name, Description: action.desc},
			func(ctx context.Context, _ *sdk.CallToolRequest, in sandboxRef) (*sdk.CallToolResult, any, error) {
				sb, err := c.SandboxAction(ctx, in.Sandbox, action.verb, false)
				if err != nil {
					return nil, nil, err
				}
				want := api.SandboxRunning
				if action.verb == "stop" {
					want = api.SandboxStopped
				}
				wctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
				defer cancel()
				sb, err = c.WaitForState(wctx, sb.ID, want, nil)
				if err != nil {
					return nil, nil, err
				}
				return text(sb), nil, nil
			})
	}

	sdk.AddTool(s, &sdk.Tool{Name: "delete_sandbox", Description: "Permanently delete a sandbox and its disk."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in sandboxRef) (*sdk.CallToolResult, any, error) {
			if err := c.DeleteSandbox(ctx, in.Sandbox, false); err != nil {
				return nil, nil, err
			}
			return text("deleted " + in.Sandbox), nil, nil
		})

	sdk.AddTool(s, &sdk.Tool{Name: "exec", Description: "Run a bash command in a sandbox and return stdout, stderr and the exit code. For long-running servers, start them in the background (e.g. 'nohup npm run dev > dev.log 2>&1 &')."},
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
				b.WriteString("\n--- stdout ---\n" + res.Stdout)
			}
			if res.Stderr != "" {
				b.WriteString("\n--- stderr ---\n" + res.Stderr)
			}
			out := text(b.String())
			out.IsError = res.ExitCode != 0
			return out, nil, nil
		})

	sdk.AddTool(s, &sdk.Tool{Name: "write_file", Description: "Create or overwrite a file in a sandbox (parent directories are created)."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in writeInput) (*sdk.CallToolResult, any, error) {
			if err := writeFile(ctx, c, in.Sandbox, in.Path, in.Content); err != nil {
				return nil, nil, err
			}
			return text(fmt.Sprintf("wrote %d bytes to %s", len(in.Content), in.Path)), nil, nil
		})

	sdk.AddTool(s, &sdk.Tool{Name: "read_file", Description: "Read a text file from a sandbox. Only the first 1 MB is returned."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in readInput) (*sdk.CallToolResult, any, error) {
			res, err := c.Exec(ctx, in.Sandbox, api.ExecRequest{Command: "head -c 1048576 " + shellQuote(in.Path), Timeout: 60})
			if err != nil {
				return nil, nil, err
			}
			if res.ExitCode != 0 {
				return nil, nil, fmt.Errorf("read failed: %s", res.Stderr)
			}
			return text(res.Stdout), nil, nil
		})

	sdk.AddTool(s, &sdk.Tool{Name: "host_port", Description: "Publish a port of a sandbox at an HTTPS URL. Private URLs carry a signed token valid for 7 days."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in portInput) (*sdk.CallToolResult, any, error) {
			p, err := c.HostPort(ctx, in.Sandbox, in.Port, in.Public)
			if err != nil {
				return nil, nil, err
			}
			return text(p), nil, nil
		})

	sdk.AddTool(s, &sdk.Tool{Name: "prompt_claude", Description: "Delegate a task to Claude Code running inside the sandbox (signed in with the owner's subscription, auto permission mode). Returns Claude's final answer."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in promptInput) (*sdk.CallToolResult, any, error) {
			if in.Timeout <= 0 {
				in.Timeout = 900
			}
			cmd := "claude -p " + shellQuote(in.Prompt) + " --output-format json --permission-mode auto"
			if in.Continue {
				cmd += " --continue"
			}
			res, err := c.Exec(ctx, in.Sandbox, api.ExecRequest{Command: cmd, Cwd: in.Cwd, Timeout: in.Timeout})
			if err != nil {
				return nil, nil, err
			}
			var out struct {
				Result   string  `json:"result"`
				IsError  bool    `json:"is_error"`
				NumTurns int     `json:"num_turns"`
				Cost     float64 `json:"total_cost_usd"`
			}
			if json.Unmarshal([]byte(res.Stdout), &out) != nil {
				r := text(fmt.Sprintf("exit code %d\n%s\n%s", res.ExitCode, res.Stdout, res.Stderr))
				r.IsError = true
				return r, nil, nil
			}
			r := text(out.Result)
			r.IsError = out.IsError
			return r, nil, nil
		})

	sdk.AddTool(s, &sdk.Tool{Name: "list_workers", Description: "List the servers (workers) that run sandboxes, with capacity and health."},
		func(ctx context.Context, _ *sdk.CallToolRequest, _ struct{}) (*sdk.CallToolResult, any, error) {
			nodes, err := c.ListNodes(ctx)
			if err != nil {
				return nil, nil, err
			}
			return text(nodes), nil, nil
		})

	sdk.AddTool(s, &sdk.Tool{Name: "list_triggers", Description: "List triggers: webhooks that run a Claude prompt in a fork of a sandbox (or in a sandbox) when an event arrives, with each one's last run."},
		func(ctx context.Context, _ *sdk.CallToolRequest, _ struct{}) (*sdk.CallToolResult, any, error) {
			triggers, err := c.ListTriggers(ctx)
			if err != nil {
				return nil, nil, err
			}
			return text(triggers), nil, nil
		})

	sdk.AddTool(s, &sdk.Tool{Name: "create_trigger", Description: "Make a trigger and return it with its webhook URL (shown only this once). A POST of JSON to the URL, for example from a GitHub Actions workflow, forks the sandbox, runs Claude with the prompt and the event, and stops the fork when Claude is done. Claude reports pass or fail at the end."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in createTriggerInput) (*sdk.CallToolResult, any, error) {
			t, err := c.CreateTrigger(ctx, api.CreateTriggerRequest{Name: in.Name, Target: in.Target, Sandbox: in.Sandbox, Prompt: in.Prompt, Cwd: in.Cwd, Cleanup: in.Cleanup, Concurrency: in.Concurrency})
			if err != nil {
				return nil, nil, err
			}
			return text(t), nil, nil
		})

	sdk.AddTool(s, &sdk.Tool{Name: "run_trigger", Description: "Fire a trigger now with optional event JSON. With wait, returns the finished run with Claude's outcome (pass, fail or unknown), summary and session URL."},
		func(ctx context.Context, _ *sdk.CallToolRequest, in runTriggerInput) (*sdk.CallToolResult, any, error) {
			var payload json.RawMessage
			if strings.TrimSpace(in.Data) != "" {
				if !json.Valid([]byte(in.Data)) {
					return nil, nil, fmt.Errorf("data must be JSON")
				}
				payload = json.RawMessage(in.Data)
			}
			t, err := c.GetTrigger(ctx, in.Trigger)
			if err != nil {
				return nil, nil, err
			}
			run, err := c.RunTrigger(ctx, t.ID, payload)
			if err != nil {
				return nil, nil, err
			}
			if !in.Wait {
				return text(run), nil, nil
			}
			timeout := time.Duration(in.Timeout) * time.Second
			if timeout <= 0 {
				timeout = 30 * time.Minute
			}
			wctx, cancel := context.WithTimeout(ctx, min(timeout, 2*time.Hour))
			defer cancel()
			run, err = c.WaitForTriggerRun(wctx, t.ID, run, 5*time.Second, nil)
			if err != nil {
				return nil, nil, fmt.Errorf("run %s is still %s: %w", run.ID, run.Status, err)
			}
			return text(run), nil, nil
		})

	desktop.Register(s, func(_ context.Context, sandbox string) (desktop.Desktop, error) {
		if sandbox == "" {
			return desktop.Desktop{}, fmt.Errorf("sandbox is required")
		}
		return desktop.Desktop{Run: desktop.RemoteRunner(c, sandbox)}, nil
	}, true)

	return s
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

func shellQuote(v string) string {
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}
