# redraw

Finds what a screenshot misses: states of the page that last a few milliseconds.

It opens its own Chrome window over the DevTools protocol (Chrome must listen on `--cdp`, default `http://127.0.0.1:9222`), drives it from a steps file, and records three things at once:

- every frame Chrome's compositor paints (`Page.startScreencast`, every frame, PNG),
- every DOM mutation, layout shift, long animation frame, slow input and page error, from a script injected before the page's own,
- console errors, exceptions, failed requests and HTTP errors.

The analyzer then reports:

- short-lived visual states: frame B differs from A and the page is back to A within `--transient` (150 ms), with the before, during and after frames saved under `transients/`,
- elements added and removed again within the threshold, nodes detached and re-attached, attributes and text that change and change back,
- writes of identical values, heavy child churn, layout shifts with their sources, long frames with the scripts in them, frame gaps.

Module preloads, prefetch links, import maps and the hydration data script that Remix adds to and removes from `<head>` while it loads a page are counted once as `loader-churn` and kept out of the other findings: they are never painted.

```
go run ./cmd/redraw run --url https://bat-dev.forsman.ai/sandboxes --steps flow.txt --out /tmp/rec
go run ./cmd/redraw run --mobile --width 393 --height 852 --url ... --steps flow.txt --out /tmp/rec-phone
go run ./cmd/redraw record --attach bat-dev.forsman.ai/sessions --duration 30s --out /tmp/rec
go run ./cmd/redraw analyze --transient 100ms /tmp/rec
```

The window shares cookies with the rest of that Chrome, so sign in once (`ent dashboard-link`, then `goto` that URL as the first step) and later recordings are signed in.

A steps file has one step per line; `go run ./cmd/redraw` lists them. Selectors are CSS or `text=Visible text`. `click`, `hover`, `waitfor` and friends take the rest of the line as the selector (`waitfor` and `waitgone` may end with a timeout in ms); steps that press or point scroll their element into view first, while `waitfor`, `expect` and `waitgone` never scroll, so they cannot cause the jumps they watch for; `type` and `fill` need the selector in quotes when it has spaces. `sh CMD` runs a shell command and waits for it, `spawn CMD` starts one and goes on, so a recording can watch the page react to the CLI; their output is in `events.jsonl`:

```
goto https://bat-dev.forsman.ai/sessions
waitfor text=New session
click text=New session
waitfor [role=dialog]
press Escape
throttle slow3g
reload
viewport 393 852 mobile
media dark
shot sessions-dark
sh ent stop my-sandbox
waitfor text=Stopped 30000
```

A `shot` step is marked in `events.jsonl` when it starts and ends (`shot-done`), and transients that start while Chrome is taking the screenshot are left out: in phone emulation Chrome paints the page at device scale for the capture, which looked like a full-screen zoom for one frame.

Read `report.md` first, then open the `transients/NNN-*.png` triples for anything a person would notice. A state that recurs many times in one place is usually a caret or a spinner and is marked as such.

## States

Besides frames, the injected script keeps a semantic signature of the page: after every batch of DOM mutations (at most once per animation frame, and on input, focus, scroll and every 500 ms) it describes the visible elements that a set of state probes match and logs `{"k":"state","sig":{...}}` to `events.jsonl` when the description changed. Each element is its tag, role, `aria-label`, short title, `tone-*` class, `data-state`, `data-status`, `data-visible`, `data-from` and similar attributes, `disabled`, placeholder, value length, focus, whether it holds a spinner, and its visible text. Relative times and clock times in text become `#t` and `#:#`, spinner glyphs and `aria-hidden` text are dropped, so a ticking "3s ago" or a spinning icon is not a new state.

The default probes cover the session page: `status` (the session pill), `live` (the live dot), `bar` (the sticky transcript bar), `transcript` (the last six messages, tool groups, questions and notices), `labels` (the last six Queued, Sending, Next and "from" labels), `activity` (working, waiting, loading, empty, jump to latest), `mailbox` and `mailbox-controls`, `composer` (input, Send or Queue, Stop, slash menu, keys), `banners` (callouts, questions, routine cards, alerts), `dialogs`, `toasts` and `heading`, plus the path. `--probes FILE` adds or replaces probes, one `NAME SELECTOR` per line; `NAME:6` keeps only the last six matches, which keeps a growing list to its tail, and the selector `-` removes a probe. The step `probe NAME SELECTOR` does the same in the middle of a recording, for example `probe rows:4 .session-row` on the sessions list.

`redraw states DIR` (run by `redraw run` after the analysis) turns the signatures into a state machine:

- `states.json`: nodes (distinct states with a summary, first and last time, total dwell, visits, shortest visit, the full signature and the per-probe diff from the state before their first visit), edges (from, to, count, the step, mark or shell command active when it happened and how many ms after it) and the timeline of visits with their dwell,
- `states/S07.png`: the first compositor frame painted after the state appeared,
- `states.html`: a Mermaid diagram of the graph, the timeline, a table of states with thumbnails and diffs, and the transitions.

Two signatures are the same state when they differ only in text longer than 32 characters, so a streaming answer or a growing message is one state while a label like Queued or Sending still counts. It flags `flicker` (a visit shorter than `--transient`), `bounce` (A→B→A where B lasted under a second) and `spontaneous` transitions (no click, key, navigation, probe or shell command in the 1.5 s before; `wait`, `waitfor`, `expect`, `mark` and `shot` do not count). Spontaneous edges are dashed in the diagram, flicker states red and bounces yellow. Review a recording by walking the diagram: every state should be one a person could be shown on purpose, and every edge should have a cause.

```
go run ./cmd/redraw run --url about:blank --steps flow.txt --probes probes.txt --out /tmp/rec
go run ./cmd/redraw states --transient 100ms /tmp/rec
```
