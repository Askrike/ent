# Commands

## Inside the sandbox

| Command | What it does |
|---|---|
| `expose <port> [--public] [--tcp]` | share a port and print its preview URL, or with `--tcp` a public `host:port` for non-HTTP services (`previews.md`) |
| `share <file>` | print a 7-day download link for a file (`dashboard.md`, Files) |
| `ent-android start / open <url> / stop` | the Android phone, when that tool is on |
| `ent-agent version` | the ent commit this sandbox's agent was built from |
| `ent …` | only with ent in sandboxes or an admin sandbox (`automation.md`) |

## The `ent` CLI on the user's computer

The user installs it with `curl -fsSL $ENT_URL/install-cli.sh | sh` (macOS, Linux, WSL or Git Bash on Windows) or `irm $ENT_URL/install-cli.ps1 | iex` (Windows PowerShell), which signs in and runs `ent setup` by itself; in a terminal without that, `ent login $ENT_URL` approves the device in the browser. `ent setup` connects GitHub and Claude, sets up their local agents and starts a sandbox in one go. The dashboard shows the install command with a macOS / Linux and a Windows tab, preselected from the visitor's browser, in the empty Sandboxes page, a sandbox's Overview (Connect from your machine) and the sign-in card's Copy from a browser step. Every command prints JSON when piped. A sandbox name can be `current`, the last one used in that terminal (`ent use <sandbox>` sets it).

| Area | Commands |
|---|---|
| Sandboxes | `new [name] [--size small/medium/large] [--cpus --memory --disk] [--repo owner/repo] [--from template] [--without tool] [--clean]`, `ls`, `info`, `start`, `stop`, `restart`, `rename`, `fork`, `rm`, `tools`, `share <sandbox> [login] [--role view/use]` (without a login, lists who has access), `unshare <sandbox> <login>`, `leave <sandbox>` |
| Working in one | `ssh` (shell), `exec <sandbox> -- <command>`, `claude` (Claude Code in the sandbox, `-c` continues), `sessions` (pick a session to attach to; `sessions start [--wait] [--model m] [--subagent-model m] "<prompt>"`, `sessions send <id> [--at <time>] [--wait] [--interrupt] "<message>"`, `sessions stop|interrupt <id>`) |
| Files | `push <sandbox> <local> [remote]` into the sandbox, `pull <sandbox> <remote> [local]` out of it (paths relative to `/home/user`, folders included), `ssh-config <sandbox>` for plain ssh, scp, rsync and VS Code or Cursor Remote-SSH |
| Ports | `host <sandbox> <port> [--public]`, `unhost`, `forward <sandbox> <port>[:<local>]` to the user's own localhost, `open` (dashboard, sandbox or port in the browser) |
| Screen | `desktop <sandbox>` opens it in the browser |
| Sign-ins | `signin <request-id> [--from chrome/firefox/safari/brave/edge/arc]` copies a site's cookies from a browser on their computer into the sandbox's Chrome when `request_login` asks |
| Automation | `template save/ls/rm`, `routine create/ls/show/run [--wait]/runs/pause/resume/rm` |
| Account | `config claude / github / git / sandbox-access`, `env`, `status`, `update`, `logout`, `tokens ls / create --expires 30d / revoke / revoke-all` (sign out everywhere) |
| Agents | `agents` or `skills install` (teach local Claude Code, Cursor, Gemini CLI or Codex to use ent), `mcp` (the ent MCP server) |
| Admin | `users`, `worker`, `admin <sandbox>`, `dashboard-link`, `server` |

`ent <command> --help` documents each. The CLI is not in this sandbox unless ent in sandboxes is on, so when the user should run one of these, tell them to run it on their own computer.
