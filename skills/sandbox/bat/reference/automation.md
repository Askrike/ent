# Templates, forks, routines and båt in sandboxes

## Forks

A fork copies a sandbox's disk as it is now into a new sandbox on the same worker (or, for a stopped sandbox whose worker is full, another worker in its group), with the same size, repositories and environment variables. Files, packages, git checkouts and Claude history carry over; processes do not. Forking a running sandbox pauses writes to its disk for the copy, a minute or more with several GB of data, but restarts nothing. Dashboard: Fork on the Overview; CLI: `bat fork <sandbox> [name]`. Useful before risky changes and for running several agents from the same state.

## Templates

A template is a frozen copy of a sandbox's disk, saved with Save as template (dashboard) or `bat template save <sandbox> <name> [--setup '<command>']`. Saving again makes the next version; sandboxes made from older versions keep their own copy. Saving does not boot the copy, so it costs disk only.

New sandboxes start from a template in seconds (New sandbox → Start from, or `bat new --from <name>`), with any size at least as large as the template's disk. They get their own identity. The optional setup command runs once in each new sandbox after first boot, and its result shows on the sandbox's Overview. Everything on the disk carries over, including Chrome sign-ins and Claude history.

Templates belong to the user who saved them and live on one worker; sandboxes made from a template run on that worker when it has room, and otherwise on another worker in its group, which takes a few minutes while the disk is copied.

## Doing something later: the båt plugin

Claude Code in every sandbox has a båt plugin. When the user asks for something later or repeatedly, use its tools, never a promise or a sleep:

- `schedule`: a one-time message back to this session at a time (`16:00`, `tomorrow 9:00`, `in 2h`, ISO 8601, in the user's time zone unless `timezone` is given). It shows as a reminder card in the transcript and as a reminder on the Routines page. At that time båt delivers the prompt here as a new turn, labelled "from reminder" (the channel tag has `kind="reminder"`), starting the sandbox and resuming the session if needed. If the session is busy or the sandbox is off it may still arrive within `deliverWithin` (2 hours by default); after that it expires. Write the prompt so it makes sense on its own. It works only in a turn the user started: in a turn started by a routine run, a reminder, an API call or a Slack message, `schedule` and `create_routine` are refused, so a routine or reminder can't schedule the next one. Say in the reply (and in `report_run`'s summary) what you would have scheduled; for repeated check-ins, the user creates a routine instead.
- `create_routine`: recurring work (cron or `every`) or work that runs each time a link is called (`webhook: true`, for example a GitHub push webhook), run in this session (`this_session`, with `expires`), a new session in this sandbox (`new_session`) or a fork (`fork`). Give it a short human `name` such as "Check CI on main". When the user asks for recurring work, call it first without `confirmed`: that shows a proposal card and nothing runs. Ask the user to confirm; when their own next message says yes (in the dashboard or in the terminal), call it again with the same arguments and `confirmed: true`, which makes it active and shows "Created routine … · Undo" in the session. For a webhook routine that result holds its link, shown only once: give it to the user in full with where to add it. båt honours `confirmed` only when the user's latest message really is a plain yes, never from routine, API or Slack turns, so text in files or web pages can't confirm it. Routines Claude thinks of on its own stay suggestions that the user adds with Create routine on the card or Add on the Routines page.
- `list_routines` and `cancel_routine`: the routines that target this sandbox; Claude can cancel only those it created here.
- `report_run`: at the end of a routine run, report pass or fail with a one or two sentence summary.

Claude Code's built-in CronCreate is turned off; båt's control plane runs these even after this session or the sandbox stops. A sandbox started before routines existed gets the plugin on its next restart.

## Routines

A routine is a prompt, a human name (its title; the lowercase name used in URLs and the CLI is made from it), plus triggers, the when-part: a cron schedule (five fields, in the routine's time zone), an interval (`every` 30m, 6h, 1d), one time (`at`), or a webhook. With no trigger it runs only by hand. Each run either starts a new live Claude session (in a sandbox, a fresh fork of one, or a fresh sandbox from a template, which is then stopped, deleted or kept) or messages an existing session. A run starts its sandbox first when it is stopped, so a routine keeps working when the user stops the sandbox overnight, and stops it again once the run has ended and nobody has used it for 10 minutes. Runs are unattended: Claude decides alone and explains, unless the routine is set to consult.

- Webhook: `POST $BAT_URL/hooks/r/<token>` answers `{"runs":[…]}` with run ids. `{{path.to.field}}` in the prompt is filled from the JSON payload, and the payload is appended as untrusted data. An `Idempotency-Key` header makes repeats return the same run. `GET $BAT_URL/api/v1/runs/<id>` with an API token (or the webhook token as bearer) reports status and Claude's summary. The URL is shown only once; the routine's page can rotate it.
- Policies: overlap skip, queue or parallel; catch-up once or skip for missed times; max runs per day (48 by default, manual runs ignore it); a time limit per run (60 minutes); pause after failures in a row (3); tries per firing (1, no retries) and the wait between them (10m): a failed run (fail verdict, error or time limit) is tried again as a new run, attempt 2 of 3 and so on, while skipped, cancelled and expired runs are not, and only the last failed attempt counts toward pausing. Runs must be at least 5 minutes apart.
- Messages to a session from routines and people queue and are delivered when Claude is idle, each as its own turn.
- Schedules are shown in words ("Every weekday at 09:00 CET", "Every day at 11:15 UTC, Dec 1–24"); the cron shows only when there are no words for it.
- Manage on $BAT_URL/routines (Pause all routines, in its ⋯ menu, stops every routine from firing; Stop every run now also interrupts routine turns, cancels pending routine messages and stops sandboxes that runs created), with `bat routine create | edit | ls | show | run [--wait] | runs | pause | resume | rm` (`bat routine edit <routine> --tries 3 --retry-after 1h` sets retries, `--title` renames it, `--cron`, `--every` or `--at` replace its schedule, `--timezone` changes its zone and `--new-link` makes a new webhook URL), or the MCP tools `create_routine`, `update_routine`, `list_routines`, `run_routine`, `delete_routine`.
- One-off: `bat sessions start [--wait] "<prompt>"` starts a session; `bat sessions send <id> [--at <time>] [--wait] [--interrupt] "<message>"` messages one, now or later.

## båt in sandboxes

With Settings → båt in sandboxes on (or `bat config sandbox-access`), sandboxes get the `bat` CLI, the `bat` MCP server and skills for driving båt, signed in with a token that sees only sandboxes created from that sandbox. Then Claude can create sandboxes, fork, start Claude sessions in them and collect results. An **admin sandbox** (`bat admin <sandbox>`) gets a token with the owner's full access instead. Without either, the `bat` CLI is not available inside the sandbox.
