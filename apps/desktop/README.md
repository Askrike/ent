# ent desktop

A native desktop client for ent, written in Rust with [GPUI](https://gpui.rs), the GPU-accelerated UI framework Zed is built on. It covers the day-to-day flows: your sandboxes and Claude sessions, following and steering sessions live, answering what needs you, previews, a terminal, and routines. Admin features (users, workers, quotas, tokens, settings) stay in the web dashboard.

## What it does

- **Sign in** with the same device-code flow as `ent login` (approve a code in your browser), or reuse the ent CLI's existing sign-in. The token goes to the system keychain (Keychain on macOS, Credential Manager on Windows, Secret Service on Linux), never a plain file. Signing out deletes it, and revokes it on the server when the app created it.
- **Several servers**: Add a server (Settings → Servers, or the command palette) signs in to another ent server and keeps every sign-in, each in the keychain under its server's address. Switch between them from Settings → Servers, by clicking the server name at the bottom of the sidebar, or with Switch to … in the command palette; each server remembers the session you had open. Sign out forgets only the current server and switches to the next saved one. The app follows one server at a time, so notifications come from the server you are on.
- **Home** opens on a message box: describe a task, pick a sandbox and the model, press Return, and the new session opens. A stopped sandbox starts first, and someone with no sandbox yet gets a small one made for them.
- **Sidebar** with what needs you, your most recently opened sessions (the same order as the web dashboard, since opens are recorded on the server), every sandbox with its state, and each running sandbox's sessions, all updated live from `/api/v1/events`.
- **Quick switch**: hold Alt and press J (or K to go backwards) to step through your recent sessions, newest first; release Alt to open the highlighted one, or press Alt+1…9 to open one by its number, Escape to cancel and Alt+/ to search everything in the command palette. A single Alt+J takes you back to the session you were in before.
- **Sessions**: open one to follow its transcript live (`/sessions/{id}/events`), with markdown, collapsible tool calls, the messages waiting for the session (yours, other people's and routines') with Send now, which interrupts Claude to deliver one at once, and Cancel, updated live from `/events`, text you can select across messages and copy with Ctrl/⌘ C (double-click selects a word, triple-click a paragraph), links (Markdown links and URLs written out in text) that open in your browser, a composer (Enter sends, Shift+Enter adds a line), Interrupt, Load earlier messages, and switching the session's model from the command palette.
- **Needs you**: Claude's questions and approvals show as a card with numbered options (Alt+1…9, Alt+Esc cancels), and a plan approval shows Claude's plan above them; sign-in requests open the username and password form in your browser, and can also be answered on a remote desktop, copied from your browser with `ent signin`, or put off with Not now; requests to connect an app (connect_app) show a card with Connect (in your browser) and Not now, and requests to pay one with Pay (in your browser), I've paid, and Decline.
- **Notifications**: while the window is in the background or minimized, a desktop notification says when Claude needs you or finishes (notify-send on Linux, Notification Center on macOS). Settings → This app turns them off.
- **Sandboxes**: an overview of all of them with live CPU and memory, and per sandbox: live CPU, memory and disk, details, create (name and size, or from a template, optionally as a clean sandbox that gets none of your credentials; only the server's sizes when it turns off custom sizes; a refused create reopens the dialog with the reason and the largest size that fits), start, stop and restart (both ask first), rename, fork, save as template, Download backup of a stopped sandbox (in your browser, restored with `ent restore`), delete, and public or private preview links; previews list configured and listening ports and open private links in your browser, and a port can also get a public TCP address (host:port) for game servers, databases and other non-HTTP services when the server offers them; Terminal opens your terminal app with `ent ssh <sandbox>` (or the dashboard's terminal when the CLI is missing).
- **Desktop**: the sandbox page's Desktop button shows the sandbox's screen live inside the app, with mouse, wheel and keyboard passed through. Click the screen to type into it (Escape and app shortcuts then go to the sandbox too); Ctrl+Alt+Shift+Esc, Release keyboard or a click outside the screen gives the keyboard back. The toolbar shows the connection state, resolution and bandwidth, and opens the same desktop in your browser.
- **Templates**: start a sandbox from any ready template.
- **Settings** (your own, not the server's): the server's own links such as Billing on ent.cloud, pages that extensions add to Settings (such as Billing or Help) drawn natively, Claude accounts with their usage limits and which one is in use, reordered with the arrows (automatic switching goes down the list), the default model for new sessions, environment variables for every sandbox, GitHub and Git identity, appearance and updates. Search settings from the box at the top of each tab, by name or the words people use for them (extension pages included, by the keywords they give); on Password manager and Apps the same box filters the logins and apps; Return jumps to the best match, and the command palette finds settings too. Workers, users, quotas and API tokens stay in the web dashboard.
- **Extension pages**: each page an extension adds to Settings is a row under Settings → Account and an entry in the command palette, and opens inside the app with the web dashboard's sections: stats, Markdown text, tables (rows with links open in the browser), choices such as plans, text, email and number fields, and buttons, tinted by tone. A button sends its values with the section's fields (Return in a field presses the section's main button), asks first when the extension gave it a confirmation, shows the answer as a notice and reloads the page; when the answer opens a link, such as a checkout, it opens in your browser and the page reloads when you come back to the app. Admin pages stay in the web dashboard.
- **Routines and reminders**: schedule (including GitHub pushes, pull requests and tags), next run, last run with its session, and Run now.
- **Opening the web dashboard**: whatever the app opens in your browser (a page's Open in browser, the desktop's browser button, the terminal without the CLI, a sign-in form) goes through a one-time sign-in link, so the browser lands on the page already signed in.
- **Keyboard first**: a command palette (Ctrl/⌘K) with fuzzy search over sessions, sandboxes, previews, routines and commands, plus the shortcuts below. Light and dark themes (following the system by default).
- **Updates itself** from GitHub: every green commit of main that changes `apps/desktop` is built for Linux and Windows by `ci/build.sh` in the CI sandbox ([CI and releases](../../docs/ci.md)) and published to the rolling [`desktop` release](https://github.com/Askrike/ent/releases/tag/desktop) with `ent-desktop.json`, the build's commit and each file's SHA-256, signed with the release key (`ent-release-v2`, like the CLI's binaries). macOS builds need a Mac: `apps/desktop/scripts/build.sh macos` there, then upload `ent-desktop-macos.zip` and `ent-desktop-macos-universal` and add them to the signed manifest. The app reads that manifest 8 seconds after it connects and every 6 hours, checks its signature when it was built with `ENT_RELEASE_PUBLIC_KEY`, downloads a newer build in the background, verifies its checksum and swaps it in (the whole `ent.app` on macOS), then shows Restart to update in the sidebar. When it cannot write to its own folder, the sidebar offers the download instead. `ENT_DESKTOP_UPDATE_URL` points a fork at its own release, `ENT_DESKTOP_AUTO_UPDATE=0` turns updates off, and builds run from a `target` folder never update themselves.
- **Starts instantly** from a cached snapshot of your sandboxes and sessions while the network catches up; reconnects with backoff and resyncs after a drop, including silent drops (sleep, Wi-Fi changes): a live stream that hears nothing for 65 seconds reconnects. When billing refuses to start a sandbox, the message carries the server's button, such as Add funds.

| Shortcut | Action |
|---|---|
| Ctrl/⌘ K, Ctrl/⌘ Shift P | Command palette (also Check for updates) |
| Ctrl/⌘ N | New Claude session: an empty chat where you write the task, pick the sandbox and model, and press Return |
| Alt M | On Home and New session: next model |
| Ctrl/⌘ Shift N | New sandbox |
| Ctrl/⌘ J | Jump to the next thing that needs you |
| Alt J / Alt K (hold Alt) | Quick switch between recent sessions; release Alt to open |
| Alt / | Search sessions and everything else |
| Alt ↑ / Alt ↓ | Previous / next session in the sidebar |
| Ctrl/⌘ T | Terminal in the current sandbox |
| Ctrl/⌘ Shift O | Open a preview |
| Ctrl/⌘ C | Copy the selected text |
| Ctrl/⌘ . | Interrupt Claude |
| Ctrl/⌘ L | Focus the message box |
| Alt 1…9, Alt Esc | Answer or cancel Claude's question (on a Mac, Option still types the characters your keyboard layout puts on it, such as @, £, ç or å, while you write; Option+J, K and / still switch) |
| Page Up / Page Down, Ctrl/⌘ Home / End | Scroll the transcript |
| Ctrl/⌘ Shift H, Ctrl/⌘ Shift R | Home, Routines |
| Ctrl/⌘ , | Settings |
| Ctrl/⌘ Shift T | Light or dark theme |
| Ctrl/⌘ B | Toggle the sidebar |
| Ctrl/⌘ R | Refresh |
| Ctrl Alt Shift Esc | Release the keyboard from a sandbox's desktop |

## How it is built

- `api.rs`: blocking HTTP with `ureq` and rustls (ring), run on GPUI's background executor; server-sent events are read on dedicated threads and batched into the UI thread through channels, so the UI thread never waits on the network.
- `store.rs`: one entity with sandboxes, sessions, routines and sign-in requests, patched in place from live events; per-sandbox session refreshes are debounced.
- `transcript.rs`: the transcript is a GPUI `list` (virtualized, variable height, tail-following). Markdown is parsed once per message; new events splice rows in and tool results remeasure only their row, so streaming never re-renders the whole transcript.
- `input.rs`: a multi-line text input with IME support, built on GPUI's input handler.
- `vnc.rs`, `desktop_view.rs`: the desktop view. A dedicated thread speaks RFB 3.8 to the sandbox's TigerVNC over `/api/v1/sandboxes/{id}/vnc` (a WebSocket via `tungstenite` on rustls), decodes ZRLE, CopyRect and Raw into a BGRA framebuffer, and hands the UI thread a finished `RenderImage` at most once per frame; the view scales it to fit and maps pointer and keys (as X11 keysyms) back.
- `palette.rs`, `dialogs.rs`, `signin.rs`, `views.rs`, `workspace.rs`: the screens.
- `ext_page.rs`: extension pages from `/api/v1/pages/{extension}/{page}`, drawn with the app's own cards, buttons and Markdown, and their actions.
- Settings → This app shows the running version (commit and build time). After the app restarts into an update, it says so and names the new version.
- The app icon is the ent tree from the dashboard: embedded in the Windows `.exe`, set as the window icon, added to the Start menu on Windows and to the app launcher on Linux on first start, and bundled as `ent.icns` in the macOS `ent.app`.
- Fonts (Geist and Geist Mono, OFL) are bundled so the app looks the same everywhere.

The look follows modern agent apps (Conductor, Linear, Raycast AI, Perplexity): warm neutral greys, a black (or, in dark mode, white) primary, hairline separators, quiet status dots instead of pills, and runs of tool calls collapsed into one line.

`gpui-component` was considered and left out: its current release pins its own fork of GPUI (`gpui-pre` 0.3.16) rather than `gpui` 0.3.0, which would mean building on a fork and compiling GPUI twice, and the app needs only a handful of small widgets.

## Build

```sh
make desktop                 # Linux release binary in apps/desktop/dist/
make desktop-windows         # Windows x86_64, cross-compiled with mingw (needs shaders, see below)
make desktop-macos           # on a Mac only
apps/desktop/scripts/build.sh windows-check   # proves the Windows build compiles and links
apps/desktop/scripts/build.sh bench --events transcript.sse --copies 5
```

`ent-desktop --open <page>` opens a page once the window is up, so a page can be looked at (for example with a screenshot of the window) without driving the app: `home`, `new-session`, `sandboxes`, `routines`, `templates`, `settings`, `settings:<card>` (a Settings search label, such as `Environment`), `sandbox:<id>`, `routine:<id>` or `session:<sandbox id>/<session id>`.

Linux needs `libxkbcommon-x11-dev libwayland-dev libfontconfig-dev libfreetype-dev libx11-xcb-dev libvulkan-dev pkg-config clang`. Builds use `CARGO_BUILD_JOBS=4` and `nice` so they share a machine politely.

**Windows**: `make desktop-windows` cross-compiles with mingw. GPUI's Direct3D 11 renderer embeds shaders that only Microsoft's HLSL compiler produces, so they are checked in, compiled, under `assets/d3d11-shaders/`. When gpui is updated, `scripts/build.sh windows --recompile-shaders` rebuilds them under Wine with Microsoft's redistributable `D3DCompiler_43.dll` from its official `Microsoft.DXSDK.D3DX` NuGet package and `tools/hlslc.c`. The desktop workflow builds Windows the same way on GitHub, with the checked-in shaders, so Windows installs update themselves too. Under Wine the app gets as far as creating its Direct3D renderer, but Wine has no DirectManipulation, which gpui needs for a window, so test on real Windows 10 1903+ or 11.

**macOS**: the desktop workflow builds it on GitHub's macOS runners and signs it with the `MACOS_CERTIFICATE` secret (a base64 `.p12` with its `MACOS_CERTIFICATE_PASSWORD`), or ad hoc without one, in which case macOS asks for the keychain password again after each update. Locally it needs Apple's SDK to link AppKit and Metal, and `xcrun` to compile GPUI's Metal shaders. Apple licenses those only on Apple hardware, so run `make desktop-macos` on a Mac. It writes `apps/desktop/dist/ent.app`, signed with `MACOS_SIGNING_IDENTITY` or else with a personal certificate, "ent local code signing", that the first build creates in your login keychain, so the keychain keeps trusting the app's saved sign-in across rebuilds instead of asking for your password every time, which you can drag to Applications. With rustup it is universal; with Homebrew's Rust it is built for the Mac's own architecture.

## Benchmark

`ent-desktop --bench-scroll [--events file.sse] [--copies N] [--synthetic N] [--seconds S]` opens a transcript without network, scrolls it top to bottom and back for S seconds, and prints first-frame time, memory, frame intervals and CPU per frame (whole process and UI thread). `--exit-after-first-frame` measures startup of the real app.
