---
name: ent-parallel-agents
description: Fan work out to several Claude Code agents, each in its own ent sandbox, and collect the results (branches, pull requests, reports). Use when the user wants tasks done in parallel, background agents, "spin up N agents", or long-running autonomous work that should not block the current session.
---

# Parallel agents in ent sandboxes

Each sandbox runs its own Claude Code. It is signed in with the user's subscription, and git/gh push through the user's GitHub App. So you can hand a sandbox a task and let it work on its own.

## Recipe

1. Split the work into independent tasks. Each task gets one sandbox and one branch.
2. Create the sandboxes in parallel. Run these in the background and wait for all of them:

   ```sh
   ent new task-auth --repo owner/app &
   ent new task-docs --repo owner/app &
   wait
   ```

3. Give each sandbox a self-contained prompt. Say what done means, and that the agent should push a branch and open a draft PR:

   ```sh
   ent sessions start -s task-auth --cwd app --wait "Add rate limiting to the login endpoint. Write tests. Commit on a new branch 'rate-limit-login', push it and open a draft PR with gh. Reply with the PR URL." > auth.json 2>auth.err &
   ent sessions start -s task-docs --cwd app --wait "Document every public CLI flag in docs/cli.md. Push branch 'cli-docs' and open a draft PR. Reply with the PR URL." > docs.json 2>docs.err &
   wait
   ```

   Each one is a live Claude session the user can watch and join from the dashboard. With `--wait`, `ent sessions start` returns when Claude finishes its first turn, or after 30 minutes at most. Redirected to a file, it writes the session as JSON: `id` is the session id, `lastMessage` is Claude's answer (`jq -r .lastMessage auth.json`), and `working` is true if Claude was still busy when the wait ended, in which case it exits 1; then check on it later with `ent sessions -s <sandbox> --list`. Without `--wait` it returns at once.

4. Check results with `jq -r .lastMessage` on the files, `gh pr list` locally, or `ent exec <sandbox> --cwd app -- git log --oneline -5`.
5. Follow up in the same session with `ent sessions send -s <sandbox> <id> --wait "..."`; the message is delivered when Claude finishes its turn and prints its reply. `--at 16:00` sends it later instead.
6. Stop the sandboxes when you are done (`ent stop task-auth task-docs`). Delete them only when the user agrees.

## Tips

- When every task needs the same slow setup (dependencies, a seeded database, a build), do it once in one sandbox, then `ent fork <sandbox> task-auth` for each task instead of `ent new`. Forks copy the disk, so they start ready. If you will fan out from that setup again later, save it once with `ent template save <sandbox> <name>` and use `ent new --from <name> task-auth`, so later changes to the sandbox do not leak into new tasks.
- Use `--size large` for heavy builds. Check capacity with `ent worker ls`.
- To follow a session while it works, open it in the dashboard or attach with `ent sessions -s <sandbox> <id>`. `ent sessions interrupt` stops the current turn and `ent sessions stop` stops Claude; a later message resumes it.
- If two agents touch the same files, their PRs will conflict. Split tasks by area of the codebase.
