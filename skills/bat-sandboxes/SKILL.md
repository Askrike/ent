---
name: bat-sandboxes
description: Create and work in båt sandboxes (persistent Linux microVMs on the user's own servers) with the bat CLI. Use when the user asks to run something in a sandbox, a VM, "on bat", in an isolated or remote environment, or to try code without touching their machine.
---

# Working with båt sandboxes

båt runs persistent Ubuntu 24.04 microVMs on the user's own servers. Each sandbox has:

- user `user` (home `/home/user`) with passwordless `sudo`, systemd and Docker
- Node 24 + pnpm + bun, Python 3.12 + uv, Go, Rust, gh, git, ripgrep, jq, ffmpeg
- Claude Code (`claude`), already signed in to the owner's subscription
- `git` and `gh` authenticated through the owner's GitHub App (HTTPS remotes, push works)
- an XFCE desktop with Chrome on display `:1`

Sandboxes never time out. They keep running until stopped or deleted, and their disk survives stop/start and server reboots.

## Commands

The CLI is `bat`. When stdout is not a terminal, every command prints JSON. Add `--json` to force it.

```sh
bat new [name] [--size small|medium|large] [--repo owner/name]... [-e KEY=VALUE]...   # waits until running
bat ls                                   # list sandboxes
bat info <sandbox>
bat exec <sandbox> [--cwd dir] -- <command...>   # streams output, returns the exit code
bat ssh <sandbox>                        # interactive shell
bat push <sandbox> <local-dir> [remote-dir]      # copies git-tracked files to /home/user/<dir>
bat pull <sandbox> <remote-path> [local-dir]
bat host <sandbox> <port> [--public]     # HTTPS URL for a port
bat host <sandbox>                       # list ports that something listens on
bat forward <sandbox> <port>[:local]     # tunnel a port to localhost
bat prompt <sandbox> "task"              # run Claude Code inside, stream progress
bat stop|start|restart <sandbox>
bat rm <sandbox> --yes
bat trigger create <name> --fork <sandbox> --prompt "..."   # webhook URL that runs Claude in a fresh fork per event
```

Sandboxes are addressed by name (for example `salty-sloop`) or id (`sb...`).

## Guidelines

- Prefer one sandbox per task or per repository. Give it a descriptive name: `bat new fix-login --repo acme/web`.
- Repositories passed with `--repo` are cloned into `/home/user/<name>`. Use `--cwd <name>` with `exec` and `prompt`.
- `bat exec` runs `bash -lc` as `user`. Quote the whole command if it contains pipes: `bat exec s -- 'npm test 2>&1 | tail -50'`.
- Long-running processes must be backgrounded or they block exec. Use `nohup cmd > log 2>&1 &`, or a tmux session: `tmux new -d -s dev 'npm run dev'`.
- Commit and push from inside the sandbox with normal `git` and open pull requests with `gh pr create`. Credentials are already configured. Never ask the user for a token.
- Stop sandboxes that are idle (`bat stop`). Delete them only when the user agrees, because deletion destroys the disk.
- For work that should happen on every push or other event, make a trigger (`bat trigger create`, see `bat trigger --help`) on a prepared sandbox and call its URL from GitHub Actions. If your prompt says you are in a triggered run, finish with `bat trigger report pass|fail "<summary>"`.
- If `bat` reports `not logged in`, ask the user to run `bat login <their-server-url>`.
