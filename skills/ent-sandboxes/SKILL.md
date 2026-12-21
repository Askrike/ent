---
name: ent-sandboxes
description: Create and work in ent sandboxes (persistent Linux microVMs on the user's own servers) with the ent CLI. Use when the user asks to run something in a sandbox, a VM, "on ent", in an isolated or remote environment, or to try code without touching their machine.
---

# Working with ent sandboxes

ent sandboxes are persistent Ubuntu 24.04 microVMs on the user's own servers. Each sandbox has:

- user `user` (home `/home/user`) with passwordless `sudo`, systemd and Docker
- Node 24 + pnpm + bun, Python 3.12 + uv, Go, Rust, gh, git, ripgrep, jq, ffmpeg
- Claude Code (`claude`), already signed in to the owner's subscription
- `git` and `gh` authenticated through the owner's GitHub App (HTTPS remotes, push works)
- an XFCE desktop with Chrome on display `:1`

Sandboxes never time out. They keep running until stopped or deleted, and their disk survives stop/start and server reboots.

## Commands

The CLI is `ent`. When stdout is not a terminal, every command prints JSON. Add `--json` to force it.

```sh
ent new [name] [--size small|medium|large] [--repo owner/name]... [-e KEY=VALUE]...   # waits until running
ent new [name] --from <template>         # start from a saved template; waits for its setup command too
ent new [name] --clean                   # none of the user's credentials, environment, apps or logins (for automated agents)
ent template save <sandbox> <name> [--setup '...']   # freeze a sandbox's disk as a template (again = next version)
ent template ls | ent template rm <name>
ent ls                                   # list sandboxes
ent sizes                                # the sizes --size takes, with vCPUs, memory, disk and price
ent info <sandbox>
ent exec <sandbox> [--cwd dir] -- <command...>   # streams output, returns the exit code
ent ssh <sandbox>                        # interactive shell
ent push <sandbox> <local-dir> [remote-dir]      # copies git-tracked files to /home/user/<dir>
ent pull <sandbox> <remote-path> [local-dir]
ent host <sandbox> <port> [--public]     # HTTPS URL for a port
ent host <sandbox>                       # list ports that something listens on
ent forward <sandbox> <port>[:local]     # tunnel a port to localhost
ent sessions start -s <sandbox> --wait "task"   # start a live Claude session inside, print its answer
ent sessions send -s <sandbox> <id> "msg"       # message a session (--at 16:00 for later, --wait for the reply)
ent stop|start|restart <sandbox>
ent rm <sandbox> --yes
ent routine create <name> --webhook --template <template> --prompt "..."   # run Claude on a webhook (or --cron, --every, --at) in a fresh sandbox per run
```

Sandboxes are addressed by name (for example `mossy-oak`) or id (`sb...`).

## Guidelines

- Prefer one sandbox per task or per repository. Give it a descriptive name: `ent new fix-login --repo acme/web`.
- Repositories passed with `--repo` are cloned into `/home/user/<name>`. Use `--cwd <name>` with `exec` and `sessions start`.
- `ent exec` runs `bash -lc` as `user`. Quote the whole command if it contains pipes: `ent exec s -- 'npm test 2>&1 | tail -50'`.
- Long-running processes must be backgrounded or they block exec. Use `nohup cmd > log 2>&1 &`, or a tmux session: `tmux new -d -s dev 'npm run dev'`.
- Commit and push from inside the sandbox with normal `git` and open pull requests with `gh pr create`. Credentials are already configured. Never ask the user for a token.
- Stop sandboxes that are idle (`ent stop`). Delete them only when the user agrees, because deletion destroys the disk.
- To reuse a prepared environment (dependencies installed, database seeded, apps signed in), save it with `ent template save <sandbox> <name>` and create new sandboxes with `ent new --from <name>`. A template is frozen: later changes to the sandbox only reach it when you save again, which makes the next version. Use `--setup` for steps every new sandbox needs, like `cd ~/app && git pull && npm ci`; it runs once as `user` after the first boot, and `ent new` shows its output if it fails.
- For work that should happen on a schedule, at a later time or on every push, make a routine (`ent routine create`, see `ent routine --help`): `--cron`, `--every`, `--at`, `--github owner/repo` (with `--on push,pull_request,tag` and `--branch main`; no setup on GitHub) or `--webhook`, in `--sandbox`, `--fork` or `--template`, or `--session` to message an existing session. Call a webhook routine's `/hooks/r/…` URL from other services. If a turn of yours is part of a routine run, finish with the ent plugin's `report_run` tool (pass or fail and a short summary).
- If `ent` reports `not signed in` or `you are signed out`, ask the user to run `ent login` (it remembers the server once installed or signed in before; otherwise `ent login <their-server-url>`).
