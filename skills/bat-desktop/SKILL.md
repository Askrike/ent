---
name: bat-desktop
description: Use the desktop and Chrome inside a båt sandbox, for browser automation, end-to-end checks, screenshots, or logging in to websites. Use when a task needs a real browser or GUI in the sandbox, or when the user mentions Claude in Chrome, the desktop, or VNC.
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

- `bat desktop <sandbox>` opens the desktop in the dashboard (noVNC in the browser).
- `bat desktop screenshot|click|type|key|scroll|drag|launch|windows|focus <sandbox> ...` controls any app from outside, and the båt MCP server exposes the same as `desktop_*` tools that take a `sandbox` argument.
- `bat tools <sandbox> on|off desktop` (or the sandbox's Tools in the dashboard) controls whether that sandbox gets the `desktop` MCP server. The same works for `browser`, `devtools` and `android`; every tool is on in a new sandbox, and `bat new --without <tool>` leaves one out.
- `bat forward <sandbox> 5901` exposes it to a native VNC viewer at `localhost:5901`.

## Claude in Chrome

The Claude in Chrome extension is preinstalled through Chrome policy. It needs a full claude.ai login, not the setup token that sandboxes get by default. To turn it on:

1. Open the desktop. In Chrome, click the Claude extension and sign in to claude.ai.
2. In a terminal in the sandbox, run `claude`, then `/login` and finish the login in Chrome. After that, new shells drop the injected `CLAUDE_CODE_OAUTH_TOKEN`.
3. Start Claude with `claude --chrome`. Run `/chrome` to check that the browser is connected.
