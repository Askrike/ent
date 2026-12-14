# ent's source code

ent is open source: https://github.com/Askrike/ent (Apache-2.0). When these reference files do not answer a question, read the code instead of guessing. The code is the truth; these files are a summary of it.

## Get it

Clone it outside the user's projects, read-only, and check out the commit this sandbox runs:

```sh
src=~/.cache/bat-source
[ -d "$src/.git" ] || gh repo clone Askrike/ent "$src" -- --filter=blob:none --quiet
git -C "$src" fetch --quiet origin
git -C "$src" checkout --quiet --detach "$(bat-agent version)" 2>/dev/null || git -C "$src" checkout --quiet --detach origin/main
```

`bat-agent version` prints the commit the sandbox agent was built from, which matches the control plane in normal deployments. For a quick look without cloning, `gh api repos/anforsm/bat.dev/contents/<path> --jq .content | base64 -d` reads one file.

If the clone fails with "not found", the repository is not visible to the user's GitHub account. Say so and answer from these reference files.

## Where things are

| Path | What it is |
|---|---|
| `README.md` | features, quickstart, CLI reference, how it works: start here |
| `docs/self-hosting.md`, `deploy/install-server.sh` | installing and running the control plane and workers |
| `cmd/bat` | the single `ent` binary: CLI, control plane (`ent server`) and worker |
| `cmd/bat-agent` | the agent inside each sandbox, also `expose` and `bat-android` |
| `internal/server` | control plane HTTP API, auth, previews (`proxy.go`), sandbox setup (`provision.go`), Claude sessions and their message queue, routines, templates |
| `internal/server/sandbox_memory.go` | the CLAUDE.md that every sandbox gets |
| `internal/agent` | what the agent does in the VM: files, commands, ports, GitHub tokens |
| `internal/worker` | worker nodes: Cloud Hypervisor VMs, networking, forks, the sandbox image (`image/provision.sh` lists what is installed) |
| `internal/cli` | `ent` CLI commands |
| `internal/mcp` | the MCP server, registered as `ent` (its tools are `mcp__ent__*`; installs from before the rename used `bat`) |
| `internal/claudeplugin`, `internal/batchannel` | the ent plugin for Claude Code in each sandbox: the `schedule`, `create_routine`, `list_routines`, `cancel_routine` and `report_run` tools, and delivery of queued messages |
| `internal/desktop`, `internal/sandboxtools` | desktop MCP, DevTools MCP, Android |
| `internal/store` | SQLite schema and queries |
| `web/` | the dashboard (Remix 3, TypeScript); `web/app/routes.ts` lists its pages |
| `skills/` | skills for agents outside sandboxes; `skills/sandbox/ent` is this skill |
| `qa/user-flows/` | step-by-step descriptions of what users do in the dashboard |

Search with `rg`, for example `rg -n "Port not shared" ~/.cache/bat-source` to find where an error message comes from.

## Reporting problems

If you find a bug in ent, tell the user what you found with file and line references. Open an issue with `gh issue create -R Askrike/ent` only if the user asks you to.
