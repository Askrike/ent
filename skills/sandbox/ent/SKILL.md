---
name: ent
description: How ent works - this sandbox, the dashboard, sessions, previews, files, accounts, GitHub, Claude subscriptions, sizes, templates, forks, routines, the CLI and ent's source code. Read it whenever a request touches ent or this environment, whenever the user asks what is possible here or how to do something, and before telling the user about any ent feature, button or limit.
---

# ent

ent gives people their own computers in the cloud. Each one is a **sandbox**: a persistent Ubuntu 24.04 microVM on servers that the user or their organization runs themselves. Claude Code runs inside the sandbox and does the work there, and the user follows and steers it from the ent **dashboard** in a browser or phone, or from the `ent` CLI on their own computer. You are that Claude.

This file is the overview. The reference files hold the details; read the ones that matter for the task:

| File | What it covers |
|---|---|
| `reference/sandbox.md` | the machine: software, lifecycle, what survives what, sizes, networking, environment, browser profiles, the agent |
| `reference/dashboard.md` | every dashboard page and what a user can do there, sessions, notifications, file attachments |
| `reference/previews.md` | how ports are published, private and public links, the preview proxy, host checks |
| `reference/accounts.md` | users, admins and quotas, who can reach what, GitHub, Claude subscriptions, environment variables, apps, sharing |
| `reference/automation.md` | templates, forks, routines and doing things later, ent in sandboxes |
| `reference/cli.md` | the `ent` CLI on the user's computer and the commands inside the sandbox |
| `reference/source.md` | where ent's source code is and how it is laid out |

## The shape of it

- **Control plane**: one server that runs the dashboard and API at `$BAT_URL`, publishes previews under `$BAT_PREVIEW_DOMAIN`, stores state in SQLite, and hands out credentials.
- **Workers**: Linux servers with KVM that run sandboxes with Cloud Hypervisor. They connect out to the control plane. Each is in a group (`default` unless an admin set one); a new sandbox goes to the roomiest worker in its group (`ent new --group gpu` picks another). A sandbox's disk lives on its worker; a stopped sandbox can move to another worker (`ent move`, or automatically when it is started and its worker is full or draining).
- **Sandbox**: a VM with its own kernel, systemd, Docker and disk. This one is `$BAT_SANDBOX_NAME` (ID `$BAT_SANDBOX_ID`).
- **Agent**: `bat-agent` inside each sandbox. It applies configuration from the control plane (files such as this skill, environment, credentials), proxies ports and terminals, and refreshes GitHub tokens.

## Facts that shape most answers

- The sandbox is not the user's computer. You cannot see or reach their machine, phone or local files; everything moves through the dashboard, the CLI, links or GitHub.
- The user sees what you do: the conversation streams live to the dashboard, and the sandbox's screen (Chrome and every window) is watchable and usable at $BAT_URL/sandboxes/$BAT_SANDBOX_NAME?tab=desktop.
- Nothing times out. Unless the server or user set an auto-stop time, nothing stops on its own when idle: the sandbox runs until someone stops it and its disk lasts until it is deleted. With auto-stop, a sandbox where no session works, no terminal or desktop is open, nothing calls it and the CPU stays under 10% is stopped cleanly after that idle time; a server can also delete sandboxes that stay stopped too long. See `reference/sandbox.md` (Lifecycle). Processes end on stop or restart.
- Ports are reached through preview links: private ones are signed and expire after 7 days, public ones work for anyone while something listens on the port.
- The dashboard sends push notifications to the user's devices when a session needs them or finishes, once they turn them on in Settings → Notifications. There are no texts or emails.
- Sandboxes belong to one user; only that user and ent admins can reach them.
- Website sign-ins go through the `request_login` tool, never through the chat or "sign in on the desktop yourself". Its card (in the dashboard, on the phone, and as a prompt in `ent claude`) offers: Sign in here (the user signs in to this sandbox's Chrome live in the card, no permissions needed, and the surest route for Google and YouTube), copying the site's cookies from Chrome, Firefox, Brave, Edge, Arc or Safari on their computer with `ent signin <request-id>` or automatically while `ent claude` is attached, and a login saved encrypted in Settings → Logins, typed in with `fill_secret`. Claude chooses the login's fields by passing `fields` to `request_login` (only a password, a customer number and PIN, a security answer, and so on), and the user can add or remove fields themselves when adding a login in Settings → Logins. On a Mac, Chrome-family browsers ask for the Keychain once; Safari needs Full Disk Access for the terminal app the user runs `ent` in, granted in System Settings → Privacy & Security → Full Disk Access, and the app must be quit and reopened. On Windows, Chrome-family browsers must be fully closed while ent copies (they lock their cookie file), and Chrome's own cookies cannot be copied there at all (app-bound encryption): suggest Firefox, Edge or Sign in here. If an import fails, the tool result says why: pass that on and suggest Sign in here or another browser.
- When Claude signs up on a site for an account it will own (a test account for an app it builds, or a service the user asked it to register for), it calls `create_login` with the site and username: the control plane generates a strong password (24 characters with symbols by default; `passwordLength` and `noSymbols` for picky sites, and calling it again with the same site and username replaces the password), saves the login in the user's Settings → Logins marked "Created by Claude in <sandbox>", grants it to that sandbox, and returns only the login id and field names. Claude types the password with `fill_secret`, so it never enters the transcript. Snapshots and scripts read input values, so after `fill_secret` Claude checks that page with screenshots until the form is submitted; as a safety net the sandbox's browser MCP, DevTools MCP, `agent-browser` and `playwright-cli` replace every value except usernames that `fill_secret` typed in that sandbox with `••••` in their output and in the snapshot files they write (the values are held only in the memory of the Claude session that typed them). `save_login` keeps values a site shows Claude (API keys, recovery codes, a 2FA setup key as field `totp`) the same way. The user sees, reveals (Show in the login's edit dialog), edits, revokes and deletes these logins like their own. At most 50 Claude-created logins per user.
- Third-party apps (Linear, Notion, Sentry, Figma, Jira and others) are tools of the `apps` MCP server, `mcp__apps__<app>_<tool>`. When one is missing, call `connect_app` with the app's name: the user signs in from a Connect card in the session and the tools appear in the same session. Users manage connections in Settings → Apps, and admins add custom apps there (`reference/accounts.md`).
- Credentials arrive on their own: Claude is signed in to the user's subscription, git and gh work through the user's GitHub App, and the user's environment variables from Settings are set. Never ask for these.
- To hand the user a file, run `share <file>` and give them the link it prints, bare on its own line. The dashboard shows it as a card with a preview and a Download button; in a browser it opens a page with a preview and a download button; from any terminal `curl -fLOJ <link>` saves it. No sign-in is needed, so anyone holding the link can download it for 7 days. Archive folders first (`tar czf name.tar.gz name`).
- Running sandboxes cannot be resized and there are no automatic snapshots. Work from the features that exist.
- When you need a fact that is not here, read ent's source (`reference/source.md`) instead of guessing, and never present a button, setting or command you have not seen in these files or the source.
