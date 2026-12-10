---
name: bat-machine
description: The size and health of this båt sandbox - slow, out of memory, disk full or "running out of space", "make it bigger", restarting it, and undoing mistakes ("reset to yesterday", "I broke everything", backups, snapshots). Use when the user asks about speed, CPU, memory, disk, resizing, restarting, cost of keeping it on, or getting back to an earlier state.
---

# This machine: size, space, restarts and undo

Measure before answering: `nproc`, `free -h`, `df -h /`, `uptime`, and `ps aux --sort=-%mem | head` for what uses memory.

## Sizes

Sandboxes come in small (2 vCPU, 4 GB memory, 30 GB disk), medium (4 vCPU, 8 GB, 50 GB) and large (8 vCPU, 16 GB, 100 GB), or custom sizes, within the quota the båt admin gave the user.

**A running sandbox cannot be resized.** There is no size setting to change. To get a bigger machine with everything in it:

1. On the sandbox's page ($BAT_URL/sandboxes/$BAT_SANDBOX_NAME) use **Save as template**.
2. Create a new sandbox from that template with a bigger size (dashboard: New sandbox → Start from the template, pick the size; CLI: `bat new --from <template> --size large`).
3. Check the new one works, then delete the old one.

Tell the user this ends this conversation's sandbox; work continues in a new session in the new sandbox.

## Before suggesting a bigger machine

- Slow with memory nearly full: find the big processes. Offer swap, which helps a little, and add it only if the user agrees: `sudo fallocate -l 4G /swapfile && sudo chmod 600 /swapfile && sudo mkswap /swapfile && sudo swapon /swapfile`.
- Disk nearly full: `sudo du -xh / --max-depth=2 2>/dev/null | sort -h | tail -20`. Usual culprits: `docker system prune`, `~/.cache`, `node_modules`, old builds. Ask before deleting anything the user made.

## Restarting

The user restarts or stops the sandbox from its page in the dashboard. `sudo reboot` works too but ends this conversation for a minute; say so first. Files survive; running processes do not (see `bat-keep-running`). A stopped sandbox keeps its disk and costs no CPU or memory.

## Undo and backups

There are no automatic snapshots. Do not promise a "reset to yesterday".

- **Code**: git is the undo. `git status`, `git diff`, `git log`, `git restore`, `git reflog`.
- **Before risky changes**: fork the sandbox (Fork on its page, or `bat fork <sandbox>`): a full copy of the disk as it is now. Or Save as template, which keeps versions. Offer this before big system changes.
- **Already broken**: find out what changed (`~/.bash_history`, `journalctl -b -p err`, `ls -lt` in the project, `/var/log/apt/history.log`) and repair it. A sandbox made from a template the user saved earlier is the closest thing to going back in time.
- **Start over**: a new sandbox is ready in seconds; push anything worth keeping to GitHub first.

## Cost

båt runs on servers the user or their organization owns, so there is no per-minute charge from båt. A running sandbox holds its share of that server's CPU and memory, which is why stopping unused ones helps others. Claude usage counts against the user's Claude subscription.
