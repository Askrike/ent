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
| `no worker can take this sandbox` | The message lists the reason for each worker: offline, draining, image still building, or not enough memory. |
| Preview URL says "Nothing is listening" | The app has to listen inside the sandbox on that port, on `127.0.0.1` or `0.0.0.0`. |
| Sandboxes have no internet on a host running Docker | Docker sets the `FORWARD` policy to `DROP`. The worker adds `DOCKER-USER` accept rules for `bat0` at startup, so restart `bat-worker` after installing Docker. Other firewalls such as ufw need `bat0` forwarding allowed. |
| `/dev/kvm is missing` | Enable VT-x/AMD-V in the BIOS, or nested virtualization for VMs. |
