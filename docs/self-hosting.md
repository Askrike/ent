# Self-hosting ent

This guide covers what the install script does, running the control plane without it, preparing workers, and fixing common problems.

## The install script

```sh
curl -fsSL https://raw.githubusercontent.com/Askrike/ent/main/deploy/install-server.sh | sudo sh -s -- ent.example.com
```

1. Checks that `ent.example.com` and `*.ent.example.com` resolve, and that ports 80 and 443 are free.
2. Installs Docker if it is missing, pulls `ghcr.io/askrike/ent:latest` (or builds it from source when there is no image to pull), and writes `docker-compose.yml` and `.env` to `/opt/ent`.
3. Starts the control plane and waits until `https://ent.example.com` answers with a Let's Encrypt certificate. If it does not, it tells you whether DNS, the firewall or the server is at fault.
4. If the machine has `/dev/kvm`, asks whether it should run sandboxes too, and installs the worker on it.
5. Prints the one-time setup link and the command that installs the CLI.

Options: `--admin <github-user>` pins the admin, `--email` sets the Let's Encrypt contact, `--worker` or `--no-worker` answers the worker question ahead of time, `--dir` keeps the files somewhere other than `/opt/ent`, and `--secret-key <path>` keeps the key that encrypts secrets in the database in that host file, outside the data volume (see [Secrets at rest](#secrets-at-rest)). `http://localhost:8080` instead of a domain runs it without HTTPS, to look around, and publishes the port on `127.0.0.1` only, so nothing else on your network can reach it. Run the same command again to update the server and the worker on the machine.

## The setup link

Until someone creates the GitHub App, the server prints a one-time link when it starts:

```text
  ent is not set up yet. Open this link to set it up:

    https://ent.example.com/setup?token=3845c14d…
```

Only that link can create the GitHub App, and whoever finishes it is signed in as the admin. Print it again with `docker compose exec ent ent server setup-link` next to your `docker-compose.yml`, or `sudo ent server setup-link --data /var/lib/ent-server --url https://ent.example.com` without Docker. It stops working once the server is set up.

## Control plane on a plain Linux server

You need Node 24, which runs the dashboard. The Go binary does everything else.

```sh
sudo mkdir -p /opt/ent && cd /opt/ent
sudo git clone https://github.com/Askrike/ent src && cd src
sudo make dist
(cd web && sudo pnpm install --frozen-lockfile)
sudo install -m 0755 dist/ent-linux-amd64 /usr/local/bin/ent
```

`/etc/systemd/system/ent-server.service`:

```ini
[Unit]
Description=ent control plane
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=/usr/local/bin/ent server \
  --url https://ent.example.com \
  --addr :443 --tls \
  --data /var/lib/ent-server \
  --dist-dir /opt/ent/src/dist \
  --web-dir /opt/ent/src/web
Restart=always

[Install]
WantedBy=multi-user.target
```

```sh
sudo systemctl daemon-reload && sudo systemctl enable --now ent-server
```

DNS needs two records pointing at the server: `ent.example.com` and `*.ent.example.com`. Open ports 80 (ACME challenges and redirects) and 443. Then get the setup link with `sudo ent server setup-link --data /var/lib/ent-server --url https://ent.example.com`, or from `journalctl -u ent-server`.

### Updating a plain Linux server

`ent server update` downloads the newest signed build from the releases of `Askrike/ent`, checks the signature of its manifest and the checksum of every file, installs it into `/opt/ent` (with `dist/` and `web/`), restarts `ent-server`, and puts the previous build back if the server does not come up again. It refuses a build older than the one running unless you pass `--force`. Point `--dist-dir` and `--web-dir` of the unit above at `/opt/ent/dist` and `/opt/ent/web` to use it.

```sh
sudo ent server update --check                        # is there a newer release?
sudo ent server update                                # install the newest tagged release
sudo ent server update --channel edge                 # follow every build of main instead
sudo ent server update --channel edge --install-timer 5m --health-url https://ent.example.com/healthz
sudo ent server update --remove-timer
```

`--install-timer` adds a systemd timer that runs the same update at that interval, so the server keeps itself current. Each build is checked against the release public key built into the running binary; pass `--public-key` (or set `ENT_UPDATE_PUBLIC_KEY`) for a build without one or for a channel signed with another key. `--from <url>` reads the build from a mirror instead of GitHub. Builds are made with `make dist sign manifest` (see [Signed releases](#signed-releases)). Workers follow the server by themselves, see [Updating](#updating).

Every server also tells its admins when a newer build is out, however it was installed. Two minutes after it starts and every six hours, it reads the signed manifest of its channel: the channel, mirror and key of the update timer when there is one, otherwise `--update-channel` (`ENT_UPDATE_CHANNEL`: `stable` by default, `edge`, or `off`), `--update-from` (`ENT_UPDATE_FROM`) and the key built in or in `ENT_UPDATE_PUBLIC_KEY`. When that build is newer than the running one, Admin shows it with the way to update this server: **Install now** when the update timer is installed, the `install-server.sh` command again for a Docker install, and `ent server update` otherwise. Each admin with notifications turned on gets one push notification per new build. Builds without a release key, and `dev` builds, do not check.

### Behind a reverse proxy

Run `ent server --url https://ent.example.com --addr :8080` without `--tls` and proxy both `ent.example.com` and `*.ent.example.com` to it with WebSockets enabled. [`deploy/docker/docker-compose.caddy.yml`](../deploy/docker/docker-compose.caddy.yml) does this with Caddy and on-demand TLS: Caddy asks `/api/v1/tls/ask` before it gets a certificate, so it only gets them for real sandboxes. Cloudflare's free certificates cover one level of subdomain, so `*.ent.example.com` needs Advanced Certificate Manager or DNS only (grey cloud) records.

ent rate-limits sign-in, device login, one-time links and worker registration per client address. It believes `X-Forwarded-For` only from loopback, so when the proxy reaches ent over a network, pass its address with `--trusted-proxy 10.0.0.5` or `ENT_TRUSTED_PROXIES=10.0.0.0/8` (the Caddy compose file trusts the private Docker ranges). Without it, every visitor counts as the proxy.

The control plane and a worker can share one machine. Run the server as above, then add the same machine as a worker.

### Backups

Everything is in `--data`, unless the data lives in [Postgres](#postgres). Back up `ent.sqlite` with `sqlite3 ent.sqlite ".backup backup.sqlite"`. The credentials in it are encrypted with the secret key described below, and API and session tokens are stored only as hashes, so a backup on its own does not give away anyone's tokens. Back the key up too, but somewhere else: a backup restored without its key starts with an error, and the GitHub App, Claude logins, GitHub tokens, saved logins and environment variables in it cannot be recovered. Keep backups private all the same, since they hold sandbox names, users and session history.

### Postgres

By default ent keeps its data in SQLite (`ent.sqlite` in `--data`), which needs nothing else and is plenty for one control plane. To keep it in Postgres instead, such as Supabase, Cloud SQL or Neon, give ent an empty database:

- **Admin → Database** in the dashboard: choose Postgres, paste the connection string and press **Test migration**. ent copies every table into the new database, compares every row with the current database value by value, reports how long a query to it takes, and then undoes the copy, so nothing changes. When the test passes, **Migrate database** does the same and then switches to the new database while running; requests wait for the few seconds this takes. If any check fails, the server keeps its current database. The old database is never deleted: the old `ent.sqlite` stays in place as a backup, and a Postgres database you move away from keeps its data. The same card moves ent from one Postgres database to another (paste the new connection string) or back to SQLite. The API is `POST /api/v1/admin/database/check` for the test and `PUT /api/v1/admin/database` to migrate, both with `{"engine":"postgres","url":"postgresql://…"}` or `{"engine":"sqlite"}`.
- Or set `ENT_DATABASE_URL=postgresql://user:password@host:5432/dbname` before the server starts. It wins over the Admin setting, which then only shows it.

The connection string chosen in Admin is saved in `database.json` in `--data` (mode 0600), next to the secret key, never in the database itself. The secret key stays in `--data` (or `ENT_SECRET_KEY_FILE`): the database holds secrets only encrypted, so keep backing the key up. Keep the database close to the control plane: ent runs many small queries per request, so a database in another region makes the dashboard slower. With Supabase from a machine without IPv6, use the session pooler's connection string. Back up a Postgres database with the provider's backups or `pg_dump`.

### Secrets at rest

The GitHub App's private key and client secret, every user's Claude and GitHub tokens, saved site logins, the push and signing keys, and every value under Settings → Environment are stored encrypted with AES-256-GCM. The server reads the key from:

1. `ENT_SECRET_KEY_FILE` (or `--secret-key-file`), when set. The file holds 32 random bytes, as raw bytes, 64 hex characters or base64. Create one with `openssl rand -hex 32 > ent-secret.key`.
2. Otherwise `secrets.key` in `--data`, which the server creates (mode 0600) on first start. Servers that had saved logins already have one: it was called `logins.key` and is renamed in place.

A key in the data directory protects backups and copies of `ent.sqlite`, but not someone who gets the whole data directory or volume, because the key sits next to the database. A key outside it, such as a Docker secret or a systemd credential, also protects a stolen data volume or disk snapshot.

On start the server encrypts any secrets still stored as plaintext, in one transaction, and leaves them alone after that. It refuses to start, and says why, when the database holds encrypted secrets but their key is missing or different: it never makes a new key while encrypted secrets exist. Restore the key, or point `ENT_SECRET_KEY_FILE` at it, and start again.

To move the key out of the data directory, either copy `secrets.key` to the new place and point `ENT_SECRET_KEY_FILE` at it, or point it at a new key: the server then re-encrypts everything with the new key, using the old `secrets.key` to read it. Once the server has started, delete `secrets.key` from the data directory (it logs a warning until you do).

With Docker Compose, the install script does this for you with `--secret-key /root/ent-secret.key`: it creates the key on the host, mounts it as a Docker secret and remembers the choice for later updates. By hand, put [`deploy/docker/docker-compose.secret-key.yml`](../deploy/docker/docker-compose.secret-key.yml) next to your `docker-compose.yml` and start with both:

```sh
openssl rand -hex 32 > /root/ent-secret.key && chmod 600 /root/ent-secret.key
ENT_SECRET_KEY_HOST_FILE=/root/ent-secret.key docker compose -f docker-compose.yml -f docker-compose.secret-key.yml up -d
```

It mounts the key at `/run/secrets/ent_secret_key` and sets `ENT_SECRET_KEY_FILE` to that path. Put `ENT_SECRET_KEY_HOST_FILE` and `COMPOSE_FILE=docker-compose.yml:docker-compose.secret-key.yml` in `.env` so `docker compose exec ent ent server setup-link` and later updates use it too.

With systemd, keep the key in a root-only file and hand it to the service as a credential, which systemd exposes only to that service:

```sh
sudo install -d -m 0700 /etc/ent && sudo sh -c 'openssl rand -hex 32 > /etc/ent/secret.key' && sudo chmod 600 /etc/ent/secret.key
```

```ini
[Service]
LoadCredential=ent-secret-key:/etc/ent/secret.key
ExecStart=/usr/local/bin/ent server \
  --secret-key-file ${CREDENTIALS_DIRECTORY}/ent-secret-key \
  ...
```

`ent server setup-link` and `ent server join-command` open the database too, so pass them the same `--secret-key-file` (`sudo ent server setup-link --data /var/lib/ent-server --secret-key-file /etc/ent/secret.key --url https://ent.example.com`).

### Idle sandboxes and stopped ones

By default a sandbox runs until someone stops it and a stopped sandbox keeps its disk until someone deletes it. Two server options change that:

| Flag | Env | Default | Meaning |
|---|---|---|---|
| `--auto-stop-default 1h` | `ENT_AUTO_STOP_DEFAULT` | `0` (never) | idle time after which a sandbox stops, unless its owner or the sandbox says otherwise |
| `--default-size small` | `ENT_DEFAULT_SIZE` | `medium`, or the first of `--sizes` | size of a new sandbox when the request names none; the dashboard's New sandbox dialog starts on it |
| `--sizes small=2/4/51,medium=4/8/51,large=8/16/111` | `ENT_SIZES` | small 2 vCPU/4 GB/30 GB, medium 4/8/50, large 8/16/100 | the sizes this server offers, in order, as `name=vCPUs/memory GB/disk GB`; the dashboard, `GET /api/v1/sizes` and every create use them |
| `--custom-sizes=false` | `ENT_CUSTOM_SIZES` | `true` | whether people may pick their own vCPUs, memory and disk; when false only `--sizes` are offered, the dashboard hides Custom, and requests with `cpus`, `memoryMB` or `diskGB` are refused. Sandboxes that already have a custom size keep it when they start, fork or become a template |
| `--stopped-retention 336h` | `ENT_STOPPED_RETENTION` | `0` (forever) | a sandbox stopped this long is deleted, with a warning in the dashboard 3 days before |

Durations take Go's units plus days: `90m`, `1h`, `14d`, `1d12h`. Auto-stop must be between 5 minutes and 30 days.

**Auto-stop.** The server default applies to everyone. Each person can choose their own default in Settings → Auto-stop, and each sandbox can override both on its page, with `ent auto-stop <sandbox> 2h|never|default`, `ent new --auto-stop 4h`, the API (`autoStop` on `POST /api/v1/sandboxes` and `PATCH /api/v1/sandboxes/{id}`, `PUT /api/v1/integrations/auto-stop` for the personal default) or the MCP `create_sandbox` tool (`auto_stop`). The sandbox's own value wins, then the person's, then the server's. Forks keep the value of the sandbox they copy.

A sandbox is active while any of these is true, and was last active when the latest of them happened:

- a Claude session in it is working, has background tasks, or has a pending `ScheduleWakeup` or cron job; a message is waiting to be delivered to one of its sessions. A session that waits for an answer or a permission counts from when it started waiting, so nobody answering does not keep the sandbox up
- someone types in a terminal (dashboard or `ent ssh`) or uses the desktop viewer's keyboard or mouse. A terminal or viewer that is merely left open, such as a forgotten browser tab, does not count
- its exec, upload, session or port API was called, which covers the CLI, the MCP server's exec and file tools and the dashboard's session pages
- a preview of one of its ports got traffic
- a routine run is going on in it
- its CPU use was above 10% (the same 10-second samples as the dashboard's usage chart)

The control plane checks every running sandbox once every 5 minutes, in one loop that runs at most 8 checks at a time and shares its scan with the one that ends idle Claude sessions. When a sandbox has been idle for its auto-stop time it is shut down cleanly, exactly like Stop, and its page says "Stopped after 1 h idle". Starting it again works as usual. Activity is kept in memory, so after the control plane restarts every sandbox counts as active from that moment.

**Retention.** With `--stopped-retention`, a sandbox that has been stopped that long is deleted like a user delete, and the server log records each deletion (`deleting sandbox stopped longer than the retention`). Templates are never deleted. From 3 days before, the sandbox's page and the sandbox list show "Deleted on 28 Dec unless started", and `ent info` shows the date. Starting the sandbox resets the clock. When retention is first turned on, nothing is deleted for 3 days, so sandboxes that were already stopped for long still get their warning first.

### Users and the admin

Everyone signs in with GitHub through the server's GitHub App. On a fresh server the admin is whoever creates the GitHub App through the setup link: they are signed in straight after installing it. When the app belongs to your personal account, signing in with that account also claims the admin role. To pin the admin to one account anyway, set `ENT_ADMIN_GITHUB=<username>` (or `--admin-github`, or `--admin` on the install script). The admin adds other GitHub usernames on **Admin → Users** or with `ent users add <username> --cpus 8 --memory 16 --disk 200`, and changes quotas with `ent users quota`. A quota of 0 means no limit, and the admin has none.

If the admin loses access to their GitHub account, restart the server with `ENT_ADMIN_GITHUB` set to another username. The admin role moves to that account on its next sign-in.

### Open signup

By default only people the admin added can sign in (`--signup invite`). With `--signup open` (`ENT_SIGNUP=open`), anyone who signs in with GitHub gets a member account on their first sign-in, with the quota in `--default-quota` (`ENT_DEFAULT_QUOTA`), for example `cpus=4,memory=8,disk=100` (memory and disk in GB). Without a default quota, new members have no limit, so set one on any server that is open to the internet. The same default quota is what **Add user** (and `ent users add` without `--cpus`, `--memory` or `--disk`) gives people the admin adds; without one they start at 8 vCPU, 16 GB of memory and 200 GB of disk. The admin still sees everyone on **Admin → Users**, can change each quota, suspend people and remove them. With the Docker install, put both variables under `environment:` of the `ent` service.

Admins can also change this while the server runs, in the **Sign-up** card on **Admin** (`PUT /api/v1/admin/signup` with `{"mode":"open","limit":100}`). There you can set **Max accounts**: open sign-up then stops once the server has that many accounts, admins and people they added included, and new people are told the server isn't taking new accounts right now, without the number. Adding people yourself still works. Once saved, this setting wins over `--signup`; until then, the flag decides.

### Paid apps

When a connected app answers a tool call with a payment gate (structured content with `checkoutUrl`, `paywallReason`, or an agent-payment refusal such as `topup_required`, as SolvaPay-paywalled MCP servers send), ent does not hand Claude the link. It shows a **Pay** card in the session, a toast in the dashboard and a push notification, holds the tool call open for up to 8 minutes, and runs it again once the person presses I’ve paid. The payment itself happens on the app's checkout page in the person's own browser; ent never sees cards, balances or keys.

### Extensions

A Go program can run the ent server with extensions added, to plug in something ent does not ship, such as charging for compute. The plain `ent server` has none. Extensions implement interfaces from the public package `github.com/Askrike/ent/extend` and start the server with `entmain.Main(extensions...)` from `github.com/Askrike/ent/entmain`, which takes the same commands and flags as `ent`.

- **Start checks** (`StartChecker`) are asked before a sandbox is created, started (by a person, the CLI, the MCP server, a routine, a scheduled message or Slack), forked or created from a template, with the person, the sandbox's size and what they already run. Returning `*extend.Refusal` refuses the start with its message and an optional link: the API answers `403` with the code `start_refused` and `link`, the dashboard shows a toast with the link, and the CLI prints the link after the message. Any other error, or no answer within 10 seconds, also refuses the start, so a broken extension never lets sandboxes run unchecked. Suspended people are refused before any extension is asked. A sandbox that was already running when its worker reconnects is not checked again.
- **Routes** (`RouteProvider`) live under `/x/<extension name>/` and cannot shadow ent's own. Each declares its auth: `AuthUser` (a signed-in person; browsers without a session go to sign-in), `AuthAdmin`, or `AuthSelf`, where the extension verifies each request itself and ent caps the body at 64 KB.
- **Tools for outside identities**: the host an extension gets also implements `extend.ToolHost` (assert it with `host.(extend.ToolHost)`), whose `EnsureExternalUser` gives an identity from another system (a provider such as `solvapay` and its reference) an ent user of its own, the same one every time, created without GitHub, a password or admin rights, so it cannot sign in to the dashboard. `RegisterTools` adds ent's MCP tools, acting as a given user, to an MCP server the extension serves, typically from an `AuthSelf` route that verifies its callers. A paid MCP endpoint for AI agents is built this way.
- **Settings links** (`SettingsLinker`) appear as sections in a person's Settings, and **admin panels** (`AdminUserPaneler`) as cards of label and value rows on **Admin → Users → a person**, asked with a 5 second limit.
- **Pages** (`PageProvider`) add whole pages that ent draws in its own style, on the web, in the desktop app and on iPhone, so an extension never ships HTML of its own. `Pages()` lists them with an ID, a title and a place: `settings` (a tab of Settings at `/settings/x/<extension>/<page>`, for everyone), `admin` (a tab of the admin console at `/admin/x/<extension>/<page>`) `admin-user` (a card on **Admin → Users → a person**, with that person as the request's `Subject`) or `public` (a document anyone can read without signing in, at `/pages/<page>`, for terms, privacy and help; the sign-in page and the sidebar link to every public page, the page IDs must be unique across extensions, the viewer is empty for visitors, and fields and buttons are left out). A page whose first section has no title shows that section's note as a date line and its text as the lead, and four or more titled sections get a contents box. `Page` answers with sections, each with an optional title, note, tone (info, success, warning, error), Markdown text, stats, a table whose rows can link to a same-site path or `https` URL, choices (such as plans, each with points and a button), form fields (text, email, number), buttons and a footnote. A button calls `Act` with its own values and the section's field values; the result can show a message and open a link, such as a checkout page, in the person's browser. Returning `*extend.Refusal` from `Act` shows its message as the answer to the person. Pages are asked with an 8 second limit and actions with 20 seconds; admin pages and their actions are for admins only, and every admin action is written to the audit log as `extension.action`. The API is `GET /api/v1/pages/<extension>/<page>` and `POST …/actions/<action>`, under `/api/v1/admin/` for admin pages and `/api/v1/admin/users/<id>/` for a person's; `/api/v1/status` lists the pages a person may open under `pages` and, for everyone, the public ones under `publicPages`, which are read from `GET /api/v1/public/pages/<page>`.
- **Usage**: ent records running time as segments that open when a sandbox starts running and close when it stops, errors, is deleted or its worker disconnects; running segments are closed and reopened every 5 minutes, and IDs are given when a segment closes, so they only grow. An extension that implements `UsageReader` reads them with `Host.UsageSegments`, sees only segments made after it was first added, and keeps ent from deleting segments; without one, segments older than 60 days are deleted.

### Operating a public server

These options and pages help when strangers can sign up, for example with `--signup open`. None of them is specific to one hosting provider.

**The admin console.** Admins get **Admin** in the sidebar: an Overview with sign-ups per day for 30 days, people active in the last 7 and 30 days, sandboxes running now with the vCPUs and memory they hold against your connected workers, sandboxes started and created today, the people with the most running hours this week, and the flagged sandboxes below. **Users** searches by login or name and filters by status (active, invited, suspended), sign-up date and last seen, sorted by sign-up, last seen, running hours, sandboxes or login, 50 to a page. Each user has a page with their GitHub profile and account age, quota, sandboxes with their state, size, worker, last activity and traffic sent in the last day, running hours per day for 30 days, their last 50 sign-ins with time, IP address and browser (kept for at most 180 days), their flags, and any panels the server's extensions add. The same data is in the API under `/api/v1/admin/` and in the CLI: `ent admin users list --status suspended`, `ent admin users show <login>` (with their quota and the summary of what extensions add to their page, such as billing: plan, balance, whether they can run and why not), `ent admin users promote <login>` and `ent admin users demote <login>` (also **Make admin** and **Remove admin** on the user's page; the server's owner, the first or `ENT_ADMIN_GITHUB` admin, always stays an admin), `ent admin users suspend <login> --reason "…"`, `ent admin users unsuspend <login>` and `ent admin audit --since 7d`.

**Suspending someone** stops all of their sandboxes, signs them out everywhere, revokes their API tokens and every sandbox token, and refuses their dashboard sessions, the CLI's device sign-in, the MCP server, their routines, webhooks, scheduled messages, Slack requests, session share links and the metadata service of their sandboxes. Nothing is deleted, and extensions are never asked about a suspended person's starts, because ent refuses first. When they try to sign in they see the reason you gave. Unsuspending lets them sign in again; their old tokens stay revoked. **Deleting** a user, which asks you to type their login, deletes their sandboxes, routines, templates, tokens, saved logins, environment variables and other secrets, and unlinks their Slack accounts.

**Abuse signals.** Every worker reports, from the host, the bytes each running sandbox sent and received on its network interface and the CPU time of its VM, every 15 seconds. ent keeps hourly totals for 35 days and flags:

| Signal | Option | Env | Default |
|---|---|---|---|
| A sandbox sent more than this in 24 hours | `--abuse-egress-gb` | `ENT_ABUSE_EGRESS_GB` | `50` |
| A sandbox of an account younger than `--abuse-new-account-age` sent more than this in 24 hours | `--abuse-new-account-egress-gb` | `ENT_ABUSE_NEW_ACCOUNT_EGRESS_GB` | `5` |
| How long an account counts as new | `--abuse-new-account-age` | `ENT_ABUSE_NEW_ACCOUNT_AGE` | `168h` |
| A sandbox kept its vCPUs busier than this percentage… | `--abuse-cpu-percent` | `ENT_ABUSE_CPU_PERCENT` | `90` |
| …for this long without a break | `--abuse-cpu-for` | `ENT_ABUSE_CPU_FOR` | `2h` |
| One person created this many sandboxes within an hour | `--abuse-sandboxes-per-hour` | `ENT_ABUSE_SANDBOXES_PER_HOUR` | `10` |

Set any of them to 0 to turn that signal off. Flags show on the Overview and the user's page with Stop sandbox, Suspend user and Dismiss, and each new flag is sent as a push notification to every admin who turned on notifications (Settings → Notifications), opening Admin; a dismissed flag returns if the same thing still happens a day later. The admin's own sandboxes are never flagged, and flags older than 90 days are deleted. ent only flags; it never stops or suspends anyone by itself. Combine this with `--sandbox-block-ports 25,465,587` against mail spam and a `--default-quota` for open signup.

**Audit log.** Every change an admin makes is recorded with who, what, when and the details: adding, changing the quota of, suspending, unsuspending and deleting users, dismissing flags, starting, stopping, restarting, moving, deleting or running commands in someone else's sandbox, app, Slack and GitHub App settings, and worker changes and join tokens. **Admin → Audit log** filters by admin, target, action and time. Entries are kept for 2 years, at most 200,000.

### Upgrading a server that used a password

Servers set up before GitHub sign-in keep the admin password until the admin links GitHub, and all existing sandboxes, tokens and settings become the admin's.

1. Sign in with the password.
2. If the GitHub App was created before this change, open its settings on GitHub (Settings shows the link) and add the callback URL that Settings shows, `https://<your-server>/auth/github/callback`, under **Callback URL**. Without a GitHub App, create one from Settings first.
3. Click **Link GitHub** in Settings. From then on, sign-in is GitHub only and the password is deleted.

## Workers

Requirements:

- Linux with systemd and `/dev/kvm`. Bare metal works out of the box. VMs need nested virtualization: on GCP use `enable_nested_virtualization`, on Proxmox use CPU type `host`.
- About 25 GB free in `/var/lib/ent` for the base image, plus each sandbox's disk. Sandbox disks are qcow2 overlays on the shared base image, so a new 50 GB sandbox takes a few MB until it writes data. Placement still counts most of the 50 GB, because the sandbox can fill it later.
- Outbound HTTPS to the control plane, GitHub, Ubuntu mirrors and the package registries. No inbound ports are needed.

### Groups and placement

Every worker belongs to a group, `default` unless you say otherwise. A new sandbox goes to the worker in its group with the most free memory that also has vCPUs to spare (up to 4 vCPUs per CPU thread) and room for its disk (see [Memory and disk kept for the host](#memory-and-disk-kept-for-the-host)). `ent new` uses the default group unless you pass `--group`, and `--worker` picks one worker in any group. Use groups to keep different kinds of servers apart, for example `gpu` boxes or a region: a sandbox only lands in another group when you ask for it.

Put a worker in a group when it joins (`--group gpu` on the install command, or the Group field in **Add worker**), or later with `ent worker group <worker> <group>` or the pencil next to Group on the worker's page.

### Memory and disk kept for the host

Each worker keeps part of its server for the operating system, the worker itself and anything else running there, such as the control plane on a home server. Sandboxes never get that part:

- Memory: 15% of the server's memory, and at least 2 GB. A 32 GB server keeps 4.8 GB and has 27.2 GB for sandboxes. Free memory is total memory minus that share minus the memory of every running sandbox.
- Disk: 5 GB, never given to sandboxes. A sandbox's disk starts small and can grow to its full size. A new disk fits when it is no larger than the free disk above the reserve, and when what the running sandboxes may still write (each disk's size minus what it uses now), plus the new disk, is at most twice that free disk. Sandboxes rarely fill their disks, so this overcommit lets a worker hold more sandboxes, as with vCPUs. Stopped sandboxes are not counted, because they cannot write. Templates count only what they use, because they never grow. Starting a stopped sandbox needs only the 5 GB reserve to be free.

To keep more for the host, for example on a server that also runs other services, set these on the worker and restart it:

```sh
sudo systemctl edit ent-worker
```

```ini
[Service]
Environment=ENT_RESERVED_MEMORY_MB=8192
Environment=ENT_RESERVED_DISK_GB=50
```

```sh
sudo systemctl restart ent-worker
```

`ENT_RESERVED_MEMORY_MB` is in megabytes and `ENT_RESERVED_DISK_GB` in gigabytes, both whole numbers above 0 and below the server's total. The worker does not start with a value it cannot read. An admin can also set the memory from the control plane, which wins over the worker's setting: `ent worker reserve <worker> 8G`, or the pencil next to Kept for host on the worker's page. `ent worker reserve <worker> auto` goes back to the worker's own setting.

Sandboxes already running keep running when the reserve grows; it only limits what is placed or started next.

A sandbox's disk lives on its worker. When you start a stopped sandbox and its worker no longer has room, or is draining, ent moves it to another worker in the same group first: the old worker streams the disk through the control plane to the new worker, and deletes its copy once the new one is in place. The disk travels as its own layer plus the base image it sits on, with empty space left out, and nothing extra is written on the old worker. The new worker keeps one copy of each base image, so sandboxes moved from the same base share it, and it uses its own base when the contents are the same. Workers on an older ent still send a flattened copy, which needs free disk on the old worker as large as the sandbox's data. `ent move <sandbox> [--worker <name>]`, or **Move** next to the worker on the sandbox's Overview, does the same for a stopped sandbox on demand. Expect a few minutes for a large disk. A fork or a sandbox from a template goes to another worker the same way when its source is stopped and its own worker is full. A sandbox whose worker is offline cannot move, because its disk is there.

Owners can keep their own copies off the server: `ent backup <sandbox>`, or **Download backup** on a stopped sandbox's Overview, streams the disk from its worker through the control plane to a zstd-compressed `.ent-backup` file, with nothing written on the worker or the control plane. `ent restore <file>` uploads one as a new stopped sandbox on a worker in the default group (or `group=` on the API), its disk at least as large as the backup's. The restore counts against the owner's disk quota, and the worker refuses a disk bigger than the sandbox it was given. A sandbox can't start, move, fork or be deleted while its backup downloads.

What the installer sets up:

| Path | Purpose |
|---|---|
| `/usr/local/bin/ent` | The binary (CLI and worker) |
| `/var/lib/ent/worker.json` | Node identity. Delete it, or run `ent worker leave`, to re-register |
| `/var/lib/ent/bin/cloud-hypervisor`, `firmware/CLOUDHV.fd` | Hypervisor, and the UEFI firmware used by the image builder and older sandboxes |
| `/var/lib/ent/images/base.raw` | Sandbox base image |
| `/var/lib/ent/images/base-*.vmlinuz`, `agent-*.iso` | Kernel exported by the image builder for each base image, and the disk that ships `ent-agent` into sandboxes |
| `/var/lib/ent/vms/<id>/` | Disk, kernel, `serial.log` (the console, kept to the last 4 MB plus the previous 4 MB in `serial.log.1`), `hypervisor.log`, and the hypervisor's sockets in `run/` |
| `ent-worker.service` | The daemon (`journalctl -fu ent-worker`) |
| `ent-vm-<id>.service`, `ent-image-builder.service` | One systemd unit per running sandbox hypervisor, and one for the image builder, in `ent-sandboxes.slice` |
| `/etc/sysctl.d/99-ent-worker.conf` | Turns on IPv4 forwarding for the sandbox network. The service also turns it on each time it starts, since some images ship a sysctl file that turns it off |
| bridge `ent0`, nftables tables `ent` and `entnat` | Sandbox network |

Restarting `ent-worker` doesn't stop running sandboxes: each runs in its own systemd unit, and the daemon adopts them again when it comes back. After a host reboot, every sandbox that was running is started again.

### Isolation on the host

A sandbox is a KVM virtual machine, and the worker also assumes that the hypervisor process behind it could be taken over by code in the guest. So each sandbox's cloud-hypervisor:

- runs as its own unprivileged user ID with no capabilities (`1537671170` and up, with no entry in `/etc/passwd`), which owns only that sandbox's disk, tap device and `run/` directory. Other sandboxes' disks, the worker's files and your own files are out of its reach
- runs in its own `ent-vm-<id>.service` unit with `ProtectSystem=strict`, `ProtectHome`, a private `/tmp`, hidden `/proc` entries of other processes, only Unix sockets, only `/dev/kvm` and `/dev/net/tun`, and no core dumps
- has Landlock, which limits it to its own files even if its user ID would allow more, on kernels 6.2 and newer that have Landlock turned on, and cloud-hypervisor's seccomp filter
- has a memory limit of its RAM plus 384 MB plus 1/16 of its RAM, a task limit, an equal CPU weight, and an OOM score that makes the kernel kill a sandbox before any system service. `ent-sandboxes.slice` gives all sandboxes together half the CPU weight of a normal service when the host is busy
- returns memory the guest frees to the host (virtio-balloon free page reporting), so idle sandboxes do not keep their peak memory
- writes its console to a socket the worker drains into a capped log, so a guest flooding its serial port cannot fill the disk

The worker never mounts a sandbox or image filesystem on the host: the image builder writes its kernel to a separate raw disk that the worker reads by length and checksum. `ent-worker.service` itself runs with a read-only system, only the capabilities it needs for networking and file ownership, and an OOM score that protects it. When a new version changes that service definition, the worker rewrites it and restarts itself once.

### Network access from sandboxes

Sandboxes reach the internet, and nothing else. The worker drops their traffic to private and local addresses (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `100.64.0.0/10` for Tailscale and CGNAT, `127.0.0.0/8`, link-local `169.254.0.0/16` and multicast), so code in a sandbox cannot reach your router, NAS, printers, Docker containers or other machines on your network. Sandboxes cannot reach each other or the worker itself, apart from the worker's metadata port, and they cannot forward IPv6. Each sandbox is held to its own IP and MAC address, so it cannot pretend to be another one.

To let sandboxes reach particular machines on your network, list them in `ENT_SANDBOX_ALLOW_NETS` on the worker, as IPv4 addresses or CIDRs separated by commas, and restart it:

```sh
sudo systemctl edit ent-worker
```

```ini
[Service]
Environment=ENT_SANDBOX_ALLOW_NETS=192.168.1.20,192.168.50.0/24
```

```sh
sudo systemctl restart ent-worker
```

To stop sandboxes from connecting to particular TCP ports anywhere, for example to keep a shared instance from sending mail spam, start the control plane with `--sandbox-block-ports` or `ENT_SANDBOX_BLOCK_PORTS`, a comma separated list of at most 64 ports:

```sh
ent server --sandbox-block-ports 25,465,587
```

The control plane sends the list to every worker when it connects, and the worker drops traffic to those ports from all sandboxes, to the internet and to addresses in `ENT_SANDBOX_ALLOW_NETS` alike. Changing the list takes a control plane restart; workers reconnect and update their firewall in place, without restarting sandboxes. The default is empty, which blocks no ports.

### Public TCP ports

Previews carry HTTP only. To let people share game servers, databases and other TCP services, give the control plane a pool of public ports with `--tcp-ports` or `ENT_TCP_PORTS`, as single ports and ranges of at most 1000 ports in all:

```sh
ent server --tcp-ports 25565-25599
```

The control plane listens on every port in the pool and hands one to a sandbox port when someone runs `expose <port> --tcp`, `ent host <sandbox> <port> --tcp` or uses the TCP address switch in the Ports tab. It prefers the same number when that is free. Connections go through the worker's existing link to the sandbox, so sandboxes need no public addresses. Addresses are shown as `<host>:<port>` with the URL's host; set `--tcp-host` (`ENT_TCP_HOST`) when the control plane's TCP ports answer on another name. Open the pool in your cloud firewall too. A TCP address is public by nature, one person holds at most 5, each address accepts at most 128 connections at once, and stopping sharing the port closes its connections. The default is empty, which opens no ports.

### Customising the image

Edit [`internal/worker/image/provision.sh`](../internal/worker/image/provision.sh), rebuild, deploy the new binary to your workers, and run `ent worker rebuild-image <worker>`. Existing sandboxes keep their disks. New sandboxes use the new image.

### What a worker trusts

- `ent worker join` takes the join token from `ENT_JOIN_TOKEN`, from `--token`, or from stdin with `--token -`. The command from **Add worker** uses the environment variable, so the token stays out of `ps`.
- The control plane URL has to be `https://`, or `http://` on the same machine (`localhost`, `127.0.0.1`, `[::1]`). Otherwise the worker token would cross the network unencrypted. For a network you trust, add `--insecure-http` to the install command (`... sh -s -- --insecure-http`) or to `ent worker join`.
- Cloud Hypervisor and its UEFI firmware are checked against SHA-256 sums pinned in ent for each version, both when they are downloaded and every time the worker starts. A file that does not match is downloaded again.
- The Ubuntu cloud image is checked against Ubuntu's `SHA256SUMS`, and that file against `SHA256SUMS.gpg` with Ubuntu's "UEC Image Automatic Signing Key" (fingerprint `D2EB 4462 6FDD C30B 513D 5BB7 1A5D 6C4C 7DB8 7C81`), which is built into ent. The key was fetched from keyserver.ubuntu.com and matches the one in Ubuntu's `ubuntu-cloudimage-keyring` package. To build from another image, set both `ENT_CLOUD_IMAGE_URL` and `ENT_CLOUD_IMAGE_SHA256` on the worker with `sudo systemctl edit ent-worker`; the URL alone is refused.
- A worker refuses a sandbox that asks for more vCPUs than it has threads, more memory than it has, or more disk than its data disk holds.

### Updating

Workers keep themselves in step with the control plane. Each time a worker connects, and every 30 minutes, it downloads the control plane's `ent-linux-<arch>` from `/download/` and compares it with its own binary. When they differ, it checks the build (against its signature when the worker's binary carries a release public key, and otherwise only over `https`) and hands the install to a short-lived `ent-worker-update` systemd unit, since the hardened worker service cannot write `/usr/local/bin`. That unit keeps the old binary as `ent.old`, installs the new one and restarts `ent-worker`; running sandboxes keep running and the worker takes them back when it starts. If the restarted worker does not stay up for 30 seconds, the old binary comes back and that build is not tried again for 6 hours (`journalctl -u ent-worker-update` says why). Workers built from source (`dev`) and workers whose unit NixOS manages never replace themselves.

To update by hand, on the machine you ran `install-server.sh` on, run that command again: it updates the server and its own worker. On other workers, run the install command again without a join token to replace the binary and restart the worker:

```sh
curl -fsSL https://ent.example.com/install.sh | sudo sh
```

The image runs the control plane as the unprivileged user `ent` (uid 10001), and the binary carries the `cap_net_bind_service` capability so `--tls` can still listen on ports 80 and 443. `install-server.sh` hands the data volume to that user when it updates. If you run your own `docker-compose.yml` and update from an image that ran as root, do it once yourself, and add `cap_add: [NET_BIND_SERVICE]` if you drop all capabilities:

```sh
docker compose run --rm --no-deps --user 0 --entrypoint chown ent -R 10001:10001 /data
```

The CLI never updates itself in the background when it runs as root or on a worker server, because there `/usr/local/bin/ent` is also the worker daemon running as root. Use the install command above, or `sudo ent update` and then `sudo systemctl restart ent-worker`.

### NixOS

The install script does not work on NixOS: `/etc/systemd/system` is read-only, and the system should come from your configuration. Use the flake's NixOS module instead:

```nix
{
  inputs.ent.url = "github:Askrike/ent";

  outputs = { nixpkgs, ent, ... }: {
    nixosConfigurations.myserver = nixpkgs.lib.nixosSystem {
      system = "x86_64-linux";
      modules = [
        ./configuration.nix
        ent.nixosModules.worker
        {
          services.ent-worker = {
            enable = true;
            reservedMemoryMB = 8192;
          };
        }
      ];
    };
  };
}
```

The module installs the same hardened `ent-worker.service` and `ent-sandboxes.slice` that `ent worker install-unit` writes on other systems (it runs `ent worker write-units` at build time to get them), puts `qemu-img`, `nft`, `ip` and the other tools the worker calls on its `PATH`, turns on IPv4 forwarding, opens the metadata port on `ent0` in the NixOS firewall, and keeps NetworkManager and systemd-networkd off `ent0` and the sandbox tap devices. Other options: `dataDir`, `reservedDiskGB`, `sandboxAllowNets` and `package`.

After `nixos-rebuild switch`, join the worker once with the command from **Add worker**, using the `ent` the module installs instead of the `curl | sh` line:

```sh
sudo ENT_JOIN_TOKEN=<token> ent worker join --url https://ent.example.com
```

The module also puts the `ent` CLI on the system `PATH`. To install only the CLI on a Nix machine, use `nix profile install github:Askrike/ent`, or add `ent.packages.${system}.ent` to `environment.systemPackages` or Home Manager's `home.packages`. A CLI from the Nix store never updates itself and `ent update` refuses to touch it, and anything it registers, such as the MCP server in Claude Code, points at your profile's `ent` rather than the store path, so it keeps working after an upgrade.

The service starts as soon as `/var/lib/ent/worker.json` exists. The worker notices that NixOS manages its unit and never rewrites it. To update, bump the `ent` input (`nix flake update ent`) and switch; running sandboxes keep running while the worker restarts. `ent update` does not apply here.

### Signed releases

Release builds can carry an ed25519 public key. A build with a key only installs an update through `ent update`, or the background update, when the server also serves a matching `<binary>.sig` next to the binary. Builds without a key, such as `make build`, update as before.

Each signature covers the binary's name, its release version and its SHA-256, so a server cannot relabel a signed binary, and a signed build refuses to update to a release older than itself. Only builds with a version like `v1.2.3` can be signed.

The releases of Askrike/ent are built and signed by `ci/build.sh` in the CI sandbox described in [CI and releases](ci.md), which holds the signing key.

To build signed binaries yourself, run `make dist RELEASE_PUBLIC_KEY=<public key>` and then `make sign RELEASE_PUBLIC_KEY=<public key>` with `ENT_RELEASE_SIGNING_KEY` in the environment. `make manifest` then adds `ent-web.tar.gz` and a signed `manifest.json`, which is what `ent server update` reads. `ent release verify --public-key <public key> dist/ent-linux-amd64` checks a binary against its `.sig`. The install scripts trust the server they come from, like any `curl | sh`, so signatures protect updates of an installed ent, not a first install.

## Running at home

You can run the control plane and a worker on one home server without opening any ports, with [Cloudflare Tunnel](https://developers.cloudflare.com/cloudflare-one/connections/connect-networks/) in front. The control plane cannot run on Cloudflare Workers or another serverless host: it is a long-running process with a SQLite database, and workers hold a WebSocket open to it.

1. Use two domains in Cloudflare: one for the dashboard, for example `ent.example.com`, and a separate registrable domain for previews, for example `example-preview.net`. Previews run code from sandboxes, so they should not share a site with the dashboard. Cloudflare's free certificates also cover `*.example-preview.net` but not `*.ent.example.com`.
2. Run the control plane on loopback without `--tls`: `ent server --url https://ent.example.com --preview-domain example-preview.net --addr 127.0.0.1:8080 --data /var/lib/ent-server`. With Docker, publish the port as `127.0.0.1:8080:8080`, because Docker's published ports bypass host firewalls such as ufw.
3. Create a tunnel with public hostnames `ent.example.com` and `*.example-preview.net`, both pointing at `http://127.0.0.1:8080`. WebSockets work through tunnels without extra settings.
4. Add the same machine as a worker with the install command from **Add worker**.

The control plane holds everyone's Claude and GitHub credentials and can run code in every sandbox, and the worker runs as root. Whoever controls the control plane controls your server, so keep it on hardware you trust, keep `--data` on an encrypted disk, and back it up only to encrypted storage.

## GitHub App

The setup link (or, later, **Settings → GitHub → Create GitHub App**) uses GitHub's [app manifest flow](https://docs.github.com/en/apps/sharing-github-apps/registering-a-github-app-from-a-manifest). Your control plane creates an app on your account (or organization) that only your server knows the key for. The same app signs users in and gives sandboxes access to repositories:

1. You confirm the app on github.com.
2. GitHub redirects back, and the server stores the app's private key.
3. You are sent on to install the app. Pick all repositories or a selection.

Every user installs the app on their own account (and on organizations they manage) from their own Settings. A user's sandboxes only get tokens for installations that user can reach on GitHub, and for an organization only for the repositories they can push to. The app has to be public for other people to install it.

Permissions requested: administration, contents, pull requests, issues, workflows and commit statuses (read & write), actions and checks (read), metadata (read). Administration lets Claude create repositories with `gh repo create` in a user's account and in organizations where the app is installed.

An app created before ent asked for administration lacks it. Settings → GitHub tells admins so and links to the app's Permissions page: set **Repository permissions → Administration** to **Read and write** and save. GitHub then asks everyone who installed the app to accept: Settings → GitHub shows them a **Review permissions on GitHub** button, which opens their installation, where they press **Review request** and **Accept new permissions**. Until then everything else keeps working and only repository creation fails, with "Resource not accessible by integration".

To change the repository selection later, use **Manage installation** in Settings.

ent shows its picture wherever a service lets it: a Slack app ent creates from a configuration token gets it as its icon, connected apps that register ent on their own (Linear, Notion and other apps that use OAuth dynamic client registration) are given `https://<your-server>/icons/avatar.png` as ent's logo, and ent's MCP servers announce it to the clients that show server icons. GitHub has no way to set an app's picture except its settings page, and neither does a Slack app you create by hand, so upload `https://<your-server>/icons/avatar.png` (1024×1024, also `avatar.svg`) there yourself: **Display information** in the Slack app's settings and **Display information → Upload a logo** in the GitHub App's settings.

## Troubleshooting

| Symptom | Fix |
|---|---|
| The setup page asks for the setup link | Open the link the server printed, or print it again with `ent server setup-link` (see [The setup link](#the-setup-link)). |
| Sign-in says the server is still being set up | Only the person who created the GitHub App can become the admin. Sign in from the browser you created it in, or with the GitHub account that owns the app. |
| The install script says Let's Encrypt could not get a certificate | Ports 80 and 443 have to be reachable from the internet. Open them in the firewall or the cloud provider's security group, check that the domain points at this server, and run the script again. |
| Worker image shows `error` | Click **Rebuild image**. Its error shows the last lines of the build log. The full log is in `/var/lib/ent/images/build/serial.log` and inside the disk at `/var/log/ent-build.log`. |
| Sandbox stuck in `starting`, then `error` | Look at `/var/lib/ent/vms/<id>/serial.log` and `hypervisor.log` on the worker, and `systemctl status ent-vm-<id>`. |
| `no worker can take this sandbox` | The message lists the reason for each worker in the group: offline, draining, image still building, not enough memory, too many vCPUs allocated, or not enough disk. `… has N GB disk free, and its running sandboxes can still grow by M GB` means the running sandboxes on that worker may fill it: stop sandboxes you are not using (a stopped sandbox holds no room to grow), delete ones you no longer need, or ask for a smaller `--disk`. See [Memory and disk kept for the host](#memory-and-disk-kept-for-the-host). |
| `no worker has room to start …`, `no worker has room for a copy of …`, `no other worker can take …` | The same per-worker reasons for a start, a fork of a stopped sandbox or a move. Stop a sandbox you are not using, or add a worker to the group. |
| `a copy of running … needs … of memory on its own worker` | A running sandbox is forked on its own worker. Stop it and fork it again: a stopped sandbox's copy may go to another worker, and stopping frees the memory the copy needs. |
| `the worker you picked cannot take this sandbox` | The worker named with `--worker` or picked in the dialog is full; the message names one that has room. |
| `no workers in group "…"` | No worker is in that group. Check the names with `ent worker ls`. |
| A sandbox stays `stopped` with `could not move to …` | Moving its disk failed, for example because the new worker ran out of disk. It stays on its old worker; start it again or move it with `ent move`. |
| Preview URL says "Nothing is listening" | The app has to listen inside the sandbox on that port, on `127.0.0.1` or `0.0.0.0`. |
| Sandboxes have no internet on a host running Docker | Docker sets the `FORWARD` policy to `DROP`. The worker adds `DOCKER-USER` accept rules for `ent0` at startup, so restart `ent-worker` after installing Docker. Other firewalls such as ufw need `ent0` forwarding allowed. |
| `hypervisor.log` shows a Landlock error | Your kernel reports Landlock but refuses a rule. Add `Environment=ENT_LANDLOCK=0` with `sudo systemctl edit ent-worker`, restart it, and start the sandbox again. The other limits stay on. |
| `/dev/kvm is missing` | Enable VT-x/AMD-V in the BIOS, or nested virtualization for VMs. |
