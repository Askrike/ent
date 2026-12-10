---
name: bat-keep-running
description: Keep servers, workers and jobs running in a båt sandbox after this session ends and after the sandbox restarts, and run things on a schedule. Use when the user wants something to stay up, run in the background, start on boot, run every night or hour, or asks why a server stopped.
---

# Keeping things running in a båt sandbox

The sandbox is a real VM. It keeps running when Claude sessions end, the user closes the dashboard or their laptop sleeps. Files on its disk survive everything except deletion. Processes do not survive a stop or restart of the sandbox, or a reboot of the server it runs on, after which båt starts sandboxes that were running again.

Pick by how long it must live:

| Need | Use |
|---|---|
| for this task only | `tmux new -d -s <name> '<command>'`, then `tmux capture-pane -pt <name>` to read its output |
| across restarts of the sandbox | a systemd service |
| at set times | a systemd timer, a crontab entry, or a Claude scheduled task |

Do not leave long-lived servers as plain background jobs of your own shell: they die with the session's shell.

## A service that starts on boot

```sh
sudo tee /etc/systemd/system/web.service >/dev/null <<'UNIT'
[Unit]
Description=web app
After=network-online.target docker.service
Wants=network-online.target

[Service]
User=user
WorkingDirectory=/home/user/app
ExecStart=/bin/bash -lc 'exec pnpm start --port 3000'
Restart=always

[Install]
WantedBy=multi-user.target
UNIT
sudo systemctl daemon-reload && sudo systemctl enable --now web
journalctl -u web -f
```

`bash -lc` gives the service the same `PATH` and environment as your shell, including the båt variables and the user's environment variables from Settings. Docker containers with `restart: unless-stopped` also come back after a restart.

A shared port stays shared across restarts (see `bat-share-ports`), so a service plus `expose` gives the user a URL that keeps working.

## Things on a schedule

- `crontab -e` as `user`, or files in `/etc/cron.d/`.
- systemd timers (`OnCalendar=`), which also catch up after downtime with `Persistent=true`.
- Claude scheduled tasks (cron jobs created inside Claude Code) run only while that Claude session is open.

The **Schedules** page, `$BAT_URL/schedules`, shows all of these for every sandbox on one timeline, and warns when a Claude job will not fire. Tell the user it is there after you set something up.

## Stopping and cost

Nothing stops the sandbox automatically. It uses its share of the server's CPU and memory until the user stops it on its page in the dashboard, `$BAT_URL/sandboxes/$BAT_SANDBOX_NAME`. Never stop or shut down the sandbox yourself unless the user asks: it ends this session too.
