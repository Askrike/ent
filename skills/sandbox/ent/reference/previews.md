# Previews: reaching ports from outside

Any TCP port in the sandbox can be published at

    https://$ENT_SANDBOX_ID-<port>.$ENT_PREVIEW_DOMAIN

with HTTPS and WebSockets handled by the control plane. Nothing is reachable until it is shared.

## Sharing a port

- In the sandbox: `expose <port>` (private) or `expose <port> --public`. It prints the URL. Running it again for the same port switches private and public and prints a fresh link.
- The Ports tab ($ENT_URL/sandboxes/$ENT_SANDBOX_NAME?tab=ports) does the same, lists listening ports, and is the only place to stop sharing besides `ent unhost` on the CLI.
- From the user's computer: `ent host <sandbox> <port> [--public]`, or `ent forward <sandbox> <port>` to reach it on their own `localhost` without publishing anything.
- A `http://localhost:<port>/path` link in a session transcript opens that port and path through a private preview when the user clicks it in the dashboard.
- Chrome inside the sandbox reaches `http://localhost:<port>` directly.

Shares are stored by the control plane, so they survive restarts; the URL answers whenever something listens on the port.

## Private and public

- **Private** (default): the URL carries a signed `?_ent=…` token valid for 7 days. The first visit turns it into a cookie for that host, and the token is removed from the address bar. Anyone holding the full link can open it until it expires. The dashboard's Open button always makes a fresh one.
- **Public**: the plain URL works for anyone, with no token or sign-in. Needed for webhooks from outside services and for anything that cannot keep a cookie.

A port is either private or public, never both, so give the user one link. Making a port public makes its plain URL work for everyone; earlier private links for it still open it while it stays public. Switching it back to private, or stopping sharing, changes its secret, so every earlier private link stops working.

## The proxy

The control plane proxies to the sandbox agent, which connects to `127.0.0.1:<port>` (then `::1`). So the server may listen on localhost only. The proxy keeps the browser's `Host` header (`<id>-<port>.$ENT_PREVIEW_DOMAIN`), sets `X-Forwarded-*`, presents same-origin WebSocket and GET requests as coming from `http://localhost:<port>`, and keeps cookies on that one host.

Error pages it shows:

| Page | Meaning |
|---|---|
| Nothing is listening (502) | shared, but no server on that port right now; the page opens the app by itself once it answers |
| Port not shared (404) | never shared or sharing was stopped |
| Private preview (401) | private port opened without a valid token or cookie |
| Link expired (403) | the 7-day token ran out, or the port was switched to private or unshared after the link was made |
| Blocked request (403) | another site tried to use a private preview |

## Host checks in dev servers

Servers that validate `Host` must accept `.$ENT_PREVIEW_DOMAIN`. Vite and Rails already do through the environment (`sandbox.md`). Others need their own setting: webpack-dev-server `allowedHosts`, Next.js `allowedDevOrigins`, Django `ALLOWED_HOSTS` and `CSRF_TRUSTED_ORIGINS`, Angular `--allowed-hosts`, and so on. Apps that build absolute URLs (OAuth callbacks, emails, CORS) need the preview URL as their base URL.

## Not a hosting service

A preview is only up while the sandbox runs and the server listens. There are no custom domains. For something that must stay online independently, deploy it elsewhere.
