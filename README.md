<p align="center">
  <img src="docs/assets/hero.svg" alt="båt.dev — self-hosted cloud sandboxes for coding agents" width="100%">
</p>

<p align="center">
  <a href="#quickstart"><b>Quickstart</b></a> ·
  <a href="#the-cli"><b>CLI</b></a> ·
  <a href="#mcp-server-and-skills"><b>MCP &amp; skills</b></a> ·
  <a href="#how-it-works"><b>How it works</b></a> ·
  <a href="#configuration"><b>Configuration</b></a>
</p>

<p align="center">
  <a href="https://github.com/anforsm/bat.dev/actions/workflows/ci.yml"><img src="https://github.com/anforsm/bat.dev/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <img src="https://img.shields.io/badge/go-1.27-00ADD8?logo=go&logoColor=white" alt="Go 1.27">
  <img src="https://img.shields.io/badge/hypervisor-cloud--hypervisor-4da3ff" alt="Cloud Hypervisor">
  <img src="https://img.shields.io/badge/license-MIT-lightgrey" alt="MIT">
</p>

---

**båt** (Swedish for *boat*) turns the Linux servers you already own into a private cloud of **persistent microVM sandboxes for coding agents**. Every sandbox is a full Ubuntu machine that is ready in about 3 seconds and already set up:

- **Claude Code is signed in to your subscription.** No `/login` dance in every VM.
- **`git` and `gh` are authenticated to your repositories** through your own GitHub App, with short-lived tokens that rotate automatically.
- **A desktop with Chrome** that you can watch from the dashboard and that agents can drive.

You control it all from a **CLI**, an **MCP server**, **agent skills** and a **web dashboard**.

To add a server, run one command on it. The server registers itself with your control plane, and from then on its CPU and RAM are sandbox capacity. You pay no per-minute pricing and hit no one-hour timeouts. Sandboxes keep running until you stop them.

```console
$ bat new --repo you/app
› creating salty-sloop on hetzner-ax102 (4 vCPU, 8 GB RAM, 50 GB disk)
✓ salty-sloop is running (18s)

$ bat prompt salty-sloop --cwd app "fix the flaky auth test and open a PR"
› claude · claude-opus-5-5 · /home/user/app
⏺ Bash(npm test -- auth)
⏺ Edit(src/auth/session.test.ts)
⏺ Bash(gh pr create --fill)
Opened https://github.com/you/app/pull/42
› done in 94.2s · 12 turns
```

<p align="center">
  <img src="docs/screenshots/dashboard-sandboxes.png" alt="The båt dashboard: sandboxes across two workers, with the session inbox in the sidebar" width="100%">
</p>

## Features

|  |  |
|---|---|
| **Real VMs, not containers** | Each sandbox is a [Cloud Hypervisor](https://www.cloudhypervisor.org) microVM with its own kernel, systemd, Docker, sudo and a persistent disk. Agents can install anything, run `docker compose`, and reboot. |
| **Self-registering workers** | `curl …/install.sh \| sudo sh -s -- --token …` turns any KVM-capable Linux box into a worker. Workers only make an outbound connection, so they work behind NAT, at home, or on a Hetzner box. |
| **Claude Code, signed in** | Click **Sign in with Claude** in Settings (or run `bat config claude`) and approve access once. The server keeps a one-year subscription token. Every sandbox gets it, with onboarding prompts skipped and Claude Code starting in auto mode. |
| **GitHub, automatically** | One click creates a private GitHub App for your server. Sandboxes clone, push and open PRs with installation tokens that expire after an hour and are refreshed automatically. Install the app on your organizations too (Settings → Add organization) and their repositories work the same way, including `git@github.com:` URLs. |
| **Browser use** | XFCE and Chrome in every VM, streamed into the dashboard over noVNC. Claude Code inside drives that Chrome through a preconfigured Playwright MCP: it clicks, types, fills in forms and takes screenshots, so you can hand it browser QA and user simulations and watch them live. Turn it off with `bat config browser off` or in Settings. Claude in Chrome is preinstalled too. |
| **Desktop use** | Beyond the browser, agents can use any GUI app on the sandbox desktop. The `desktop` MCP server inside the VM, and `desktop_*` tools plus `bat desktop screenshot\|click\|type\|key\|scroll\|drag\|launch\|windows\|focus` from outside, take screenshots and drive the mouse and keyboard. Turn it off with `bat config desktop off` or in Settings. |
| **Admin sandbox** | Switch **Admin sandbox** on in a sandbox's Overview tab (or run `bat admin <sandbox> on`) and its token gets full account access instead of being limited to the sandboxes it created. Inside it, `bat dashboard-link` prints a one-time URL, valid for one minute, that signs a browser in to the dashboard without a password, so Claude Code can browse and change Settings itself. Only one you trust should be an admin. |
| **Sessions on your phone** | The Sessions page lists every Claude Code session in every running sandbox and streams each transcript live, tool calls included. Type into a running session from the page. The dashboard is an installable web app, so Add to Home Screen gives you a phone app for keeping an eye on your agents, and Settings → Notifications pings that phone when a session needs you or finishes. |
| **Fork a sandbox** | `bat fork salty-sloop` copies a sandbox's disk into a new sandbox on the same worker. Set an environment up once (dependencies installed, database seeded, Claude briefed), then fork it for every agent you fan out, or fork before trying something risky. Forking a running sandbox pauses writes to its disk while the copy is made; nothing in it restarts. |
| **Templates** | `bat template save salty-sloop web-stack` freezes a sandbox's disk as a named template, and `bat new --from web-stack` starts new sandboxes from it. Changing the sandbox afterwards never changes the template; saving again makes the next version, and sandboxes made from older versions keep their own copy. An optional `--setup` command (say `cd ~/app && git pull && npm ci`) runs once in every new sandbox after its first boot. The copy never boots, so it needs disk but no memory. |
| **Triggers** | A webhook URL that runs Claude in a fresh sandbox made from a template whenever something POSTs to it, for example GitHub Actions on every push. Claude reports pass or fail, and the workflow's check turns green or red. See [Triggers](#triggers). |
| **Schedules** | The Schedules page (or `bat schedules`) shows everything set to run later in your sandboxes on one timeline: Claude's cron jobs, crontab entries and systemd timers. It warns when a Claude job will not fire because the session that made it has ended. |
| **Preview URLs** | `bat host salty-sloop 3000` gives you `https://<id>-3000.your.domain` with automatic HTTPS. Links are private by default (signed), or public if you choose. |
| **Built for agents** | Every command emits JSON when piped. There is an MCP server with sandbox tools, plus skills that teach Claude Code to fan out work across sandboxes. |
| **Teams, with quotas** | Everyone signs in with GitHub. The admin adds the GitHub usernames they trust on the Users page (or with `bat users add`) and gives each person a quota of vCPUs, memory and disk. Each user connects their own Claude subscription and installs the GitHub App on their own account, so their sandboxes carry only their credentials. The admin sees and manages every sandbox. |
| **One binary** | `bat` is the CLI, the control plane (`bat server`) and the worker (`bat worker`). Go, SQLite, no Kubernetes. |

<table>
  <tr>
    <td width="78%"><img src="docs/screenshots/dashboard-sessions.png" alt="Sessions page listing Claude Code sessions from several sandboxes, grouped into Needs input, Unread, Working and Today"></td>
    <td width="22%"><img src="docs/screenshots/dashboard-phone-session.png" alt="A Claude Code session transcript on a phone, with the message composer and the bottom navigation bar"></td>
  </tr>
  <tr>
    <td align="center"><sub>Every Claude Code session in every sandbox, on one page</sub></td>
    <td align="center"><sub>A session on your phone</sub></td>
  </tr>
</table>

<p align="center">
  <img src="docs/screenshots/dashboard-schedules.png" alt="Schedules page with a 24-hour timeline of Claude cron jobs, crontab entries and systemd timers across sandboxes" width="80%">
</p>

## Quickstart

You need:

- **A control plane host.** Any small VPS or server with a domain name pointed at it. It can be the same machine as a worker.
- **One or more workers.** Linux servers with KVM: bare metal, or a VM with nested virtualization. x86-64 and arm64 are supported.

### 1. Run the control plane

Point `bat.example.com` **and** `*.bat.example.com` (used for preview URLs) at your server, then:

```sh
curl -fsSL https://raw.githubusercontent.com/anforsm/bat.dev/main/deploy/docker/docker-compose.yml -o docker-compose.yml
sed -i 's/bat.example.com/bat.yourdomain.com/' docker-compose.yml
docker compose up -d
```

The container gets Let's Encrypt certificates for the dashboard and for every preview subdomain automatically. Open `https://bat.yourdomain.com`, create the GitHub App it asks for, and sign in with GitHub. The first account to sign in becomes the admin. To be sure nobody else claims it first, set `BAT_ADMIN_GITHUB=<your-username>` in `docker-compose.yml`.

<details>
<summary>Without Docker</summary>

```sh
git clone https://github.com/anforsm/bat.dev && cd bat.dev
make dist && (cd web && pnpm install)
sudo ./dist/bat-linux-amd64 server \
  --url https://bat.yourdomain.com --addr :443 --tls \
  --data /var/lib/bat-server --dist-dir ./dist --web-dir ./web
```

The dashboard needs Node 24. A systemd unit is in [`docs/self-hosting.md`](docs/self-hosting.md).

</details>

<details>
<summary>Behind Caddy, Traefik or Cloudflare</summary>

Run `bat server --url https://bat.yourdomain.com --addr :8080` and proxy both `bat.yourdomain.com` and `*.bat.yourdomain.com` to it, with WebSockets enabled. An on-demand-TLS Caddy setup is in [`deploy/docker/docker-compose.caddy.yml`](deploy/docker/docker-compose.caddy.yml). Caddy calls `/api/v1/tls/ask` so it only issues certificates for real sandboxes.

</details>

### 2. Add a worker

In the dashboard, open **Workers → Add worker**, or run `bat worker add` from a logged-in CLI. Copy the command onto your Linux server:

```sh
curl -fsSL https://bat.yourdomain.com/install.sh | sudo sh -s -- --token batjoin_…
```

<p align="center">
  <img src="docs/screenshots/dashboard-add-worker.png" alt="Add worker dialog with the one-line install command" width="80%">
</p>

<p align="center">
  <img src="docs/screenshots/dashboard-workers.png" alt="Workers page with two online workers and their CPU, memory and disk allocation" width="80%">
</p>

The script installs `qemu-utils`, `nftables` and the `bat` binary, downloads Cloud Hypervisor and its UEFI firmware, registers the server, and starts the `bat-worker` systemd service. The worker then **builds the sandbox image** from the official Ubuntu 24.04 cloud image, which takes about 10–15 minutes once per worker. You can watch the progress in the dashboard.

### 3. Install the CLI

```sh
curl -fsSL https://bat.yourdomain.com/install-cli.sh | sh
bat login bat.yourdomain.com
```

`bat login` opens your browser to approve the device, the same flow as `gh auth login`.

### 4. Connect Claude and GitHub

```sh
bat config claude               # sign in with Claude in your browser, once
bat config github               # opens Settings → "Create GitHub App", then pick repositories
bat config browser on           # browser use for Claude Code (on by default)
```

<p align="center">
  <img src="docs/screenshots/dashboard-settings.png" alt="Settings with GitHub connected and a Claude subscription in use, showing its usage limits" width="80%">
</p>

### 5. Go

```sh
bat new --repo you/app          # create a sandbox with your repo cloned
bat ssh                         # no name needed: the last sandbox made in this terminal is "current"
bat exec current -- npm test    # current works anywhere a sandbox name does
bat use salty-sloop             # switch this terminal's current sandbox
bat claude                      # Claude Code in it; takes claude's own options
bat claude -c                   # get back to the latest session (-r to pick one)
bat desktop salty-sloop         # watch the desktop in your browser
bat fork salty-sloop            # copy it, disk and all, to try something risky or fan out agents
```

## The CLI

```text
Sandboxes:
  new          Create a sandbox (--size, --repo, -e KEY=VALUE, --worker), or --from a template
  fork         Copy a sandbox, disk and all: files, packages, checkouts and Claude
               history carry over, the copy boots fresh. Running sandboxes keep running
  template     save · ls · rm: freeze a sandbox's disk as a versioned template that new
               sandboxes and trigger runs start from, with an optional --setup command
  ls           List sandboxes
  info         Show details about a sandbox
  start/stop   Start or shut down (disks persist)
  restart      Reboot
  rm           Delete a sandbox and its disk
  rename       Rename a sandbox
  use          Make a sandbox current in this terminal; commands use it when you leave the name out
  admin        Give a sandbox's token full account access (on/off)

Working inside a sandbox:
  ssh          Shell (or `bat ssh box -- htop`); --stdio for ssh ProxyCommand
  exec         Run a command and stream output; exit code is passed through
  claude       Claude Code with claude's own options: -c attaches to the latest session,
               -r picks one, --bg starts one detached, -p prints. Sessions run in tmux,
               so detach with ctrl-b d and they keep working
  sessions     Pick a session to open (--all for every sandbox, --list to print); archive,
               restore and rm manage them. Claude that sits idle for 30 minutes with nothing
               running or scheduled is stopped, and the next message resumes it
  trigger      Webhooks that run Claude in a sandbox from a template, a fork or a sandbox:
               create · ls · run (--wait) · runs ·
               rotate · enable · disable · rm, and `report pass|fail` for Claude inside a run
  schedules    Everything set to run later: Claude's CronCreate jobs, crontab entries and
               systemd timers (--all for every sandbox). Also on the dashboard's Schedules page
  prompt       Give Claude a task and stream what it does (--continue, --raw); piped, one JSON result
  push / pull  Copy files and directories in and out, like cp (push skips git-ignored files)
  host         HTTPS URL for a port (--public); `unhost` to stop
  forward      Tunnel a sandbox port to localhost
  desktop      Open the desktop (XFCE + Chrome) in your browser
  open         Open the dashboard, a sandbox or a port
  ssh-config   Emit an OpenSSH entry for VS Code / Cursor Remote-SSH

Setup and administration:
  login        Device-flow login to your server (logout forgets it)
  dashboard-link  One-time URL that signs a browser in to the dashboard
  status       Server, workers and integrations at a glance
  worker       add · ls · drain · resume · rm · rebuild-image · join · run · leave
  users        ls · add · quota · rm (admin only)
  config       claude · github · git · browser · desktop · sandbox-access
  env          Environment variables injected into every sandbox
  mcp          MCP server over stdio (`bat mcp install` registers it with Claude Code)
  skills       Install the agent skills into ~/.claude/skills
  update       Update the CLI to the version your server runs
  server       Run the control plane
```

Every command accepts `--json` and switches to JSON automatically when its output is piped. That makes `bat` easy to script and easy for agents to drive.

```sh
bat ls | jq -r '.[] | select(.state=="running") | .name'
```

**VS Code / Cursor:** `bat ssh-config salty-sloop >> ~/.ssh/config`, then connect to `bat-salty-sloop` with Remote-SSH. The connection is tunnelled through the control plane, so no ports are opened on the worker.

## MCP server and skills

```sh
bat mcp install       # claude mcp add --scope user bat -- bat mcp
bat skills install    # writes the skills to ~/.claude/skills
```

The **MCP server** gives any MCP client these tools: `create_sandbox` (with `from` to start from a template), `fork_sandbox`, `save_template`, `list_templates`, `list_sandboxes`, `get_sandbox`, `start_sandbox`, `stop_sandbox`, `delete_sandbox`, `exec`, `write_file`, `read_file`, `host_port`, `prompt_claude`, `list_workers`, `list_triggers`, `create_trigger` and `run_trigger`, plus `desktop_screenshot`, `desktop_click`, `desktop_move`, `desktop_drag`, `desktop_scroll`, `desktop_type`, `desktop_key`, `desktop_launch`, `desktop_windows` and `desktop_focus` for the sandbox desktop.

The **skills** teach Claude Code how to use båt well:

| Skill | What it covers |
|---|---|
| `bat-sandboxes` | Creating sandboxes, exec, push/pull, ports, conventions |
| `bat-parallel-agents` | Fanning a task out to N sandboxes, each running its own Claude Code, and collecting the PRs |
| `bat-preview-apps` | Running dev servers and sharing preview URLs |
| `bat-desktop` | Driving Chrome on the desktop and turning on Claude in Chrome |

Ask your local Claude *"spin up three sandboxes and have each one try a different fix for issue #12"*, and it will.

## Inside a sandbox

<p align="center">
  <img src="docs/screenshots/dashboard-sandbox.png" alt="Sandbox overview with size, live memory, disk and load, and the Stop, Restart, Fork and Delete actions" width="100%">
</p>

| | |
|---|---|
| OS | Ubuntu 24.04, user `user` with passwordless sudo, systemd |
| Languages | Node 24 (pnpm, bun), Python 3.12 (uv, pipx), Go, Rust |
| Tools | Docker + Compose, git, gh, ripgrep, jq, ffmpeg, tmux, build-essential |
| Agents | Claude Code (signed in), Playwright MCP wired to the desktop Chrome |
| Desktop | XFCE at 1920×1080 on `:1`, Google Chrome, Claude in Chrome extension |
| Network | Private IP, outbound internet, cloud metadata blocked, sandboxes isolated from each other |
| Helpers | `expose <port>` prints a preview URL; GitHub tokens refresh automatically |

Sandboxes have no TTL. Stopping one shuts the VM down cleanly and keeps the disk. Starting it again boots from the same disk in about three seconds. If a worker reboots, the sandboxes that were running come back up.

<table>
  <tr>
    <td width="50%"><img src="docs/screenshots/dashboard-terminal.png" alt="Terminal tab showing git log and a passing test run inside the sandbox"></td>
    <td width="50%"><img src="docs/screenshots/dashboard-desktop.png" alt="Desktop tab showing the sandbox's XFCE desktop with Chrome open on a checkout page"></td>
  </tr>
  <tr>
    <td align="center"><sub>A real shell in the VM, in your browser</sub></td>
    <td align="center"><sub>The sandbox desktop: Chrome, driven by Claude through the browser MCP</sub></td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/screenshots/dashboard-session.png" alt="A Claude Code session transcript with grouped tool calls, a browser screenshot and the message composer"></td>
    <td width="50%"><img src="docs/screenshots/dashboard-fork.png" alt="Fork dialog that copies salty-sloop into a new sandbox"></td>
  </tr>
  <tr>
    <td align="center"><sub>A Claude Code session, live, with a box to type into it</sub></td>
    <td align="center"><sub>Fork a sandbox, disk and all, from its page or with <code>bat fork</code></sub></td>
  </tr>
</table>

**Claude in Chrome.** The setup token is enough for Claude Code, but the Chrome extension needs a full claude.ai login. Open the desktop, sign in to the extension, then run `claude` → `/login` once in that sandbox. From then on `claude --chrome` works there. Agents that only need a browser can use the preconfigured `browser` MCP server without any login.

## Triggers

A trigger is *when* (a webhook), *where* (a sandbox) and *what* (a Claude prompt). GitHub decides when: a workflow with `on: push`, `pull_request`, `paths`, `schedule` or `workflow_dispatch` POSTs to the trigger's URL, and the job's result becomes the commit's check. båt is where the work happens.

QA on every push, for example:

1. Prepare a sandbox once: clone the repository, install dependencies, seed a database and sign in to the app in the sandbox's Chrome. Then save it as a template. The template is a frozen copy, so you can keep working in the sandbox without changing what CI gets; save again when you want CI to pick up your changes, and each save becomes the next version. New sandboxes copy the disk but boot fresh, so the prompt says how to start the app. The optional setup command runs before Claude starts, and a failed setup fails the run with its output as the summary:

   ```sh
   bat template save web web-stack --setup 'cd ~/app && git pull && npm ci'
   ```
2. Make the trigger. Every push gets a fresh sandbox from the template's current version, which is stopped again when Claude is done (`--cleanup delete` removes it instead, `keep` leaves it running). The run list shows which template version each run used. `--fork <sandbox>` forks a sandbox as it is at that moment instead, and `--sandbox <sandbox>` runs Claude in the sandbox itself:

   ```sh
   bat trigger create qa --template web-stack --cwd ~/app --prompt 'Fetch and check out {{sha}} ({{ref}}, pushed by {{pusher}}). Start the app, use the browser to test sign-up, login and checkout like a real user, and fix nothing: report what works and what breaks, with screenshots.'
   ```

   `{{path.to.field}}` placeholders are filled from the event's JSON. The payload itself is always appended to the prompt as untrusted data, so text in a commit message is never taken as instructions, and Claude is asked to finish with `bat trigger report pass|fail "<summary>"`. While a run is active, further events are skipped unless the trigger was made with `--parallel`.
3. The command prints the webhook URL once (`bat trigger rotate qa` makes a new one). Store it as the repository secret `BAT_TRIGGER_URL` and add `.github/workflows/bat-qa.yml`:

   ```yaml
   name: båt QA
   on: push
   jobs:
     qa:
       runs-on: ubuntu-latest
       timeout-minutes: 130
       steps:
         - name: Run the båt trigger and wait for Claude's verdict
           env:
             BAT_TRIGGER_URL: ${{ secrets.BAT_TRIGGER_URL }}
             EVENT: ${{ toJSON(github.event) }}
           run: |
             payload=$(jq -n --arg sha "$GITHUB_SHA" --arg ref "$GITHUB_REF" --arg repository "$GITHUB_REPOSITORY" --arg pusher "$GITHUB_ACTOR" --argjson event "$EVENT" '{sha: $sha, ref: $ref, repository: $repository, pusher: $pusher, compare: $event.compare}')
             fired=$(curl -fsS -X POST -H 'Content-Type: application/json' --data "$payload" "$BAT_TRIGGER_URL")
             status_url=$(echo "$fired" | jq -r '.statusUrl // empty')
             [ -n "$status_url" ] || { echo "båt skipped this push: another run is still active"; exit 0; }
             while sleep 15; do
               run=$(curl -fsS "$status_url") || continue
               status=$(echo "$run" | jq -r .status)
               case "$status" in finished|failed) break ;; esac
             done
             outcome=$(echo "$run" | jq -r .outcome)
             session=$(echo "$run" | jq -r '.sessionUrl // empty')
             summary=$(echo "$run" | jq -r '.summary // .error // empty')
             echo "Claude session: $session"
             echo "$summary"
             { echo "### båt: $outcome"; echo; echo "$summary"; if [ -n "$session" ]; then echo; echo "[Open the Claude session]($session)"; fi; } >> "$GITHUB_STEP_SUMMARY"
             [ "$outcome" = pass ]
   ```

The hook answers `202` with a run id and a `statusUrl` that the same secret URL authorizes, so the job can poll without a båt login. The job log and summary link to the Claude session, which also shows up on the Sessions page and in push notifications. `bat trigger run qa --data '{"sha":"abc123"}' --wait` does the same from a terminal and exits 0 on pass, 1 on fail and 2 when there is no verdict. The dashboard's Triggers page lists every run with its outcome.

<table>
  <tr>
    <td width="50%"><img src="docs/screenshots/dashboard-triggers.png" alt="Triggers page listing three triggers with their target sandbox, last run and an on/off switch"></td>
    <td width="50%"><img src="docs/screenshots/dashboard-trigger.png" alt="The qa trigger: a running run and earlier runs marked Pass or Fail with Claude's summaries, its settings, and the GitHub Actions setup card"></td>
  </tr>
  <tr>
    <td align="center"><sub>Every trigger and its last run</sub></td>
    <td align="center"><sub>One trigger: runs with Claude's verdicts, and how to wire it to GitHub Actions</sub></td>
  </tr>
</table>

## How it works

```mermaid
flowchart LR
  subgraph you[Your machine]
    cli[bat CLI / MCP]
    browser[Dashboard in browser]
  end
  subgraph cp[Control plane: bat server]
    api[REST + WebSocket API]
    db[(SQLite)]
    proxy[Preview proxy<br/>*.bat.example.com]
    web[Dashboard<br/>Remix 3]
  end
  subgraph w1[Worker: bat worker]
    agentw[Worker daemon]
    ch1[cloud-hypervisor]
    ch2[cloud-hypervisor]
  end
  subgraph vm[Sandbox microVM]
    ga[bat-agent]
    claude[Claude Code]
    desk[XFCE + Chrome]
  end
  cli -- HTTPS / WSS --> api
  browser -- HTTPS / WSS --> web
  web --> api
  api --- db
  agentw -- "outbound WSS + yamux" --> api
  agentw --> ch1 & ch2
  ch1 -. "virtio-vsock" .- ga
  proxy --> api
```

- **Control plane (`bat server`)** is one Go process with a SQLite database. It serves the REST API, the dashboard (a [Remix 3](https://remix.run) app it supervises), the install scripts and binaries, and a reverse proxy for preview URLs. It also manages TLS through ACME.
- **Workers (`bat worker`)** register with a single-use join token, which is swapped for a long-lived node credential. Each worker holds **one outbound WebSocket** to the control plane, multiplexed with yamux. Control messages travel over one stream, and every terminal, exec, port forward or VNC session gets a stream of its own. Workers need no inbound ports.
- **Sandboxes** are Cloud Hypervisor VMs that boot the image's kernel directly, without firmware, a bootloader or cloud-init: the IP address and hostname are passed on the kernel command line and applied by the guest agent before systemd brings up the network. Each one gets a qcow2 copy-on-write overlay on top of the worker's base image and a TAP device on an isolated bridge with nftables NAT. A sandbox goes from `bat new` to running in about 3 seconds. A guest agent listens on **virtio-vsock** and handles exec/PTY, TCP forwarding, configuration and stats. Nothing inside the VM is reachable from the network unless you publish it.
- **Credentials** are pushed to the guest agent over vsock when the sandbox boots: the active Claude account as Claude Code's login file (`~/.claude/.credentials.json`, rewritten on every switch so running sessions follow it, and left alone if you run `/login` inside the sandbox), plus your git identity and environment variables. GitHub tokens are never stored in the VM long-term. A git credential helper and a background refresher fetch fresh installation tokens through a metadata endpoint on the worker, which only answers that sandbox's own IP.
- **The base image** is built on each worker. A builder VM boots the Ubuntu cloud image and runs [`provision.sh`](internal/worker/image/provision.sh), and the resulting disk becomes the base image. Edit the script and run `bat worker rebuild-image` to customise it. Workers rebuild the image automatically when an upgrade changes the script (set `BAT_AUTO_REBUILD_IMAGE=0` to turn that off). Sandboxes created on an older image keep using it.

## Configuration

`bat server` flags. Each one can also be set with the environment variable shown in parentheses.

| Flag | Default | |
|---|---|---|
| `--url` (`BAT_PUBLIC_URL`) | *required* | Public URL of the control plane |
| `--addr` (`BAT_ADDR`) | `:8080` | Listen address (use `:443` with `--tls`) |
| `--tls` (`BAT_TLS=1`) | off | Automatic Let's Encrypt certificates for the URL host and preview hosts |
| `--data` (`BAT_DATA_DIR`) | `./bat-data` | Database and certificate cache |
| `--preview-domain` (`BAT_PREVIEW_DOMAIN`) | URL host | Domain for `<id>-<port>.<domain>` previews |
| `--web-dir` (`BAT_WEB_DIR`) | | Dashboard directory to run with Node 24 |
| `--dist-dir` (`BAT_DIST_DIR`) | | Directory with `bat-*` and `bat-agent-*` binaries served to workers |
| `--admin-github` (`BAT_ADMIN_GITHUB`) | | GitHub username of the admin. Only that account can claim the admin role on a fresh server; setting it later moves the admin role to that account |

`bat worker join` flags: `--url`, `--token`, `--name`, `--subnet` (default `10.77.0.0/16`) and `--data` (default `/var/lib/bat`).

Default sandbox sizes are `small` (2 vCPU, 4 GB RAM, 30 GB disk), `medium` (4 vCPU, 8 GB, 50 GB) and `large` (8 vCPU, 16 GB, 100 GB). Override any of them with `--cpus`, `--memory` and `--disk`.

## Security model

- Sign-in is GitHub only, and only GitHub accounts the admin added can sign in. There is one admin, who manages workers, users and quotas and can see and manage every sandbox, so users have to trust the admin. Users cannot see each other's sandboxes, sessions or settings.
- Sandboxes are isolated from each other and from the host by hardware virtualization. Each sandbox carries its owner's Claude token and GitHub access. For organization repositories, the GitHub token a sandbox gets only covers the repositories its owner can push to. Don't run untrusted third-party code in a sandbox that has those credentials.
- Quotas cap the vCPUs and memory of a user's running sandboxes and the disk of all their sandboxes. They are checked when a sandbox is created or started.
- Workers authenticate with per-node secrets, CLI and API clients with revocable API tokens, and the dashboard with a session cookie.
- Inside a sandbox, inter-VM traffic, access to the worker host, and the cloud metadata service (`169.254.169.254`) are all blocked.
- Preview URLs are private by default. Access needs an HMAC-signed link, which the proxy turns into a cookie scoped to that one host. Your dashboard session cookie is never forwarded to sandbox apps.

## Development

```sh
make build                     # ./bin/bat
make test vet                  # unit tests, vet for darwin and linux
make dist                      # cross-compiled CLI/server/worker + guest agent
cd web && pnpm install && pnpm dev
go run ./cmd/bat server --url http://localhost:8080 --web-upstream http://127.0.0.1:44200
```

The VM layer needs Linux with KVM. [`deploy/gcp-dev`](deploy/gcp-dev) contains Terraform for a cheap spot VM with nested virtualization and a `deploy.sh` that ships a build to it. That is the setup used to develop båt.

Repository layout:

```text
cmd/bat            CLI, control plane and worker in one binary
cmd/bat-agent      guest agent that runs inside every sandbox
internal/server    control plane: API, worker hub, preview proxy, GitHub App, provisioning
internal/worker    worker: Cloud Hypervisor VMs, networking, image builder
internal/agent     guest agent: exec/PTY, TCP forwarding, configuration, credential helper
internal/cli       the bat command
internal/mcp       MCP server
skills/            agent skills
web/               dashboard (Remix 3)
```

## Prior art

Inspired by [boat.dev](https://boat.dev) (hosted sandboxes for agents), [unisrv](https://unisrv.io) (self-registering nodes for a central control plane), [e2b](https://github.com/e2b-dev/infra), [Arrakis](https://github.com/abshkbh/arrakis) and [fly.io Machines](https://fly.io/docs/machines/).

## License

MIT
