<p align="center">
  <img src="docs/assets/hero.jpg" alt="ent: an old ent in a sunlit forest clearing, with the ent dashboard and CLI in front" width="100%">
</p>

<h3 align="center">Self-hosted cloud sandboxes for your coding agents.</h3>

<p align="center">
  Give every Claude Code session its own persistent Linux machine, signed in to Claude and GitHub, with Docker and a real desktop,<br>
  on servers you already own. Hand it work from your terminal, the dashboard or your phone, and watch it live.
</p>

<p align="center">
  <a href="https://ent.garden"><img src="docs/assets/ent-garden-button.svg" alt="Try it without a server at ent.garden" height="48"></a>
</p>

<p align="center">
  <a href="https://github.com/Askrike/ent/stargazers"><img src="https://img.shields.io/github/stars/Askrike/ent?style=flat&logo=github&color=3f6212" alt="GitHub stars"></a>
  <img src="https://img.shields.io/badge/go-1.27-00ADD8?logo=go&logoColor=white" alt="Go 1.27">
  <img src="https://img.shields.io/badge/microVMs-Cloud%20Hypervisor-5b6b3a" alt="Cloud Hypervisor microVMs">
  <img src="https://img.shields.io/badge/self--hosted-one%20binary-a16207" alt="Self-hosted, one binary">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache--2.0-lightgrey" alt="Apache-2.0 license"></a>
</p>

<p align="center">
  <a href="https://ent.garden"><b>ent.garden</b></a> ·
  <a href="#quickstart"><b>Quickstart</b></a> ·
  <a href="#popular-flows"><b>Tour</b></a> ·
  <a href="#templates-and-forks"><b>Templates</b></a> ·
  <a href="#routines"><b>Routines</b></a> ·
  <a href="#the-cli"><b>CLI</b></a> ·
  <a href="#mcp-server-and-skills"><b>MCP &amp; skills</b></a> ·
  <a href="#how-it-works"><b>How it works</b></a> ·
  <a href="docs/self-hosting.md"><b>Self-hosting</b></a>
</p>

---

**ent** turns Linux servers you already own into a private cloud of **persistent microVM sandboxes for coding agents**. Each sandbox is a full Ubuntu machine that boots in about three seconds, already set up:

- **Claude Code is signed in** to your subscription.
- **`git` and `gh` work on your repositories** through your own GitHub App, with short-lived tokens that refresh themselves.
- **A desktop with Chrome** that agents drive and you can watch.

Add a server with one command and its CPU and memory become sandbox capacity. There is no per-minute pricing and no timeout: a sandbox runs until you stop it, and its disk stays until you delete it.

```console
$ ent new --repo you/app
› creating mossy-oak on hetzner-ax102 (4 vCPU, 8 GB RAM, 50 GB disk)
✓ mossy-oak is running (3.1s)

$ ent claude mossy-oak -p "fix the flaky auth test in ~/app and open a PR"
Fixed the race in the session test and opened https://github.com/you/app/pull/42

$ ent routine create nightly --cron '0 3 * * *' -s mossy-oak --cwd app --prompt "run the e2e suite and fix what broke"
✓ created routine nightly: Every day at 03:00 CET · next Sat 03:00 → new session in mossy-oak
```

## Popular flows

### Hand Claude a task, from anywhere

Type a task into the dashboard, `ent claude` in your terminal, or the phone app. Each one starts a Claude Code session in a sandbox, and every session from every sandbox lands in one inbox, sorted by what needs you.

<table>
  <tr>
    <td width="76%"><img src="docs/screenshots/sessions.png" alt="The Sessions inbox: Claude Code sessions from several sandboxes, grouped into Needs input, Working and Done"></td>
    <td width="24%"><img src="docs/screenshots/phone-sessions.png" alt="The same inbox on a phone"></td>
  </tr>
</table>

### Watch it work, and step in

Sessions stream live with every tool call. Type into a running session from the browser or your phone; messages you send while Claude works wait in an Up next tray and arrive together when its turn ends. `ent claude -c` picks the same session up in your terminal.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/session-dark.png">
  <img src="docs/screenshots/session.png" alt="A Claude Code session transcript with tool calls (Read, Edit, Bash running tests) and the message composer" width="100%">
</picture>

### A whole sandbox per agent

Each sandbox is a real VM with its own disk, Docker, a desktop with Chrome, and preview URLs for anything it serves. It keeps running when you close the tab, and it is still there tomorrow.

<table>
  <tr>
    <td width="50%"><img src="docs/screenshots/sandboxes.png" alt="Sandboxes list with running and stopped sandboxes across two workers"></td>
    <td width="50%"><img src="docs/screenshots/sandbox.png" alt="A sandbox's Overview tab with its size, live memory, disk and load"></td>
  </tr>
  <tr>
    <td align="center"><sub>All your sandboxes, across every worker</sub></td>
    <td align="center"><sub>One sandbox: Overview, Terminal, Desktop, Ports and Memory</sub></td>
  </tr>
</table>

### Start ready, from a template

Set an environment up once, save it as a template, and new sandboxes start from it in seconds with the repo cloned, dependencies installed and Chrome signed in.

<table>
  <tr>
    <td width="50%"><img src="docs/screenshots/new-sandbox.png" alt="New sandbox dialog with a repository and a template chosen"></td>
    <td width="50%"><img src="docs/screenshots/templates.png" alt="Templates page listing versioned templates with their source sandbox and size"></td>
  </tr>
  <tr>
    <td align="center"><sub>A new sandbox for a repo, from a template</sub></td>
    <td align="center"><sub>Versioned templates</sub></td>
  </tr>
</table>

### Put it on a schedule

Routines run Claude on a cron schedule, an interval, once at a set time, on every push or pull request in a GitHub repository, or on a webhook. Each run ends with a pass or fail verdict and a one-line summary.

<table>
  <tr>
    <td width="50%"><img src="docs/screenshots/routines.png" alt="Routines page listing routines with their schedule in plain words, next run and last result"></td>
    <td width="50%"><img src="docs/screenshots/routine.png" alt="One routine with its triggers and its recent runs, each with Claude's summary"></td>
  </tr>
  <tr>
    <td align="center"><sub>Every routine, its next run and its last result</sub></td>
    <td align="center"><sub>Run history with Claude's verdicts</sub></td>
  </tr>
</table>

## What you get

**Sandboxes**
- **Real VMs, not containers.** [Cloud Hypervisor](https://www.cloudhypervisor.org) microVMs with their own kernel, systemd, Docker and sudo. Agents can install anything and run `docker compose`.
- **Templates and forks.** Save a prepared sandbox as a versioned template and start new sandboxes from it in seconds, or fork any sandbox, disk and all. See [Templates and forks](#templates-and-forks).
- **Preview URLs.** `ent host mossy-oak 3000` gives `https://<id>-3000.your.domain` with automatic HTTPS, private (signed link) by default.

**Agents**
- **Claude Code, signed in.** Sign in with Claude once in Settings; every sandbox gets the login, onboarding skipped. Add several subscriptions and switch between them when one runs low.
- **GitHub, automatically.** One click creates a private GitHub App for your server. In sandboxes, `git` clones and pushes with installation tokens that expire after an hour and cover only the repository's owner, and `gh` acts as you with the app's user access token, so it reaches your account and every organization you install the app on.
- **Browser, mobile and desktop testing.** XFCE and Chrome in every sandbox, streamed to the dashboard over noVNC. Claude drives Chrome through Playwright MCP and debugs it with Chrome DevTools MCP, checks Safari and Firefox engines with `playwright-cli`, tests on an Android 14 phone that runs inside the sandbox (`ent-android`, `agent-device`), and uses any GUI app through the `desktop` MCP server. Turn each tool on or off per sandbox with `ent tools`.
- **Built for agents.** Every CLI command prints JSON when piped. An MCP server and agent skills let Claude Code create sandboxes and fan work out across them.

**Automation**
- **Routines.** Run Claude on a cron schedule, every few hours, once at a set time, on every push, pull request or tag in a GitHub repository, or on a webhook. Each run starts a new live session (in a sandbox, a fresh fork or a fresh sandbox from a template) or messages one that already exists. Ask Claude in a session to do something "at 4pm" and it schedules it itself. See [Routines](#routines).

**Keeping an eye on it**
- **Sessions.** Every Claude Code session in every sandbox on one page, streamed live with tool calls. Type into a running session from the browser; messages sent while Claude works wait in an Up next tray and arrive together when its turn ends.
- **On your desktop.** A native app with live transcripts, keyboard shortcuts and auto-updates. See [Desktop app](#desktop-app).
- **On your phone.** The dashboard installs as a web app, and notifications tell you when a session needs you or finishes.

**Running it**
- **One command to install.** `install-server.sh` checks your DNS and ports, starts the control plane with HTTPS, makes the same machine a worker and hands you a one-time setup link.
- **Self-registering workers.** One `curl …/install.sh | sudo sh` command from **Add worker** turns any KVM-capable Linux box into a worker. Workers only connect outward, so they work behind NAT or at home, and they update themselves to the control plane's build without stopping sandboxes.
- **Teams with quotas.** People sign in with GitHub. The admin decides who may, and how many vCPUs, how much memory and how much disk each person gets. Everyone brings their own Claude and GitHub, so sandboxes carry only their owner's credentials.
- **One binary.** `ent` is the CLI, the control plane and the worker. Go and SQLite, no Kubernetes.

## Quickstart

To skip the setup, use the hosted version at [ent.garden](https://ent.garden).

You need a Linux server with a domain name. If it has KVM (bare metal, or a VM with nested virtualization), it runs sandboxes too, so one machine is enough to start. x86-64 and arm64 both work.

### 1. Install the server

Point `ent.yourdomain.com` **and** `*.ent.yourdomain.com` (for preview URLs) at the server, then run:

```sh
curl -fsSL https://raw.githubusercontent.com/Askrike/ent/main/deploy/install-server.sh | sudo sh -s -- ent.yourdomain.com
```

```console
✓ ent.yourdomain.com points at 203.0.113.7
✓ *.ent.yourdomain.com points there too
✓ pulled ghcr.io/askrike/ent:latest
› Waiting for the HTTPS certificate from Let's Encrypt
✓ ent is running at https://ent.yourdomain.com

This machine can run sandboxes too. Sandboxes are VMs that use its CPU, memory and disk.
Run sandboxes on this machine? [Y/n]
✓ this machine is a worker

✓ ent is ready at https://ent.yourdomain.com

  Finish setting up in your browser. This link creates the GitHub App that signs people in and makes you the admin:

    https://ent.yourdomain.com/setup?token=3845c14d…
```

The script checks your DNS and ports, installs Docker if it is missing, starts the control plane with Let's Encrypt certificates for the dashboard and every preview host, and adds the machine as a worker. If something is wrong, it says what to fix. Run it again to update.

### 2. Open the setup link

Click **Create GitHub App**, confirm it on GitHub and pick the repositories sandboxes may use. GitHub sends you back to the dashboard signed in as the admin. Only someone with the setup link can set the server up.

While the worker builds its sandbox image, once, in about 10–15 minutes, the dashboard's **Get set up** list asks you to sign in with Claude.

### 3. Install the CLI

On your own computer:

```sh
curl -fsSL https://ent.yourdomain.com/install-cli.sh | sh
```

On Windows, run `irm https://ent.yourdomain.com/install-cli.ps1 | iex` in PowerShell (Git Bash works with the command above too).

With Nix, install it from the flake, then sign in and set up:

```sh
nix profile install github:Askrike/ent
ent login https://ent.yourdomain.com && ent setup
```

On NixOS or with Home Manager, add the flake as an input and put `ent.packages.${system}.ent` in `environment.systemPackages` or `home.packages`.

It installs `ent`, signs you in through your browser, then `ent setup` connects GitHub and Claude, gives Claude Code on your computer the ent MCP server and skills, and starts your first sandbox. The admin sends the same command to everyone they add on the **Users** page.

The CLI keeps itself up to date: when it notices that your server runs a newer version, it downloads that version in the background and the next command runs it. Set `ENT_AUTO_UPDATE=0` to turn that off and get a reminder to run `ent update` instead. It never updates itself when it runs as root or on a worker server, because there the same binary runs the worker as root; run `ent update` there yourself. A CLI installed with Nix never replaces itself either: update it with `nix profile upgrade ent` or by updating the flake input, to the commit your server runs.

### 4. Add more workers

In the dashboard open **Workers → Add worker**, or run `ent worker add`, and run the command it shows on another Linux server with KVM:

```sh
export ENT_JOIN_TOKEN=entjoin_…; curl -fsSL https://ent.yourdomain.com/install.sh | sudo --preserve-env=ENT_JOIN_TOKEN sh -s --
```

The join token travels in an environment variable, so it never shows up in `ps` on the server. The control plane URL has to be `https://`, or `http://` on the same machine; for a plain `http://` address on a network you trust, add `--insecure-http` at the end.

<p align="center">
  <img src="docs/screenshots/add-worker.png" alt="Add worker dialog with the one-line install command" width="80%">
</p>

The script installs `qemu-utils`, `nftables` and the `ent` binary, downloads Cloud Hypervisor and its firmware and checks them against SHA-256 sums built into ent, registers the server and starts the `ent-worker` service. Workers only connect outward, so they work behind NAT or at home. A new worker builds the sandbox image from the Ubuntu 24.04 cloud image, which it checks against Ubuntu's signed `SHA256SUMS`, once, in about 10–15 minutes. The Workers page shows the progress.

<p align="center">
  <img src="docs/screenshots/workers.png" alt="Workers page with two online workers and their CPU, memory and disk allocation" width="80%">
</p>

<details>
<summary>Docker Compose by hand, without Docker, or behind Caddy, Traefik or Cloudflare</summary>

The install script writes a [`docker-compose.yml`](deploy/docker/docker-compose.yml) like this one to `/opt/ent`. To do it yourself:

```sh
curl -fsSL https://raw.githubusercontent.com/Askrike/ent/main/deploy/docker/docker-compose.yml -o docker-compose.yml
sed -i 's/ent.example.com/ent.yourdomain.com/' docker-compose.yml
docker compose up -d
docker compose exec ent ent server setup-link
```

Without Docker, the dashboard needs Node 24 and a systemd unit; see [`docs/self-hosting.md`](docs/self-hosting.md#control-plane-on-a-plain-linux-server). Behind your own proxy, run `ent server --url https://ent.yourdomain.com --addr :8080` and proxy both `ent.yourdomain.com` and `*.ent.yourdomain.com` to it with WebSockets enabled; see [Behind a reverse proxy](docs/self-hosting.md#behind-a-reverse-proxy).

Either way, the server prints the one-time setup link when it starts, and `ent server setup-link` prints it again.

</details>

### 5. Go

```sh
ent new --repo you/app          # a sandbox with your repo cloned
ent ssh                         # no name needed: the last sandbox made in this terminal is current
ent claude                      # Claude Code in it, with claude's own options (-c to continue)
ent exec current -- npm test    # "current" works anywhere a sandbox name does
ent desktop current             # watch the desktop in your browser
ent host current 3000           # an HTTPS URL for the app on port 3000
```

## Desktop app

A native desktop app (Rust and [GPUI](https://gpui.rs), the framework Zed is built on) for day-to-day work: your sandboxes and sessions in a sidebar, transcripts that stream live, Claude's questions and sign-in requests to answer, previews, a terminal and routines, all on the keyboard (`Ctrl/⌘ K` searches everything).

Install it on Linux (x86_64) from your own server:

```sh
mkdir -p ~/.local/bin
curl -fL https://ent.yourdomain.com/download/ent-desktop-linux-x86_64 -o ~/.local/bin/ent-desktop
chmod +x ~/.local/bin/ent-desktop
ent-desktop
```

On Windows 10 (1903 or later) or 11, in PowerShell:

```powershell
$dir = "$env:LOCALAPPDATA\Programs\ent"; New-Item -ItemType Directory -Force $dir | Out-Null
Invoke-WebRequest https://ent.yourdomain.com/download/ent-desktop-windows-x86_64.exe -OutFile "$dir\ent-desktop.exe"
& "$dir\ent-desktop.exe"
```

The app is not code-signed yet, so Windows SmartScreen may ask first: choose **More info → Run anyway**. After the first start, **ent** is in the Start menu with its icon.

It signs in through your browser, or reuses the CLI's sign-in, and keeps the token in the system keychain. It updates itself: every server deploy publishes the latest build, and the app downloads it in the background and offers **Restart to update**.

After the first start it adds itself to your desktop's app launcher. It needs the system libraries most desktops already have: `libxkbcommon-x11`, `libwayland-client`, `fontconfig`, `libvulkan1` (or Mesa's OpenGL) and a Secret Service keyring such as GNOME Keyring or KWallet. On Ubuntu: `sudo apt install libxkbcommon-x11-0 libvulkan1 mesa-vulkan-drivers gnome-keyring`.

The macOS build comes from the same code with `make desktop-macos` on a Mac with Xcode. [`apps/desktop/README.md`](apps/desktop/README.md) covers building every platform, shortcuts, the architecture and benchmarks.

## Templates and forks

Set an environment up once (repository cloned, dependencies installed, database seeded, signed in to the app in Chrome), then start every new sandbox from it.

```sh
ent template save mossy-oak web-stack --setup 'cd ~/app && git pull && pnpm install'
ent new --from web-stack
```

- A **template** is a frozen copy of a sandbox's disk. Keep working in the sandbox; the template does not change until you save again, and each save becomes the next version. Sandboxes made from older versions keep their own copy.
- Saving never boots the copy, so a template needs disk but no memory. New sandboxes from it are ready in seconds and boot with their own identity.
- The optional **setup** command runs once in each new sandbox after its first boot. Use it for quick catch-up steps; slow installs belong in the template.
- A **fork** (`ent fork mossy-oak`) copies a sandbox as it is right now into a new sandbox on the same worker. Use it to try something risky or to fan agents out from the same state. Forking a running sandbox pauses writes to its disk for the copy; nothing in it restarts.

Templates live on the worker they were saved on. Sandboxes made from them run there when it has room, and otherwise on another worker in the same group: the stopped disk is copied over.

<table>
  <tr>
    <td width="50%"><img src="docs/screenshots/save-template.png" alt="Save as template dialog on a sandbox page"></td>
    <td width="50%"><img src="docs/screenshots/fork.png" alt="Fork dialog that copies mossy-oak into a new sandbox"></td>
  </tr>
  <tr>
    <td align="center"><sub>Save any sandbox as a template</sub></td>
    <td align="center"><sub>Or fork it as it is right now</sub></td>
  </tr>
</table>

## Routines

A routine is a prompt plus one or more triggers that say when it runs: a cron schedule (five fields, in the routine's time zone), a fixed interval (`--every 6h`), one time (`--at 'tomorrow 9:00'`, `in 2h`, ISO 8601), GitHub events in a repository (`--github acme/web --on push,pull_request,tag --branch main`), or a webhook. Each run either starts a new live Claude session, in a sandbox, a fresh fork of one, or a fresh sandbox from a template, or sends the prompt as a message to a session that already exists. Runs are unattended: Claude decides on its own and explains what it did, unless the routine has `--consult`. Every run ends with a verdict, pass or fail, with a summary.

```sh
ent routine create standup --cron '0 9 * * 1-5' --sandbox web --prompt 'summarize yesterday’s commits'
ent routine create reminder --at 'tomorrow 9:00' --sandbox web --session 3f9a --prompt 'check the deploy'
ent sessions send 3f9a --at 16:00 'check whether CI is green and merge if it is'
```

Inside a session you can simply ask: "at 4pm, check CI and merge if it is green". Claude schedules a one-time message back to that session, and the control plane delivers it even if the session or the sandbox has stopped by then, starting the sandbox and resuming the session. Ask for recurring work ("every weekday at 9, check CI") and Claude proposes a routine; reply "yes", in the dashboard or in the terminal, and it is created. Routines Claude thinks of on its own arrive as suggestions that you add with one click.

The **Routines** page in the dashboard lists every routine with its schedule in plain words, where it runs, its next run, its last result and an Active switch; Pause all and Stop every run are in its ⋯ menu. New routine is one screen (what, when, where, name, with the rest under Advanced). A routine's page is the same form plus its last 20 runs, each with Claude's one-line summary and a link to the session.

Policies keep runs in check. While a run is still going, a new one is skipped by default (`--overlap queue` or `parallel` instead). Runs missed while the server was down are caught up once, or skipped. `--max-runs-per-day` (48 by default) skips scheduled and webhook runs past the cap; manual runs always start. Each run has a time limit (60 minutes by default), and a routine pauses itself after 3 failed runs in a row. `--tries 3 --retry-after 1h` retries a failed run (Claude's fail verdict, an error, or the time limit) as a new attempt of the same firing until one succeeds or the tries run out; skipped, cancelled and expired runs are never retried, and only the last failed attempt counts toward pausing. Change it later with `ent routine edit <routine> --tries 3 --retry-after 1h`; `ent routine edit` also takes `--cron`, `--every` or `--at` to replace the schedule (its webhook stays), `--timezone`, `--webhook` and `--new-link` for a new webhook URL, and `--github` (with `--on` and `--branch`) or `--no-github` to change what GitHub events it runs on.

Browser QA on every push:

1. Prepare a sandbox with the app running and signed in, and save it as a template:

   ```sh
   ent template save web web-stack --setup 'cd ~/app && git pull && pnpm install'
   ```

2. Make the routine:

   ```sh
   ent routine create qa --github acme/web --on push,pull_request --branch main --template web-stack --cwd app --prompt 'Check out {{sha}} on {{branch}}. Start the app, test sign-up, login and checkout in the browser like a real user, and fix nothing: report what works and what breaks, with screenshots.'
   ```

   That is all: ent's GitHub App already delivers the repository's events, so nothing needs adding on GitHub. The repository must be one the app can reach for you (Settings → GitHub), and ent checks that again on every event. Pull requests from forks never start a run. `{{path.to.field}}` placeholders are filled from the event: `event` (`push`, `pull_request` or `tag`), `repository`, `sha`, `ref` and `branch` for all of them, `before`, `pusher`, `compare` and `commits` for a push, `number`, `title`, `author`, `url`, `base` and `action` for a pull request, and `tag` and `url` for a tag. The event is also appended to the prompt as untrusted data, so text in a commit message is never taken as an instruction. Each run gets its own sandbox, which is stopped when Claude is done (`--cleanup delete` removes it, `keep` leaves it running). In the dashboard, pick **On GitHub pushes or pull requests** under When.

   The admin turns GitHub events on once per server: Settings → GitHub shows what is missing, which is ticking Active under Webhook in the GitHub App's settings and subscribing it to the Push and Pull request events. ent sets the webhook's address and secret itself.

3. To see Claude's verdict as a check on GitHub, or to run from another service, use a webhook instead: `ent routine create qa --webhook …` prints its URL (`/hooks/r/…`) once, and the routine's page can rotate it. Store the URL as the repository secret `ENT_ROUTINE_URL` and commit the workflow below as `.github/workflows/ent-qa.yml`.

<details>
<summary><code>.github/workflows/ent-qa.yml</code></summary>

```yaml
name: ent QA
on:
  push:
    branches: ['**']
  workflow_dispatch:
concurrency:
  group: ent-qa
  cancel-in-progress: false
jobs:
  qa:
    runs-on: ubuntu-latest
    timeout-minutes: 130
    steps:
      - name: Run the ent routine and wait for Claude's verdict
        env:
          ENT_ROUTINE_URL: ${{ secrets.ENT_ROUTINE_URL }}
        run: |
          [ -n "$ENT_ROUTINE_URL" ] || { echo "::error::Store the routine's webhook URL as the repository secret ENT_ROUTINE_URL"; exit 1; }
          base=${ENT_ROUTINE_URL%%/hooks/*}
          token=${ENT_ROUTINE_URL##*/}
          payload=$(jq -c --arg sha "$GITHUB_SHA" --arg ref "$GITHUB_REF" --arg repository "$GITHUB_REPOSITORY" --arg pusher "$GITHUB_ACTOR" '{sha: $sha, ref: $ref, repository: $repository, pusher: $pusher, compare: .compare, head_commit: (.head_commit | if . then {message, url, author: .author.name} else null end)}' "$GITHUB_EVENT_PATH")
          fired=$(curl -fsS -X POST -H 'Content-Type: application/json' -H "Idempotency-Key: ${{ github.run_id }}-${{ github.run_attempt }}" --data "$payload" "$ENT_ROUTINE_URL")
          run=$(echo "$fired" | jq -c '.runs[0]')
          id=$(echo "$run" | jq -r .id)
          misses=0
          until [ "$(echo "$run" | jq -r '.finishedAt // empty')" ]; do
            sleep 15
            if ! next=$(curl -fsS -H "Authorization: Bearer $token" "$base/api/v1/runs/$id"); then
              misses=$((misses + 1))
              [ "$misses" -lt 20 ] || { echo "::error::ent has not answered about this run for 5 minutes"; exit 1; }
              continue
            fi
            misses=0
            run=$next
          done
          status=$(echo "$run" | jq -r .status)
          summary=$(echo "$run" | jq -r '.summary // .reason // empty')
          session=$(echo "$run" | jq -r --arg base "$base" 'if .session then "\($base)/sandboxes/\(.session.sandboxName)/sessions/\(.session.claudeId)" else empty end')
          if [ "$status" = skipped ]; then
            echo "::warning::ent did not test this commit: $summary"
            echo "### ent: not tested, $summary" >> "$GITHUB_STEP_SUMMARY"
            exit 0
          fi
          echo "$summary"
          { echo "### ent: $status"; echo; echo "$summary"; if [ -n "$session" ]; then echo; echo "[Open the Claude session]($session)"; fi; } >> "$GITHUB_STEP_SUMMARY"
          [ "$status" = succeeded ]
```

</details>

The webhook answers `202` with `{"runs":[…]}`, each run with its `id`. A repeated `Idempotency-Key` (or GitHub's own `X-GitHub-Delivery`) returns the same run instead of starting another. `GET /api/v1/runs/<id>` reports a run's `status` (`queued`, `running`, then `succeeded`, `failed`, `skipped` and so on), `summary` and `session`; it accepts an API token or the webhook's own token as a bearer token, so the job polls without an ent login. From a terminal, `ent routine run qa --wait` prints Claude's summary and exits 1 if the run failed, and `ent routine runs qa` lists recent runs.

ent tests itself this way: a routine fired every day walks through the common user flows on the live dashboard and pushes fixes for what it finds broken.

## Inside a sandbox

| | |
|---|---|
| OS | Ubuntu 24.04, user `user` with passwordless sudo, systemd |
| Languages | Node 24 (pnpm, bun), Python 3.12 (uv, pipx), Go, Rust |
| Tools | Docker + Compose, git, gh, ripgrep, jq, ffmpeg, tmux, build-essential |
| Agents | Claude Code (signed in), Playwright MCP wired to the desktop Chrome, `desktop` MCP for any GUI app, an ent plugin with `schedule` and `create_routine` so Claude can do things later or on a schedule, and `request_login` so you sign its Chrome in to a site from the dashboard |
| Desktop | XFCE at 1920×1080, Google Chrome |
| Network | Private IP, outbound internet, cloud metadata blocked, sandboxes isolated from each other |
| Helpers | `expose <port>` prints a preview URL and `share <file>` a download link that shows as a file card in the session; Claude gets an `ent` skill describing how ent works (the machine, dashboard, previews, accounts, GitHub, Claude subscriptions, templates, routines, the CLI) and where its source is, so it can help with anything ent offers; with **ent in sandboxes** on (Settings), the `ent` CLI, MCP server and skills are installed with a token limited to the sandboxes this one creates |

Stopping a sandbox shuts it down cleanly and keeps the disk; starting it boots the same disk in about three seconds. If a worker reboots, sandboxes that were running come back up.

<table>
  <tr>
    <td width="50%"><img src="docs/screenshots/terminal.png" alt="Terminal tab showing git log and a passing test run inside the sandbox"></td>
    <td width="50%"><img src="docs/screenshots/desktop.png" alt="Desktop tab showing the sandbox's XFCE desktop with Chrome open on a checkout page"></td>
  </tr>
  <tr>
    <td align="center"><sub>A shell in the sandbox, in your browser</sub></td>
    <td align="center"><sub>The desktop, with Chrome driven by Claude</sub></td>
  </tr>
</table>

**Admin sandbox.** Switch it on for one sandbox you trust (Overview tab, or `ent admin <sandbox> on`) and its token gets your full account access instead of only the sandboxes it created. Inside it, `ent dashboard-link` prints a one-time sign-in URL, so Claude Code can use the dashboard itself.

## The CLI

```text
Sandboxes:
  new          Create a sandbox (--size or --cpus/--memory/--disk, --repo, -e KEY=VALUE, --worker,
               --group), or --from a template
  template     save · ls · rm: versioned templates that new sandboxes and routine runs start from
  fork         Copy a sandbox, disk and all
  move         Move a stopped sandbox to another worker
  ls / info    List sandboxes, or show one
  start / stop / restart / rm / rename
  use          Make a sandbox current in this terminal, so commands can leave the name out
  share        Let another person on the server view or use a sandbox (--role view|use),
               or list who can; unshare takes it away, leave gives up one shared with you
  admin        Give a sandbox's token full account access (on/off)

Working inside a sandbox:
  ssh          Shell (or `ent ssh box -- htop`); --stdio for an ssh ProxyCommand
  exec         Run a command and stream its output; the exit code is passed through
  claude       Claude Code with claude's own options: -c continues, -r picks a session,
               --bg starts one detached. Sessions run in tmux, so they keep working after you leave
  sessions     Pick a session to open (--all for every sandbox); start (--wait) a new one,
               send a message now or --at a later time, stop, interrupt, archive, restore and rm
  routine      create · ls · show · run (--wait) · runs · pause · resume · rm: run Claude on a
               cron schedule, an interval, once at a time, GitHub events or a webhook
  push / pull  Copy files in and out, like cp (push skips git-ignored files)
  host         HTTPS URL for a port (--public); unhost to take it down
  forward      Tunnel a sandbox port to localhost
  desktop      Open the desktop in your browser, or screenshot, click and type from the terminal
  open         Open the dashboard, a sandbox or a port
  ssh-config   An OpenSSH entry for VS Code / Cursor Remote-SSH

Setup and administration:
  login / logout, status, dashboard-link, update
  config       claude · github · git · browser · desktop · sandbox-access
  env          Environment variables for every sandbox
  tokens       ls · create · revoke · revoke-all: API tokens for scripts and CI, optionally with
               only some permissions (-p sandboxes:exec,sessions:read, or --read-only), limited to
               named sandboxes (--sandbox) or to the ones they create (--isolated)
  worker       add · ls · drain · resume · group · rm · rebuild-image · join · run · leave
  users        ls · add · quota · rm (admin only)
  mcp          MCP server over stdio (`ent mcp install` registers it with Claude Code)
  skills       Install the agent skills into ~/.claude/skills
  server       Run the control plane
```

Every command takes `--json` and switches to JSON on its own when its output is piped:

```sh
ent ls | jq -r '.[] | select(.state=="running") | .name'
```

**VS Code / Cursor:** `ent ssh-config mossy-oak >> ~/.ssh/config`, then connect to `ent-mossy-oak` with Remote-SSH. The connection goes through the control plane, so the worker opens no ports.

## MCP server and skills

```sh
ent mcp install       # claude mcp add --scope user ent -- ent mcp
ent skills install    # writes the skills to ~/.claude/skills
```

The same tools are also served remotely at `https://<your server>/mcp` (Streamable HTTP) for an API token, for MCP clients that cannot run the CLI: `claude mcp add --transport http ent https://<your server>/mcp --header "Authorization: Bearer <token>"`. Create the token in Settings → API tokens; a read-only or sandbox-limited token keeps its limits over MCP too. Clients that sign in with OAuth need no token: in claude.ai, Claude Desktop or the Claude phone app, add a custom connector (Settings → Connectors) with the URL `https://<your server>/mcp`, sign in to ent and press Connect. ent registers the client itself, issues it a token that is replaced every hour, never gives it admin rights, and lists it under Settings → API tokens, where removing it disconnects it.

The **MCP server** gives any MCP client:

- **Sandboxes:** `list_sandboxes`, `create_sandbox` (a size, a custom size or `from` a template, optionally `clean`), `fork_sandbox`, `get_sandbox`, `start_sandbox`, `stop_sandbox`, `delete_sandbox`, `list_workers`
- **Templates:** `save_template`, `list_templates`
- **Work:** `exec`, `write_file`, `read_file` (pages through large files), `host_port`, `unhost_port`
- **Claude sessions:** `start_session`, `send_message` (now, or later with `at`), `get_session`, `list_sessions`, `mark_read`, `stop_session`
- **Routines:** `list_routines`, `create_routine`, `run_routine`, `delete_routine`
- **Desktop:** `desktop_screenshot`, `desktop_click`, `desktop_move`, `desktop_drag`, `desktop_scroll`, `desktop_type`, `desktop_key`, `desktop_launch`, `desktop_windows`, `desktop_focus`

The **skills** teach Claude Code to use ent well:

| Skill | What it covers |
|---|---|
| `ent-sandboxes` | Creating sandboxes and templates, exec, push/pull, ports |
| `ent-parallel-agents` | Fanning a task out to N sandboxes, each with its own Claude Code, and collecting the PRs |
| `ent-preview-apps` | Running dev servers and sharing preview URLs |
| `ent-desktop` | Driving Chrome and other apps on the desktop |

Ask your local Claude to *"spin up three sandboxes and have each try a different fix for issue #12"*, and it will.

## How it works

```mermaid
flowchart LR
  subgraph you[Your machine]
    cli[ent CLI / MCP]
    browser[Dashboard in browser]
  end
  subgraph cp[Control plane: ent server]
    api[REST + WebSocket API]
    db[(SQLite)]
    proxy[Preview proxy<br/>*.ent.example.com]
    web[Dashboard<br/>Remix 3]
  end
  subgraph w1[Worker: ent worker]
    agentw[Worker daemon]
    ch1[cloud-hypervisor]
    ch2[cloud-hypervisor]
  end
  subgraph vm[Sandbox microVM]
    ga[ent-agent]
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

- **Control plane (`ent server`)**: one Go process with SQLite. It serves the API, the dashboard (a [Remix 3](https://remix.run) app it supervises), install scripts and binaries, and the preview proxy, and manages TLS through ACME.
- **Workers (`ent worker`)** register with a single-use join token that is swapped for a node credential. Each holds one outbound WebSocket to the control plane, multiplexed with yamux: control messages on one stream, and a stream per terminal, exec, port forward or VNC session.
- **Sandboxes** are Cloud Hypervisor VMs that boot the image's kernel directly, with no firmware, bootloader or cloud-init; the guest agent applies the IP address and hostname before systemd starts the network. Each disk is a qcow2 overlay on the worker's base image, and each VM gets a TAP device on an isolated bridge with nftables NAT. The guest agent listens on virtio-vsock for exec, PTYs, port forwarding, configuration and stats. Nothing in a VM is reachable from the network unless you publish it.
- **Templates and forks** copy a disk on the worker. A running source is frozen with `fsfreeze` for the copy and thawed straight after; a watchdog thaws it if anything goes wrong. Copies get a new machine identity on first boot.
- **Credentials** reach the guest agent over vsock at boot: the Claude login file (rewritten when you switch accounts, so running sessions follow), your git identity and environment variables. GitHub tokens never sit in the VM long-term: a credential helper fetches fresh ones from a metadata endpoint on the worker that only answers that sandbox's own address.
- **The base image** is built on each worker: a builder VM boots the Ubuntu cloud image and runs [`provision.sh`](internal/worker/image/provision.sh). Edit it and run `ent worker rebuild-image` to customise. Workers rebuild automatically when an upgrade changes the script (`ENT_AUTO_REBUILD_IMAGE=0` turns that off), and existing sandboxes keep their image.

## Configuration

`ent server` flags, each also settable with the environment variable in parentheses:

| Flag | Default | |
|---|---|---|
| `--url` (`ENT_PUBLIC_URL`) | *required* | Public URL of the control plane |
| `--addr` (`ENT_ADDR`) | `:8080` | Listen address (`:443` with `--tls`) |
| `--tls` (`ENT_TLS=1`) | off | Let's Encrypt certificates for the URL host and preview hosts; also listens on `:80` |
| `--acme-email` (`ENT_ACME_EMAIL`) | | Contact email for Let's Encrypt |
| `--data` (`ENT_DATA_DIR`) | `./ent-data` | Database and certificate cache |
| `--preview-domain` (`ENT_PREVIEW_DOMAIN`) | URL host | Domain for `<id>-<port>.<domain>` previews |
| `--web-dir` (`ENT_WEB_DIR`) | | Dashboard directory to run with Node 24 |
| `--web-upstream` (`ENT_WEB_UPSTREAM`) | | URL of a dashboard that is already running |
| `--dist-dir` (`ENT_DIST_DIR`) | | Directory with the `ent-*` and `ent-agent-*` binaries served to workers |
| `--update-channel` (`ENT_UPDATE_CHANNEL`) | `stable` | Release channel Admin reports newer builds of: `stable`, `edge` or `off`; an update timer's own channel wins |
| `--update-from` (`ENT_UPDATE_FROM`) | | Base URL of the build to check instead of the GitHub release, such as a mirror |
| `--admin-github` (`ENT_ADMIN_GITHUB`) | | GitHub username of the admin; only that account can claim or keep the admin role |
| `--secret-key-file` (`ENT_SECRET_KEY_FILE`) | `secrets.key` in `--data` | Key that encrypts secrets in the database; keep it outside `--data` (see [Secrets at rest](docs/self-hosting.md#secrets-at-rest)) |
| `--trusted-proxy` (`ENT_TRUSTED_PROXIES`) | loopback only | IPs or CIDRs of reverse proxies whose `X-Forwarded-For` names the client, for rate limits and worker addresses |
| `--webhook-rate` (`ENT_WEBHOOK_RATE`) | `60` | Calls a minute each routine webhook accepts before answering 429 |
| `--sandbox-block-ports` (`ENT_SANDBOX_BLOCK_PORTS`) | none | Outbound TCP ports every worker stops sandboxes from connecting to, e.g. `25,465,587` against mail spam (see [Network access from sandboxes](docs/self-hosting.md#network-access-from-sandboxes)) |
| `--auto-stop-default` (`ENT_AUTO_STOP_DEFAULT`) | `0` (never) | Idle time after which a sandbox stops, unless its owner or the sandbox sets another (see [Idle sandboxes](docs/self-hosting.md#idle-sandboxes-and-stopped-ones)) |
| `--stopped-retention` (`ENT_STOPPED_RETENTION`) | `0` (forever) | Delete sandboxes stopped this long, warning in the dashboard 3 days before; templates are kept |
| `--signup` (`ENT_SIGNUP`) | `invite` | `open` gives anyone who signs in with GitHub a member account; admins can change it and cap the number of accounts on Admin (see [Open signup](docs/self-hosting.md#open-signup)) |
| `--default-quota` (`ENT_DEFAULT_QUOTA`) | no limit | Quota for accounts made by open signup and the starting quota of people an admin adds, like `cpus=4,memory=8,disk=100` (GB) |

`ent server setup-link` prints the one-time link that sets up a fresh server, and `ent server join-command` prints a worker install command without signing in. Both take `--data`, `--url` and `--secret-key-file`.

`ent worker join` flags: `--url`, `--token` (or the `ENT_JOIN_TOKEN` environment variable, or `--token -` to read it from stdin), `--name`, `--subnet` (default `10.77.0.0/16`), `--insecure-http` (allow a plain `http://` URL that is not on this machine) and `--data` (default `/var/lib/ent`). On the worker, `ENT_RESERVED_MEMORY_MB` (default 15% of memory, at least 2048) and `ENT_RESERVED_DISK_GB` (default 5) set what sandboxes never get, and `ent worker reserve <worker> <memory|auto>` overrides the memory from the control plane (see [Self-hosting](docs/self-hosting.md#memory-and-disk-kept-for-the-host)).

Sandbox sizes: `small` (2 vCPU, 4 GB, 30 GB disk), `medium` (4 vCPU, 8 GB, 50 GB, the default) and `large` (8 vCPU, 16 GB, 100 GB), or any size with `--cpus`, `--memory` and `--disk` from 1 vCPU, 1 GB and 20 GB. The desktop and Chrome want at least 2 GB.

## Security model

- Sign-in is GitHub only, and only accounts the admin added can sign in. A fresh server can only be set up with the one-time link it prints, and the admin is whoever created its GitHub App through that link. The admin manages workers, users and quotas and can see every sandbox, so users have to trust the admin. Users cannot see each other's sandboxes, sessions, templates or settings, except a sandbox its owner shared with them: Can view watches its desktop (input is dropped by the server) and sessions, Can use also works in it and prompts Claude there, on their own Claude account or the owner's, which includes reading the owner's environment variables, GitHub access and Claude sign-in inside it. Nobody it is shared with can delete, fork, move or share it, and taking access away closes their open streams at once.
- Sandboxes are isolated from each other and from the host by hardware virtualization, and on the network by a guard that drops spoofed addresses. They reach the internet but not your local network: the worker drops their traffic to private, CGNAT and link-local addresses unless you allow them in `ENT_SANDBOX_ALLOW_NETS` (see [Self-hosting](docs/self-hosting.md#network-access-from-sandboxes)). Each sandbox carries its owner's Claude login and GitHub access, limited for organization repositories to the ones its owner can push to. Don't run untrusted code in a sandbox that holds those credentials: create a clean one instead (`ent new --clean`), which gets none of its owner's Claude login, GitHub access, environment variables, apps or saved logins, and whose forks and templates stay clean.
- Quotas cap the vCPUs and memory of a user's running sandboxes and the disk of all their sandboxes and templates. They are checked atomically when a sandbox is created, forked or started.
- Workers download Cloud Hypervisor, its firmware and the Ubuntu cloud image only after checking them: the first two against SHA-256 sums pinned in ent, the image against Ubuntu's `SHA256SUMS` signed with Ubuntu's cloud image key, which is built into ent. Workers refuse a plain `http://` control plane that is not on the same machine unless joined with `--insecure-http`, and refuse sandboxes asking for more vCPUs, memory or disk than the server has. Release builds of ent carry a release public key and only install updates whose signature matches it (see [Self-hosting](docs/self-hosting.md#signed-releases)).
- Credentials in the database (the GitHub App key, users' Claude and GitHub tokens, saved logins, environment variables) are encrypted with AES-256-GCM. API, session and worker tokens are stored only as hashes. See [Secrets at rest](docs/self-hosting.md#secrets-at-rest) for where the key lives.
- Workers authenticate with per-node secrets, the CLI and API clients with revocable tokens, and the dashboard with a `__Host-` session cookie. Sandbox tokens only reach the sandboxes that sandbox created, unless it is an admin sandbox. API tokens can be narrowed when they are made: a token with permissions (such as `sandboxes:exec` or `sessions:read`) reaches only the routes those permissions cover, and a limited token reaches only the sandboxes it was given and the ones it creates, never account settings, tokens, routines or admin sandboxes. Neither kind carries admin rights. Keep in mind that a token that can run commands in a sandbox can read what that sandbox holds, including its owner's environment variables, Claude login and GitHub access.
- The dashboard refuses to be framed by other pages. Previews on a separate domain (`--preview-domain`) keep sandbox apps off the dashboard's site entirely, which is what an internet-facing server should use.
- Preview URLs are private by default. Access needs an HMAC-signed link, which the proxy turns into a cookie for that one host; unsharing a port revokes its links and closes open connections. Your dashboard session never reaches sandbox apps.

## Development

```sh
make build                     # ./bin/ent
make test vet                  # unit tests, vet for darwin and linux
make dist                      # cross-compiled CLI/server/worker + guest agent
cd web && pnpm install && pnpm dev
go run ./cmd/ent server --url http://localhost:8080 --web-upstream http://127.0.0.1:44200
```

The VM layer needs Linux with KVM. A cloud VM with nested virtualization works; ent itself is developed on a cheap spot VM.

```text
cmd/ent            CLI, control plane and worker in one binary
cmd/ent-agent      guest agent that runs inside every sandbox
internal/server    control plane: API, worker hub, preview proxy, GitHub App, routines, sessions, templates
internal/worker    worker: Cloud Hypervisor VMs, disk copies, networking, image builder
internal/agent     guest agent: exec/PTY, TCP forwarding, configuration, credential helper
internal/cli       the ent command
internal/mcp       MCP server
skills/            agent skills
web/               dashboard (Remix 3)
apps/ios           native iOS app (SwiftUI and UIKit) and EntKit, its Swift package
apps/desktop       native desktop app (Rust and GPUI)
```

The iOS app follows and steers Claude sessions from a phone. [`apps/ios/README.md`](apps/ios/README.md) explains how to build and test it: EntKit builds and tests on Linux with `apps/ios/scripts/test-linux.sh`, and `apps/ios/scripts/mac-build.sh` builds the app, runs its UI tests and saves screenshots on any Mac with Xcode. Until the app is in the App Store, `apps/ios/scripts/install-on-iphone.sh` builds it and installs it on your own iPhone, signed with your own Apple Account; see [its limits and one-time setup](apps/ios/README.md#run-it-on-your-own-iphone).

## License

[Apache-2.0](LICENSE)
