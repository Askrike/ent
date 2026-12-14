# Accounts, access and credentials

## Users

People sign in to the dashboard with GitHub. Whoever set the server up with its one-time setup link (or the account in `BAT_ADMIN_GITHUB`) is the **admin**. A new server is installed with one command, `deploy/install-server.sh` in the source; `docs/self-hosting.md` covers it. The admin adds users by GitHub username in Settings → Users and sets each user's quota of vCPUs, memory and disk. Users added but not yet signed in show as Invited.

Every sandbox, template, routine and session belongs to one user. Other users cannot see or open them: not the terminal, the screen, the sessions or the templates. Admins can see and manage everything, including Settings → Workers. There is no way to share a sandbox with another user; what can be shared is a session (read-only link), a port (preview link), a file (`share` download link), and code (GitHub).

Each user brings their own Claude subscription and GitHub access. A sandbox carries only its owner's credentials.

## GitHub

The ent server has one GitHub App, created by the admin and used for sign-in and repository access. Each user installs it on their account and on any organizations, and chooses which repositories it may use (Settings → GitHub: Install, Manage repositories, Add organization, Refresh). Organizations may need an owner to approve the installation, and SSO or IP allow lists can block it. If the app is private to the admin's account, only the admin's accounts can install it; the admin can make it public.

In the sandbox:

- `git` fetches and pushes over HTTPS with installation tokens from the app that expire after an hour, cover only the repository owner's installation, and refresh themselves through `bat-agent git-credential`. SSH-style URLs are rewritten to HTTPS.
- `gh` acts as the user with the app's user access token (`gh auth status`), so it reaches what the user can reach where the app is installed.
- A repository the app is not installed on looks like "Repository not found" to git, because GitHub hides private repositories it will not show.
- Commits are authored with Settings → Git identity, or the GitHub login and noreply email by default.
- Instead of the app, a user can give ent a personal access token with `ent config github --token`, which then supplies the credentials.

## Claude subscriptions

Users sign in with Claude in Settings → Claude Code (or `ent config claude`). They can connect several accounts; one is in use at a time for all their sandboxes, chosen with **Use**. The page shows each account's usage and marks accounts "Running low" or "Limit reached". Switching updates every running sandbox within seconds. A usage limit stops Claude replying until it resets or another account is chosen; nothing in the sandbox is lost.

Settings → Session model sets the default model for new sessions; a session can be started with another model or switched while running.

There is no API key involved and no per-message charge from ent.

## Environment variables

Settings → Environment (or `ent env`) holds name and value pairs that reach every sandbox of the user, in `/etc/bat/env` and every login shell, updated in running sandboxes within seconds. This is where API keys and other secrets for apps belong, so they never pass through a chat. Open a new shell or restart a program to see a change.

## Apps

ent connects third-party apps (Linear, Notion, Sentry, Figma, Jira, Supabase, Neon, Stripe and more) through their remote MCP servers. The control plane holds each user's sign-in, encrypted, refreshes its tokens and calls the app for the sandbox, so no app token ever reaches a sandbox. Each user connects their own accounts; a connection serves every sandbox of that user.

- In a session the tools come from the `apps` MCP server, named `mcp__apps__<app>_<tool>` (the app ID without dashes, such as `mcp__apps__linear_create_issue`). The list follows the user's connections live, without a restart.
- `connect_app` (from the same server) takes an app's name, website or alias ("jira", "notion.so") and shows a Connect card in the session in the dashboard; the user signs in on the app's own page and the tool returns once the app is connected, or after 10 minutes with the card left waiting. If the app is already connected, turned off, unknown or needs an admin first, it says so straight away.
- Settings → Apps (`$BAT_URL/settings/apps`) lists the catalogue: Connect, a key form for apps that sign in with an API key, Disconnect, and Sign in again when an app's sign-in expired.
- Admins see For admins at the bottom: a switch per app (an app turned off is hidden from members and refused), a gear for an OAuth client ID and secret (HubSpot, Asana and Box need one, since they do not let ent register itself; the redirect URL is `$BAT_URL/api/v1/apps/callback`) or a shared key, and Add a custom app for any remote MCP server with sign-in OAuth, API key (per user, or one shared key for everyone) or none. MCP URLs must be `https://`.
- Admins who run the server can also drop JSON files into the `apps/` folder of the server's data directory, or the folder named by `$ENT_APPS_DIR`. Each `*.json` file holds one app or an array of apps, such as `{"id":"atlassian","name":"Atlassian","mcpUrl":"https://mcp.atlassian.com/v2/mcp","aliases":["jira"],"auth":{"kind":"oauth","clientId":"$ATLASSIAN_CLIENT_ID","clientSecret":"$ATLASSIAN_CLIENT_SECRET"}}`; `clientId`, `clientSecret` and `key` may name environment variables of the server with `$NAME`. Files are read on every request, an app in a file replaces a built-in app with the same ID, and problems in a file show under For admins.

## API tokens

Settings → API tokens creates tokens for the `ent` CLI and scripts.

## Cost

ent has no billing. The servers are the user's or their organization's own, so a running sandbox costs a share of that server's capacity and a stopped one costs only disk. Claude usage counts against the connected Claude plan.
