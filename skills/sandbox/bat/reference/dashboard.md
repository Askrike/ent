# The dashboard

The dashboard is at $BAT_URL. It works on phones and installs as an app (on iPhone: Safari → Share → Add to Home Screen). Give users full URLs like the ones below, never paths or variables.

## Pages

| Page | URL | What is there |
|---|---|---|
| Sandboxes | $BAT_URL/sandboxes | every sandbox of the user with its state; New sandbox (name, size or custom size, repositories to clone, template to start from, tools) |
| A sandbox | $BAT_URL/sandboxes/$BAT_SANDBOX_NAME | tabs Overview, Terminal, Desktop, Ports, and its sessions |
| Overview | (default tab) | worker, size, repositories, template it came from, live CPU and memory charts (1h, 6h, 24h) and disk, connect snippets for the CLI, Tools switches; actions Stop or Start, Restart, Fork, Save as template, Rename, Delete |
| Terminal | $BAT_URL/sandboxes/$BAT_SANDBOX_NAME?tab=terminal | a shell as `user`, with an extra keys row on phones |
| Desktop | $BAT_URL/sandboxes/$BAT_SANDBOX_NAME?tab=desktop | the live screen, which the user can click and type on |
| Ports | $BAT_URL/sandboxes/$BAT_SANDBOX_NAME?tab=ports | ports that are listening and ports that are shared; share, open, switch private or public, stop sharing (`previews.md`) |
| Sessions | $BAT_URL/sessions | every Claude session in every sandbox, grouped as needs input, unread, working, today; start a new session |
| A session | $BAT_URL/sandboxes/$BAT_SANDBOX_NAME/sessions/<session-id> | the live transcript and a message box |
| Templates | $BAT_URL/templates | saved templates and their versions |
| Schedules | $BAT_URL/schedules | a timeline for the next 24 hours or 7 days of Claude cron jobs, crontab entries and systemd timers in every sandbox |
| Triggers | $BAT_URL/triggers | webhooks that run Claude, their runs and verdicts |
| Settings | $BAT_URL/settings | tabs Account, GitHub, Claude Code, Notifications, Session model, båt in sandboxes, Git identity, Environment, API tokens; admins also see Workers and Users |

## Sessions

- **Starting one**: from the Sessions page or a sandbox, choose the sandbox, a folder and a model, write a prompt, and optionally attach files.
- **The transcript** streams live, with tool calls and images. Links to `http://localhost:<port>` open that port through a private preview, and links to other sessions show as chips with their title and status.
- **The message box** sends to the running Claude at any time. It has a model picker and an attach button (paperclip): files and images can be picked, pasted or dropped, and phones can take a photo. Each file can be up to 50 MB and lands in `~/.bat/uploads/<folder>/<name>`; its path goes into the message.
- **The header** has Terminal (a shell docked under the transcript, Ctrl+`), Desktop, Resume in terminal (`bat sessions -s <sandbox> <id>` from the user's computer), Share (a live read-only link that works without an account, revocable), Archive, and for archived sessions Restore and Delete.
- Sessions keep running when nobody is watching, and stay listed until archived or deleted.

## Notifications

Settings → Notifications switches on push notifications for the device being used. They arrive when a session needs the user or finishes. On an iPhone the dashboard must be installed to the home screen and opened from there first. There are no text messages or emails.

## What the dashboard cannot do

It cannot download arbitrary files from a sandbox, resize a sandbox, restore a snapshot, or let another user into someone's sandbox.
