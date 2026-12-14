---
name: ent-desktop
description: Use the desktop and Chrome inside an ent sandbox, for browser automation, end-to-end checks, screenshots, or logging in to websites. Use when a task needs a real browser or GUI in the sandbox, or when the user mentions the desktop or VNC.
---

# Desktop and browser in a sandbox

Every sandbox runs an XFCE desktop (1920x1080, display `:1`) with Google Chrome. Chrome starts with remote debugging on `127.0.0.1:9222`.

## For agents inside the sandbox

Claude Code in the sandbox has a `browser` MCP server (Playwright attached to the visible Chrome over CDP). Use it to navigate, click, type and take screenshots. Everything happens in the real Chrome window that the user can watch. Logins persist in Chrome's profile at `~/.config/bat-chrome`.

It also has a `desktop` MCP server that controls the whole screen like a person: `desktop_screenshot`, `desktop_click`, `desktop_type`, `desktop_key`, `desktop_scroll`, `desktop_drag`, `desktop_launch`, `desktop_windows`, `desktop_focus`. Use it for native apps (editors, terminals, installers). Take a screenshot after every action. Coordinates are pixels in the screenshot.

Other options:

- Playwright or Puppeteer scripts: `chromium.connectOverCDP('http://127.0.0.1:9222')`
- GUI tools: `DISPLAY=:1 xdotool ...`; screenshots with `DISPLAY=:1 import -window root shot.png`

## For the user

- `ent desktop <sandbox>` opens the desktop in the dashboard (noVNC in the browser).
- `ent desktop screenshot|click|type|key|scroll|drag|launch|windows|focus <sandbox> ...` controls any app from outside, and the ent MCP server exposes the same as `desktop_*` tools that take a `sandbox` argument.
- `ent tools <sandbox> on|off desktop` (or the sandbox's Tools in the dashboard) controls whether that sandbox gets the `desktop` MCP server. The same works for `browser`, `devtools` and `android`; every tool is on in a new sandbox, and `ent new --without <tool>` leaves one out.
- `ent forward <sandbox> 5901` exposes it to a native VNC viewer at `localhost:5901`.
