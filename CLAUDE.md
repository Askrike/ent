# ent

Open source, self-hostable cloud sandboxes (microVMs) for coding agents, with a Go control plane, self-registering worker nodes, a CLI, an MCP server, skills and a web dashboard.

## Rules

- Never add code comments of any kind, in any language (Go, TypeScript, shell, YAML, SQL, CSS). Code must explain itself through naming and structure.
- Most of the system is written in Go. The dashboard is the exception.
- Subagents that write code must work in their own git worktree.
- Never delete user files outside of build artifacts this project creates.
- The repository is github.com/Askrike/ent, and it is public: never commit secrets, private hostnames or IP addresses, work emails or customer data. Do not push to the archived Askrike/ent-dev or the old anforsm/bat.dev.
- Work in your own git worktree, not in the shared main checkout, so uncommitted changes from different sessions never mix.
- Claude owns this codebase. When work is finished and verified, merge it to main yourself instead of waiting for the user, and keep main in sync with what is deployed. Never leave finished work on a loose branch or uncommitted.
- Deploy only code that is pushed to main. The deploy scripts and the daily user-flow QA live in the private Askrike/ent-cloud repository; they build a fresh checkout of main from this repository, so merge first and never deploy from a branch or a dirty working tree.
- Nothing runs in GitHub Actions. CI and releases run in an ent sandbox (see `docs/ci.md`): it runs `ci/check.sh` on every commit of main and of pull requests from this repository and posts the result as the `ent-ci` commit status, publishes every green commit of main as the `edge` release, and turns every `v*` tag into a release. Change the checks in `ci/check.sh` and the build in `ci/build.sh`.
- Keep the invariants in `SECURITY.md`. When a security guard test fails (`internal/archtest`, the route inventory, setting classes, worker request decoders, the firewall namespace test), fix the code; never loosen the guard or add an allowlist entry just to make it pass.
