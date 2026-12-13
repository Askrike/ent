# Self-hosting båt

This guide covers running the control plane without Docker, preparing workers, and fixing common problems.

## Control plane on a plain Linux server

You need Node 24, which runs the dashboard. The Go binary does everything else.

```sh
sudo mkdir -p /opt/bat && cd /opt/bat
sudo git clone https://github.com/anforsm/bat.dev src && cd src
sudo make dist
(cd web && sudo pnpm install --frozen-lockfile)
sudo install -m 0755 dist/bat-linux-amd64 /usr/local/bin/bat
```

`/etc/systemd/system/bat-server.service`:

```ini
[Unit]
Description=båt control plane
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=/usr/local/bin/bat server \
  --url https://bat.example.com \
  --addr :443 --tls \
  --data /var/lib/bat-server \
  --dist-dir /opt/bat/src/dist \
  --web-dir /opt/bat/src/web
Restart=always

[Install]
WantedBy=multi-user.target
```

```sh
sudo systemctl daemon-reload && sudo systemctl enable --now bat-server
```

DNS needs two records pointing at the server: `bat.example.com` and `*.bat.example.com`. Open ports 80 (ACME challenges and redirects) and 443.

The control plane and a worker can share one machine. Run the server as above, then add the same machine as a worker.

### Backups

Everything is in `--data`. Back up `bat.sqlite` with `sqlite3 bat.sqlite ".backup backup.sqlite"`. The database holds API token hashes, the GitHub App private key, and every user's Claude and GitHub tokens, so keep backups private.

### Users and the admin

Everyone signs in with GitHub through the server's GitHub App. On a fresh server the first account to sign in becomes the admin; set `BAT_ADMIN_GITHUB=<username>` (or `--admin-github`) so only that account can. The admin adds other GitHub usernames on the **Users** page or with `bat users add <username> --cpus 8 --memory 16 --disk 200`, and changes quotas with `bat users quota`. A quota of 0 means no limit, and the admin has none.

If the admin loses access to their GitHub account, restart the server with `BAT_ADMIN_GITHUB` set to another username. The admin role moves to that account on its next sign-in.

### Upgrading a server that used a password

Servers set up before GitHub sign-in keep the admin password until the admin links GitHub, and all existing sandboxes, tokens and settings become the admin's.

1. Sign in with the password.
2. If the GitHub App was created before this change, open its settings on GitHub (Settings shows the link) and add the callback URL that Settings shows, `https://<your-server>/auth/github/callback`, under **Callback URL**. Without a GitHub App, create one from Settings first.
3. Click **Link GitHub** in Settings. From then on, sign-in is GitHub only and the password is deleted.

## Workers

Requirements:

- Linux with `/dev/kvm`. Bare metal works out of the box. VMs need nested virtualization: on GCP use `enable_nested_virtualization`, on Proxmox use CPU type `host`.
- About 25 GB free in `/var/lib/bat` for the base image, plus each sandbox's disk. Sandbox disks are qcow2 overlays on the shared base image, so a new 50 GB sandbox takes a few MB until it writes data.
- Outbound HTTPS to the control plane, GitHub, Ubuntu mirrors and the package registries. No inbound ports are needed.

### Groups and placement

Every worker belongs to a group, `default` unless you say otherwise. A new sandbox goes to the worker in its group with the most free memory that also has vCPUs to spare (up to 4 vCPUs per CPU thread) and at least 5 GB of free disk. `bat new` uses the default group unless you pass `--group`, and `--worker` picks one worker in any group. Use groups to keep different kinds of servers apart, for example `gpu` boxes or a region: a sandbox only lands in another group when you ask for it.

Put a worker in a group when it joins (`--group gpu` on the install command, or the Group field in **Add worker**), or later with `bat worker group <worker> <group>` or the pencil next to Group on the worker's page.

A sandbox's disk lives on its worker. When you start a stopped sandbox and its worker no longer has room, or is draining, båt moves it to another worker in the same group first: the old worker flattens the disk into a standalone qcow2 file, streams it through the control plane to the new worker, and deletes its copy once the new one is in place. `bat move <sandbox> [--worker <name>]`, or **Move** next to the worker on the sandbox's Overview, does the same for a stopped sandbox on demand. Expect a few minutes for a large disk. A fork or a sandbox from a template goes to another worker the same way when its source is stopped and its own worker is full. A sandbox whose worker is offline cannot move, because its disk is there.

What the installer sets up:

| Path | Purpose |
|---|---|
| `/usr/local/bin/bat` | The binary (CLI and worker) |
| `/var/lib/bat/worker.json` | Node identity. Delete it, or run `bat worker leave`, to re-register |
| `/var/lib/bat/bin/cloud-hypervisor`, `firmware/CLOUDHV.fd` | Hypervisor, and the UEFI firmware used by the image builder and older sandboxes |
| `/var/lib/bat/images/base.raw` | Sandbox base image |
| `/var/lib/bat/images/base-*.vmlinuz`, `agent-*.iso` | Kernel extracted from each base image, and the disk that ships `bat-agent` into sandboxes |
| `/var/lib/bat/vms/<id>/` | Disk, kernel, sockets and serial log for each sandbox |
| `bat-worker.service` | The daemon (`journalctl -fu bat-worker`) |
| bridge `bat0`, nftables tables `bat` and `batnat` | Sandbox network |

Restarting `bat-worker` doesn't stop running sandboxes: they are separate processes, and the daemon adopts them again when it comes back. After a host reboot, every sandbox that was running is started again.

### Customising the image

Edit [`internal/worker/image/provision.sh`](../internal/worker/image/provision.sh), rebuild, deploy the new binary to your workers, and run `bat worker rebuild-image <worker>`. Existing sandboxes keep their disks. New sandboxes use the new image.

### Updating

Run the install command again without `--token` to replace the binary and restart the worker:

```sh
curl -fsSL https://bat.example.com/install.sh | sudo sh
```

## GitHub App

The setup page (or, later, **Settings → GitHub → Create GitHub App**) uses GitHub's [app manifest flow](https://docs.github.com/en/apps/sharing-github-apps/registering-a-github-app-from-a-manifest). Your control plane creates an app on your account (or organization) that only your server knows the key for. The same app signs users in and gives sandboxes access to repositories:

1. You confirm the app on github.com.
2. GitHub redirects back, and the server stores the app's private key.
3. You are sent on to install the app. Pick all repositories or a selection.

Every user installs the app on their own account (and on organizations they manage) from their own Settings. A user's sandboxes only get tokens for installations that user can reach on GitHub, and for an organization only for the repositories they can push to. The app has to be public for other people to install it.

Permissions requested: contents, pull requests, issues and workflows (read & write), actions and checks (read), metadata (read).

To change the repository selection later, use **Manage installation** in Settings.

## Troubleshooting

| Symptom | Fix |
|---|---|
| Worker image shows `error` | Click **Rebuild image**. Its error shows the last lines of the build log. The full log is in `/var/lib/bat/images/build/serial.log` and inside the disk at `/var/log/bat-build.log`. |
| Sandbox stuck in `starting`, then `error` | Look at `/var/lib/bat/vms/<id>/serial.log` and `hypervisor.log` on the worker. |
| `no worker can take this sandbox` | The message lists the reason for each worker in the group: offline, draining, image still building, not enough memory, too many vCPUs allocated, or under 5 GB of disk free. |
| `no worker has room to start …`, `no worker has room for a copy of …`, `no other worker can take …` | The same per-worker reasons for a start, a fork of a stopped sandbox or a move. Stop a sandbox you are not using, or add a worker to the group. |
| `a copy of running … needs … of memory on its own worker` | A running sandbox is forked on its own worker. Stop it and fork it again: a stopped sandbox's copy may go to another worker, and stopping frees the memory the copy needs. |
| `the worker you picked cannot take this sandbox` | The worker named with `--worker` or picked in the dialog is full; the message names one that has room. |
| `no workers in group "…"` | No worker is in that group. Check the names with `bat worker ls`. |
| A sandbox stays `stopped` with `could not move to …` | Moving its disk failed, for example because the new worker ran out of disk. It stays on its old worker; start it again or move it with `bat move`. |
| Preview URL says "Nothing is listening" | The app has to listen inside the sandbox on that port, on `127.0.0.1` or `0.0.0.0`. |
| Sandboxes have no internet on a host running Docker | Docker sets the `FORWARD` policy to `DROP`. The worker adds `DOCKER-USER` accept rules for `bat0` at startup, so restart `bat-worker` after installing Docker. Other firewalls such as ufw need `bat0` forwarding allowed. |
| `/dev/kvm is missing` | Enable VT-x/AMD-V in the BIOS, or nested virtualization for VMs. |
