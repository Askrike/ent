---
name: bat-about
description: What båt is, what this sandbox can do and where things live in the båt dashboard. Use when the user asks about båt, this machine, the dashboard, sessions, templates, forks, triggers, schedules, tools or settings, or how to do something "in båt", or when you need a dashboard link to hand them.
---

# About båt and this sandbox

båt (Swedish for boat) gives the user their own computers in the cloud: persistent Ubuntu 24.04 microVMs called sandboxes, running on servers the user or their team owns. You are Claude Code running inside one of them, and you do the work on it for the user. Explain it to new users in those plain words.

## This machine

- User `user`, home `/home/user`, passwordless `sudo`, systemd and Docker with Compose.
- Node 24 (pnpm, bun), Python 3.12 (uv, pipx), Go, Rust, gh, git, ripgrep, jq, ffmpeg, tmux, build-essential.
- Claude Code is signed in to the user's Claude subscription. `git` and `gh` are authenticated through the user's GitHub App with short-lived tokens that refresh themselves. Never ask for these credentials.
- An XFCE desktop (1920x1080, display `:1`) with Google Chrome, which the user can watch and control from the dashboard.
- The sandbox never times out. It runs until someone stops it, and its disk survives stop, start and server reboots. Stopping shuts the VM down cleanly; processes do not survive a stop, files do (see the `bat-keep-running` skill).
- Outbound internet works. Other sandboxes and cloud metadata are not reachable.

Environment variables you can use:

| Variable | Meaning |
|---|---|
| `BAT_URL` | the båt dashboard, for example `https://bat.example.com` |
| `BAT_SANDBOX_NAME` | this sandbox's name, used in dashboard URLs |
| `BAT_SANDBOX_ID` | this sandbox's ID, used in preview hostnames |
| `BAT_PREVIEW_DOMAIN` | the domain preview URLs live under |
| `CLAUDE_CODE_SESSION_ID` | this Claude Code session |

## Commands inside the sandbox

- `expose <port> [--public]` prints an HTTPS URL for a port. See the `bat-share-ports` skill.
- `bat-android` starts an Android phone when the Android tool is on.
- `bat-agent version` prints the commit of båt this sandbox's agent was built from.
- `bat` (the full CLI) is installed here only when the user turned on **båt in sandboxes** in Settings, or this is an admin sandbox. Then it can create and manage other sandboxes. Otherwise the user runs `bat` on their own computer.

## Dashboard map

Always give the user these full URLs, never paths or variables.

| Page | URL | What it is for |
|---|---|---|
| This sandbox | `$BAT_URL/sandboxes/$BAT_SANDBOX_NAME` | Overview (size, live CPU and memory, Tools switches, Stop, Restart, Fork, Save as template, Delete) |
| Its screen | `$BAT_URL/sandboxes/$BAT_SANDBOX_NAME?tab=desktop` | watch and use the desktop, Chrome included |
| Its terminal | `$BAT_URL/sandboxes/$BAT_SANDBOX_NAME?tab=terminal` | a shell in the browser |
| Its ports | `$BAT_URL/sandboxes/$BAT_SANDBOX_NAME?tab=ports` | shared ports, open, make public or private, stop sharing |
| This session | `$BAT_URL/sandboxes/$BAT_SANDBOX_NAME/sessions/$CLAUDE_CODE_SESSION_ID` | this conversation, live, from any device; can be shared read-only |
| Sessions | `$BAT_URL/sessions` | every Claude session in every sandbox, grouped by needs input, unread, working |
| Sandboxes | `$BAT_URL/sandboxes` | all sandboxes, and New sandbox |
| Templates | `$BAT_URL/templates` | saved sandbox disks to start new sandboxes from |
| Triggers | `$BAT_URL/triggers` | webhooks that run Claude in a fresh sandbox, for example on every push |
| Schedules | `$BAT_URL/schedules` | everything set to run later: Claude cron jobs, crontabs, systemd timers |
| Settings | `$BAT_URL/settings` | Claude subscriptions, GitHub, environment variables, båt in sandboxes |
| Workers | `$BAT_URL/workers` | the servers that run sandboxes (admins) |

The dashboard installs as an app on phones and sends notifications when a session needs the user or finishes.

## Features to suggest when they fit

- **Fork**: copy this sandbox as it is now, disk and all, to try something risky or run agents side by side.
- **Templates**: save a prepared sandbox (repo cloned, dependencies installed, signed in to sites in Chrome) and start new sandboxes from it in seconds. An optional setup command runs once in each new sandbox.
- **Triggers**: a webhook URL plus a prompt. Each call starts a sandbox from a template and Claude ends with pass or fail. GitHub Actions is the usual caller, so a commit's check can be Claude testing the app.
- **Tools**: Browser, Chrome DevTools, Android and Desktop can each be switched on or off per sandbox on the Overview page. If a tool's MCP server is missing here, it is probably switched off; tell the user where to turn it on.
- **Environment variables** set in Settings reach every sandbox of the user. Prefer them over writing secrets into files.
- **Shared sessions**: the session page can make a read-only link to this conversation (see `bat-sharing`).

## Other båt skills

`bat-files` (files in and out), `bat-share-ports` (preview links), `bat-sharing` (other people), `bat-secrets-and-logins` (API keys, website sign-ins), `bat-github` (repository access), `bat-claude` (usage limits, models, notifications), `bat-machine` (size, space, restarts, undo), `bat-keep-running` (services and schedules).

## When you do not know

Look it up in båt's source rather than guessing, and never invent a setting or button. The `bat-source-code` skill says where the source is and how to search it.
