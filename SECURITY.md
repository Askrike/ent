# Security

## Reporting a vulnerability

Report vulnerabilities privately through GitHub: open [a security advisory](https://github.com/Askrike/ent/security/advisories/new) on this repository. Do not open a public issue. Include the version (`ent version` or Settings), what an attacker needs, and the steps to reproduce. We aim to answer within a few days and to ship a fix before anything is disclosed.

## Threat model

| Party | Trust |
| --- | --- |
| Control plane | Fully trusted by workers and users. It holds everyone's GitHub and Claude credentials and can run code in every sandbox. |
| Worker | Trusts the control plane, but still validates everything it receives, because a bug in the control plane must not become root on the host. Runs as root. |
| Admin | Trusted. Sees and controls every sandbox, user, worker and setting. |
| Member | Trusted with their own sandboxes only. Members are isolated from each other. |
| Sandbox | Hostile. Any code may run in it, including code an agent was tricked into running. |
| Preview | Hostile. A preview is a web page served by a sandbox, under a host name ent controls. |
| Everyone else | Hostile. They can reach the dashboard, the API, previews, webhooks and installers. |

## Invariants

Changes must keep all of these. Most have a test that fails when they break.

1. Every route has an auth guard (`s.auth`, `s.sandboxAuth`, `s.adminAuth`, `s.meta`, or `s.setupOrAdmin`) or is listed with a reason in `publicRoutes` in `internal/server/route_inventory_test.go`. Guarded routes answer 401 or 403 without credentials.
2. Public routes that take a body are listed in `publicBodyLimits` with a size limit, and get a read deadline. There is no global write timeout, because streams are long-lived.
3. The dashboard and API can never be framed: every response carries `X-Frame-Options: DENY` and `frame-ancestors 'none'`, plus `nosniff`.
4. No API or session token travels in a URL query string. Links that must work without signing in (preview links, file links, session shares, webhooks, login links) carry their own narrow, revocable or expiring secret, never a user's token. Preview links trade their token for a host-only cookie and redirect it out of the URL.
5. Tokens, join tokens and webhook secrets are stored hashed.
6. A sandbox token reaches only its own sandbox and the sandboxes forked from it, unless the owner made it an admin sandbox. Turning off sandbox access revokes the tokens. A limited API token reaches only the sandboxes it was given and the ones it created (and their descendants), never an admin sandbox, and is refused on every route that is not a sandbox route, exactly like a sandbox token. A read-only API token authenticates only on the routes in `readOnlyRoutes` (`internal/server/token_scopes.go`), each a registered `GET` that reveals no secret and takes no input, plus `/mcp`, whose tools call the API with the same token. Neither kind carries admin rights, and neither can make a token or a dashboard sign-in link.
7. A member never sees another member's sandboxes, sessions, logins, environment or routines, except sandboxes the owner shared with them. Only admins see everything. Each sandbox route declares with `s.sharedWith` the least role (view or use) that reaches it; every other route stays with the owner and admins, and `memberRoutes` in `internal/server/sandbox_sharing_test.go` lists them so a test fails when a route is opened to shared people without a decision. Sandbox tokens and suspended owners' sandboxes never grant shared access, viewers' desktop input is dropped by the server, and revoking ends open streams at once.
8. The admin pinned with `ENT_ADMIN_GITHUB` is bound once; renaming on GitHub never hands the admin role to whoever takes the old name.
9. The worker validates every sandbox ID and name from the control plane (`internal/worker/ids.go`) before using it in a path or command, so an ID can never leave `vms/`. Imported disks never keep a backing or data file they name themselves: a standalone disk with either is refused, and a layered disk is pointed, without reading its old backing path, at the base image that arrived with it or an identical one the worker already has.
10. Sandboxes reach the internet and nothing else: no private, CGNAT, loopback, link-local or multicast addresses, no forwarded IPv6, no other sandboxes, and of the worker only its metadata port, which forwards clean `/v1/` paths only. Each tap is bound to its IP and MAC. TCP ports listed in `--sandbox-block-ports` are dropped for every destination, allowed networks included; the control plane sends the list to each worker when it connects, the worker checks it (ports 1-65535, at most 64) and updates its firewall set in place, and it keeps the last list on disk so the block holds from the moment the worker restarts.
11. Previews cannot reach past their own host: ent drops `Domain` and reserved cookies, and `Clear-Site-Data`, `Alt-Svc` and similar headers, from their responses, and strips ent's own cookies from requests to them.
12. A private preview only answers its owner's signed cookie, and refuses requests started by other sites or sandboxes, except top-level navigations. Another preview cannot fetch it, post to it, open a WebSocket to it or frame it.
13. Certificates are only requested for shared ports, a sandbox shares at most 20 ports and a person 60, and ent asks for at most 20 new preview certificates an hour and 45 a week.
14. The control plane runs as an unprivileged user in its container. The dashboard listens on loopback only.
15. Secrets in the database (GitHub App key, Claude and GitHub tokens, saved logins, environment variables, preview port secrets, webhook signing secrets) are encrypted with AES-256-GCM. A setting whose name looks secret cannot be stored until it is classified in `internal/store/setting_classes.go`, and a test fails on any unclassified setting key in the server.
16. Each cloud-hypervisor runs as its own unprivileged user in its own systemd unit, with memory and task limits, Landlock where the kernel has it, and seccomp. The worker unit is hardened and rewrites itself when an upgrade changes it; on NixOS the flake module installs the same unit, generated by `ent worker write-units` from the binary it runs, and the worker leaves a symlinked unit alone. The host never mounts a filesystem a guest built.
17. Sandboxes never get all of a worker's memory or disk: the worker keeps max(2 GB, 15%) of memory and 5 GB of disk for the host, and placement counts the disk that running sandboxes' thin disks can still grow into, overcommitted at most twice over.
18. Worker downloads are checked: Cloud Hypervisor and its firmware against pinned SHA-256 sums, the Ubuntu image against Ubuntu's signed `SHA256SUMS`. Workers refuse plain `http://` control planes except on the same machine. The CLI never updates itself in the background on a worker or as root, and release builds only install updates signed for a version no older than their own.
19. Control plane and worker code never runs a shell, never turns off TLS or Origin checks, never reads credentials from query strings, never creates an `http.Server` without timeouts, never sets a cookie that is not HttpOnly and Secure, and never imports `math/rand`. `internal/archtest` enforces this; its allowlists need a reason for each entry.
20. Everything the control plane sends a worker passes through `requestDecoders` in `internal/worker/requests.go`, which validates IDs before any handler runs; a test sends hostile IDs through every decoder and fails if the server sends a request the worker has no decoder for. A network namespace test (`TestFirewallNetns…`) sends real packets through the firewall in CI.

21. A suspended person authenticates nowhere: dashboard sessions, API and sandbox tokens, CLI device sign-in, webhooks, routine runs, Slack requests, session share links and their sandboxes' metadata service refuse them, and starting any of their sandboxes is refused before any extension is asked. Suspending revokes their sessions and tokens for good.
22. Every route an admin uses to change something is written to the audit log with who, what and when (`auditedAdminRoutes` in `internal/server/audit.go`; a test fails on an admin route that is missing), and so is an admin acting on someone else's sandbox. Host-measured traffic and CPU of sandboxes reach admins only, never a member's view of a worker.
23. Extensions added with `entmain.Main` reach requests only under `/x/<name>/`, and `extensionGuard` applies the auth each route declares before the extension runs; a route that verifies itself gets a capped body. A start check that errors or does not answer refuses the start. Links that extensions hand the dashboard are kept only when they are same-site paths or `http(s)` URLs. Extension pages are data, never HTML: ent drops unknown tones, field kinds and malformed IDs, keeps row links and opened links only when they are same-site paths or `https` URLs, caps what a button sends, and serves admin pages and their actions only to admins, auditing every such action. Users an extension creates for outside identities (`EnsureExternalUser`) have no GitHub identity, password or admin rights, so they cannot sign in to the dashboard, and the tools `RegisterTools` gives an extension act through an expiring API token of that one user, with exactly that user's rights.
24. MCP clients sign in to `/mcp` with OAuth 2.1 only through a signed-in user's explicit consent on ent's own page: authorization codes are single-use, expire in two minutes and need S256 PKCE; redirect URIs must be registered, `https`, or `http` on a loopback address (any port), and an unregistered one gets an error page, never a redirect. The consent form is accepted only from the dashboard origin with a signature bound to the session and the request. Tokens issued this way are ordinary hashed API tokens that expire within the hour and never carry admin rights; refresh tokens are hashed, rotate on every use, and a rotated one presented again after two minutes revokes the connection. Removing the token in Settings, signing out everywhere, suspension and deleting the user all end the connection.
25. A clean sandbox gets none of its owner's credentials: its configuration carries no Claude sign-in, Settings environment values, GitHub credentials or git identity, apps server or sandbox token, and the metadata service refuses it every route not listed in `cleanMetaRoutes` (`internal/server/meta.go`), so a new credential route is closed to it by default; a test sends a clean sandbox through every metadata route. Forks, templates and sandboxes made from its templates stay clean, a clean sandbox is never made from a template that is not, and it can never become an admin sandbox or be granted saved logins.

## Hardening checklist for self-hosters

- Serve previews from a separate registrable domain (`--preview-domain example-preview.net`), so a preview never shares a site, and its cookies, with the dashboard.
- Pin the admin with `ENT_ADMIN_GITHUB` (or `--admin` for `install-server.sh`).
- At home, put ent behind Cloudflare Tunnel and publish no ports; bind the control plane to `127.0.0.1`. Docker's published ports bypass host firewalls such as ufw.
- Keep the data directory on an encrypted disk, and back it up only to encrypted storage. It holds everyone's credentials.
- Do not use admin sandboxes for untrusted work: their token has full access to your account.
- Use `ENT_SANDBOX_ALLOW_NETS` only for hosts sandboxes really need on your network.
- If other people use your instance, block outgoing mail with `--sandbox-block-ports 25,465,587` (`ENT_SANDBOX_BLOCK_PORTS`), so sandboxes cannot send spam from your workers' addresses.
- Run plain HTTP only on localhost. Over a network, sign-in cookies and tokens would travel unencrypted.
- On a server open to sign-ups, set `--default-quota` and `--sandbox-block-ports 25,465,587`, and watch Admin → Overview for flagged sandboxes (see "Operating a public server" in `docs/self-hosting.md`).
- Update regularly: run `install-server.sh` again, and the worker install command on other workers.
