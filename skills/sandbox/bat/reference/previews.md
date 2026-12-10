# Previews: reaching ports from outside

Any TCP port in the sandbox can be published at

    https://$BAT_SANDBOX_ID-<port>.$BAT_PREVIEW_DOMAIN

with HTTPS and WebSockets handled by the control plane. Nothing is reachable until it is shared.

## Sharing a port

- In the sandbox: `expose <port>` (private) or `expose <port> --public`. It prints the URL. Running it again for the same port switches private and public and prints a fresh link.
- The Ports tab ($BAT_URL/sandboxes/$BAT_SANDBOX_NAME?tab=ports) does the same, lists listening ports, and is the only place to stop sharing besides `bat unhost` on the CLI.
- From the user's computer: `bat host <sandbox> <port> [--public]`, or `bat forward <sandbox> <port>` to reach it on their own `localhost` without publishing anything.
- A `http://localhost:<port>/path` link in a session transcript opens that port and path through a private preview when the user clicks it in the dashboard.
- Chrome inside the sandbox reaches `http://localhost:<port>` directly.

Shares are stored by the control plane, so they survive restarts; the URL answers whenever something listens on the port.

## Private and public

- **Private** (default): the URL carries a signed `?_bat=…` token valid for 7 days. The first visit turns it into a cookie for that host, and the token is removed from the address bar. Anyone holding the full link can open it until it expires. The dashboard's Open button always makes a fresh one.
- **Public**: the plain URL works for anyone, with no token or sign-in. Needed for webhooks from outside services and for anything that cannot keep a cookie.

Switching a port between private and public changes its secret, so earlier private links for it stop working. Stopping sharing does too.

## The proxy

The control plane proxies to the sandbox agent, which connects to `127.0.0.1:<port>` (then `::1`). So the server may listen on localhost only. The proxy keeps the browser's `Host` header (`<id>-<port>.$BAT_PREVIEW_DOMAIN`), sets `X-Forwarded-*`, presents same-origin WebSocket and GET requests as coming from `http://localhost:<port>`, and keeps cookies on that one host.

Error pages it shows:

| Page | Meaning |
|---|---|
| Nothing is listening (502) | shared, but no server on that port right now |
| Port not shared (404) | never shared or sharing was stopped |
| Private preview (401) | private port opened without a valid token or cookie |
| Link expired (403) | the 7-day token ran out |
| Blocked request (403) | another site tried to use a private preview |

## Host checks in dev servers

Servers that validate `Host` must accept `.$BAT_PREVIEW_DOMAIN`. Vite and Rails already do through the environment (`sandbox.md`). Others need their own setting: webpack-dev-server `allowedHosts`, Next.js `allowedDevOrigins`, Django `ALLOWED_HOSTS` and `CSRF_TRUSTED_ORIGINS`, Angular `--allowed-hosts`, and so on. Apps that build absolute URLs (OAuth callbacks, emails, CORS) need the preview URL as their base URL.

## Not a hosting service

A preview is only up while the sandbox runs and the server listens. There are no custom domains. For something that must stay online independently, deploy it elsewhere.
