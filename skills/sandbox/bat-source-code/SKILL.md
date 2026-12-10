---
name: bat-source-code
description: Find out how båt itself works by reading its source code, which is on GitHub at anforsm/bat.dev. Use when a question about båt, this sandbox, the dashboard, previews, triggers, templates or the bat CLI is not answered by the other båt skills, when something in båt behaves unexpectedly, or when the user wants to change or self-host båt.
---

# båt's source code

båt is open source: https://github.com/anforsm/bat.dev (MIT). When the other båt skills do not answer a question, read the code instead of guessing.

## Get it

Clone it outside the user's projects, read-only, and check out the commit this sandbox runs:

```sh
src=~/.cache/bat-source
[ -d "$src/.git" ] || gh repo clone anforsm/bat.dev "$src" -- --filter=blob:none --quiet
git -C "$src" fetch --quiet origin
git -C "$src" checkout --quiet --detach "$(bat-agent version)" 2>/dev/null || git -C "$src" checkout --quiet --detach origin/main
```

`bat-agent version` prints the commit the sandbox agent was built from, which matches the control plane in normal deployments. For a quick look without cloning, `gh api repos/anforsm/bat.dev/contents/<path> --jq .content | base64 -d` reads one file.

If the clone fails with "not found", the repository is not visible to the user's GitHub account. Say so and answer from the other båt skills.

## Where things are

| Path | What it is |
|---|---|
| `README.md` | features, quickstart, CLI reference, how it works: start here |
| `docs/self-hosting.md` | running the control plane and workers |
| `cmd/bat` | the single `bat` binary: CLI, control plane (`bat server`) and worker |
| `cmd/bat-agent` | the agent inside each sandbox, also `expose` and `bat-android` |
| `internal/server` | control plane HTTP API, auth, previews (`proxy.go`), sandbox setup (`provision.go`), Claude sessions, triggers, templates, schedules |
| `internal/server/sandbox_memory.go` | the CLAUDE.md that every sandbox gets |
| `internal/agent` | what the agent does in the VM: files, commands, ports, GitHub tokens |
| `internal/worker` | worker nodes: Cloud Hypervisor VMs, networking, forks, the sandbox image (`image/provision.sh` lists what is installed) |
| `internal/cli` | `bat` CLI commands |
| `internal/mcp` | the `bat` MCP server |
| `internal/desktop`, `internal/sandboxtools` | desktop MCP, DevTools MCP, Android |
| `internal/store` | SQLite schema and queries |
| `web/` | the dashboard (Remix 3, TypeScript); `web/app/routes.ts` lists its pages |
| `skills/` | skills for agents outside sandboxes; `skills/sandbox/` holds the ones in this sandbox |
| `qa/user-flows/` | step-by-step descriptions of what users do in the dashboard |

Search with `rg`, for example `rg -n "Port not shared" ~/.cache/bat-source` to find where an error message comes from.

## Reporting problems

If you find a bug in båt, tell the user what you found with file and line references. Open an issue with `gh issue create -R anforsm/bat.dev` only if the user asks you to.
