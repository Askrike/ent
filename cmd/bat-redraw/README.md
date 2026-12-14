# bat-redraw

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
go run ./cmd/bat-redraw run --url https://bat-dev.forsman.ai/sandboxes --steps flow.txt --out /tmp/rec
go run ./cmd/bat-redraw run --mobile --width 393 --height 852 --url ... --steps flow.txt --out /tmp/rec-phone
go run ./cmd/bat-redraw record --attach bat-dev.forsman.ai/sessions --duration 30s --out /tmp/rec
go run ./cmd/bat-redraw analyze --transient 100ms /tmp/rec
```

The window shares cookies with the rest of that Chrome, so sign in once (`ent dashboard-link`, then `goto` that URL as the first step) and later recordings are signed in.

A steps file has one step per line; `go run ./cmd/bat-redraw` lists them. Selectors are CSS or `text=Visible text`. `click`, `hover`, `waitfor` and friends take the rest of the line as the selector (`waitfor` may end with a timeout in ms); steps that press or point scroll their element into view first, while `waitfor`, `expect` and `waitgone` never scroll, so they cannot cause the jumps they watch for; `type` and `fill` need the selector in quotes when it has spaces. `sh CMD` runs a shell command and waits for it, `spawn CMD` starts one and goes on, so a recording can watch the page react to the CLI; their output is in `events.jsonl`:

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
