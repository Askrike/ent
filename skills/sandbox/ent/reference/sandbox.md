# The sandbox

## Software

- Ubuntu 24.04, user `user` (home `/home/user`) with passwordless `sudo`, systemd.
- Docker with Compose; Node 24 with pnpm and bun; Python 3.12 with uv and pipx; Go; Rust; build-essential.
- git, gh, ripgrep, jq, ffmpeg, tmux, curl, zip.
- Claude Code, signed in, with auto mode and `/` as an additional directory.
- An XFCE desktop at 1920x1080 on display `:1` with Google Chrome, streamed to the dashboard over noVNC.

## Tools that can be switched per sandbox

On the sandbox's Overview page (or `ent tools`), each can be on or off. When one is off, its MCP server and CLAUDE.md section are absent.

| Tool | What it gives Claude |
|---|---|
| Browser | Playwright MCP (`browser`) on the desktop Chrome, plus `agent-browser` and `playwright-cli` (WebKit and Firefox engines) |
| Chrome DevTools | DevTools MCP (`devtools`): console, network, performance traces, Lighthouse, emulation |
| Android | an Android 14 phone in Docker (`ent-android start`), driven with `agent-device` and `adb`, shown on the desktop |
| Desktop | MCP server (`desktop`) that sees the whole screen and uses mouse and keyboard |

## Chrome

Chrome listens for DevTools on `127.0.0.1:9222`. Its own profile is `~/.config/ent-chrome` and keeps cookies and sign-ins across sessions and restarts. Several sessions share the one Chrome and its profile. The `browser` MCP server gives each session its own window and shows it only the windows it opened (and popups they open), but its cookies are the profile's: a sign-in in one session, by the user or with `fill_secret`, is there for every other session and after restarts, and a site that remembers the device stops asking for codes. Its windows close when the session ends. `agent-browser connect 9222` and ordinary Chrome windows use the same profile.

## Lifecycle

| Event | Files on disk | Running processes | Shared ports | Sessions |
|---|---|---|---|---|
| User closes the dashboard or laptop | kept | keep running | kept | keep working |
| Stop, then start | kept | end | kept | transcripts kept; can be resumed |
| Restart (reboot) | kept | end | kept | same |
| Worker server reboots | kept | end; sandboxes that were running boot again | kept | same |
| Delete | gone | gone | gone | gone |

| Idle for its auto-stop time (only when one is set) | kept | end | kept | transcripts kept; can be resumed |
| Stopped for the server's retention (only when one is set) | gone | gone | gone | gone |

Start takes about three seconds. A stopped sandbox uses disk only.

### Idle auto-stop and retention

What happens to an idle sandbox depends on how the ent server is configured:

- **Auto-stop off (the default for self-hosted servers).** Nothing stops on its own. The sandbox runs until someone stops it.
- **Auto-stop on.** A server default, the owner's default (Settings → Auto-stop) or the sandbox's own value (its page, `ent auto-stop <sandbox> 2h|never|default`) sets an idle time between 5 minutes and 30 days; the sandbox's value wins over the owner's, which wins over the server's. `ent info <sandbox>` and the sandbox's page show which applies; inside a sandbox, `ent info $ENT_SANDBOX_NAME` shows this sandbox's own auto-stop, so check it before answering whether it stops when idle. The sandbox counts as busy while a Claude session in it is working, runs background tasks or has a pending `ScheduleWakeup` or cron job, when someone types in a terminal or uses the desktop (an open but untouched terminal or desktop tab does not count, nor does a session left waiting for an answer), while the CLI, MCP or dashboard calls its exec, file, session or port API, while its previews get traffic, while a routine runs in it, and while its CPU is above 10%. Once none of that happened for the idle time, the control plane shuts it down cleanly, like Stop, and its page says "Stopped after 1 h idle". It starts again as usual, and ent's scheduled messages and routines start it themselves. A long job with no Claude session watching it (a build or training run started with `nohup`) keeps it up only while it uses CPU; for anything that must not be cut off, run `ent auto-stop <sandbox> never` (with the ent CLI) or ask the user to set Auto-stop to Never on the sandbox's page.
- **Retention on.** A sandbox that stays stopped for the server's retention time is deleted with its disk. Its page warns "Deleted on <date> unless started" from 3 days before, and starting it resets the clock. Templates are never deleted. Services that should come back after a boot belong in systemd (or Docker with a restart policy); tmux sessions do not survive.

## Sizes

| Size | vCPU | Memory | Disk |
|---|---|---|---|
| small | 2 | 4 GB | 30 GB |
| medium | 4 | 8 GB | 50 GB |
| large | 8 | 16 GB | 100 GB |

Without a size, a new sandbox gets the server's default: medium unless the admin set another with `ENT_DEFAULT_SIZE`. Custom sizes can be chosen when creating a sandbox, unless the admin turned them off with `ENT_CUSTOM_SIZES=false`; the admin can also replace the sizes on offer with `ENT_SIZES`, and `GET /api/v1/sizes` lists the server's sizes. Every user has a quota of vCPUs, memory and disk set by the admin (or the default quota of a server with open signup). On a server with billing, a start, create or fork can also be refused by billing with a reason and an Open billing link to Settings → Billing, where the person manages their plan. Size is fixed when a sandbox is created: to move to a bigger one, save it as a template and create a new sandbox from the template with a larger size, or `ent new --from <template> --size large`. There is no swap by default. When memory runs out, the kernel kills the biggest process, usually the runaway one. Only that process dies: Claude Code sessions in tmux, including one whose own command ran out of memory, keep running, because each tmux pane is a systemd scope set to `OOMPolicy=continue`. `journalctl --user | grep -i oom` and `sudo dmesg | grep -i 'killed process'` show what was killed.

## Undo

There are no automatic snapshots or point-in-time restores. The ways back are git, a fork taken before a risky change (an exact copy of the disk at that moment), a template version saved earlier, or a backup file. The owner downloads a backup of a stopped sandbox with **Download backup** on its Overview or `ent backup <sandbox> [file]` on their computer: the whole disk, compressed and without empty space, saved only on their computer, never on the server. `ent restore <file> [--name n] [--size s]` uploads it as a new, stopped sandbox. A backup cannot be taken from inside the sandbox it copies, since that sandbox must be stopped.

## Network

Outbound internet works, except TCP ports the ent admin blocked for all sandboxes (a hosted instance often blocks the mail ports 25, 465 and 587; connections to them time out, so send mail through an HTTPS API instead). Sandboxes cannot reach each other, the cloud metadata service, or the user's machine. Inbound traffic arrives only through the preview proxy for shared ports and the public TCP addresses of ports shared with `--tcp` (`previews.md`), download links for files made with `share` (`dashboard.md`), the dashboard terminal and desktop, and `ent ssh`.

## Environment

These variables are set for every login shell (from `/etc/ent/env`, loaded by `/etc/profile.d/ent.sh`):

| Variable | Meaning |
|---|---|
| `ENT_URL` | the dashboard, $ENT_URL |
| `ENT_SANDBOX_NAME`, `ENT_SANDBOX_ID` | this sandbox ($ENT_SANDBOX_NAME, $ENT_SANDBOX_ID) |
| `ENT_PREVIEW_DOMAIN` | the domain previews live under ($ENT_PREVIEW_DOMAIN) |
| `__VITE_ADDITIONAL_SERVER_ALLOWED_HOSTS`, `RAILS_DEVELOPMENT_HOSTS` | let Vite and Rails dev servers accept preview hostnames |
| `ANDROID_SERIAL` | the Android phone, when that tool is on |
| `ENT_SANDBOX_TOKEN` | only with ent in sandboxes or admin sandboxes (`automation.md`) |
| the user's own variables | from Settings → Environment |

Claude Code also sets `CLAUDE_CODE_SESSION_ID` for the current session. A systemd service gets these by running its command through `bash -lc`.

## Where things are

- `~/.ent/uploads/<folder>/<name>`: files the user attached in the dashboard.
- `~/.claude/projects/*/<session-id>.jsonl`: Claude session transcripts, which the dashboard reads.
- `~/.claude/skills/`: skills, including this one, rewritten by ent each time the sandbox is configured.
- `/etc/claude-code/CLAUDE.md`: the instructions ent gives every Claude here.
- `/etc/ent/env`: the environment above.
- Repositories chosen when the sandbox was created are cloned into `/home/user/<repo>`.

## The agent

`ent-agent` runs as a service. The control plane sends it configuration on every boot and whenever settings change (tools, Claude account, environment variables, rename). A rename changes the hostname, `/etc/hostname` and `/etc/hosts` right away, without a restart, and `$ENT_SANDBOX_NAME` in new shells; Chrome keeps running. `ent-agent version` prints the ent commit it was built from. It updates itself when the control plane is deployed.
