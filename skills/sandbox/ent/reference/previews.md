# Previews: reaching ports from outside

Any TCP port in the sandbox can be published at

    https://$ENT_SANDBOX_ID-<port>.$ENT_PREVIEW_DOMAIN

with HTTPS and WebSockets handled by the control plane. Nothing is reachable until it is shared.

## Sharing a port

- In the sandbox: `expose <port>` (private) or `expose <port> --public`. It prints the URL. Running it again for the same port switches private and public and prints a fresh link.
- `expose <port> --stop` stops sharing the port: every link and TCP address to it stops working at once, and the server keeps running. Do it when the user asks to stop sharing, instead of sending them to the dashboard.
- The Ports tab ($ENT_URL/sandboxes/$ENT_SANDBOX_NAME?tab=ports) does the same, lists listening ports, and can stop sharing too, as can `ent unhost` on the user's computer.
- From the user's computer: `ent host <sandbox> <port> [--public]`, or `ent forward <sandbox> <port>` to reach it on their own `localhost` without publishing anything.
- A `http://localhost:<port>/path` link in a session transcript opens that port and path through a private preview when the user clicks it in the dashboard.
- Chrome inside the sandbox reaches `http://localhost:<port>` directly.

Shares are stored by the control plane, so they survive restarts; the URL answers whenever something listens on the port.

## Raw TCP: game servers, databases, anything not HTTP

Previews only carry HTTP and WebSockets. For a Minecraft server, a database or any other TCP service, run `expose <port> --tcp` (or `ent host <sandbox> <port> --tcp`, or the TCP address switch in the Ports tab). It prints a public `host:port` address that the control plane forwards to the port, with no tunnel or IP of the sandbox's own. The server picks the same port number when it is free, so a Minecraft server on 25565 often gets `<host>:25565` and players type just the host. Running it again keeps the address; stopping sharing frees it and closes open connections.

- It only works when the ent admin opened public TCP ports with `--tcp-ports`; otherwise `expose --tcp` says so.
- A TCP address is always public: raw TCP carries no token, so anyone who has the address can connect. Protect the service itself (a Minecraft whitelist and `online-mode`, a database password) before sharing it.
- One person has at most 5 TCP addresses, and the pool is shared by everyone on the server.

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
