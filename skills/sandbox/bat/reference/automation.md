# Templates, forks, triggers and båt in sandboxes

## Forks

A fork copies a sandbox's disk as it is now into a new sandbox on the same worker (or, for a stopped sandbox whose worker is full, another worker in its group), with the same size, repositories and environment variables. Files, packages, git checkouts and Claude history carry over; processes do not. Forking a running sandbox pauses writes for the copy but restarts nothing. Dashboard: Fork on the Overview; CLI: `bat fork <sandbox> [name]`. Useful before risky changes and for running several agents from the same state.

## Templates

A template is a frozen copy of a sandbox's disk, saved with Save as template (dashboard) or `bat template save <sandbox> <name> [--setup '<command>']`. Saving again makes the next version; sandboxes made from older versions keep their own copy. Saving does not boot the copy, so it costs disk only.

New sandboxes start from a template in seconds (New sandbox → Start from, or `bat new --from <name>`), with any size at least as large as the template's disk. They get their own identity. The optional setup command runs once in each new sandbox after first boot, and its result shows on the sandbox's Overview. Everything on the disk carries over, including Chrome sign-ins and Claude history.

Templates belong to the user who saved them and live on one worker; sandboxes made from a template run on that worker when it has room, and otherwise on another worker in its group, which takes a few minutes while the disk is copied.

## Triggers

A trigger is a webhook URL plus a prompt. A POST of JSON to the URL starts a run: Claude works in a fresh sandbox from a template (`--template`), a fork of a sandbox (`--fork`), or an existing sandbox (`--sandbox`), and ends with a verdict, pass or fail, with a summary, through `bat trigger report` inside the run's sandbox.

- `{{path.to.field}}` in the prompt is filled from the event JSON, and the payload is appended to the prompt as untrusted data.
- The webhook answers 202 with a `statusUrl` to poll, so GitHub Actions can wait for the verdict and turn it into a commit check. The trigger page shows a ready-made workflow.
- While a run is active new events are skipped unless `--parallel`. `--max-runs-per-day` caps webhook-started runs; manual runs always start.
- After a run the template sandbox or fork is stopped by default (`--cleanup delete` or `keep`).
- Manage on $BAT_URL/triggers or with `bat trigger create | ls | run | runs | limit | enable | disable | rotate | rm`.

## båt in sandboxes

With Settings → båt in sandboxes on (or `bat config sandbox-access`), sandboxes get the `bat` CLI, the `bat` MCP server and skills for driving båt, signed in with a token that sees only sandboxes created from that sandbox. Then Claude can create sandboxes, fork, prompt Claude in them and collect results. An **admin sandbox** (`bat admin <sandbox>`) gets a token with the owner's full access instead. Without either, the `bat` CLI is not available inside the sandbox.
