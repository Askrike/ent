import glob, json, os, re, subprocess, time
from datetime import datetime

home = os.path.expanduser("~")
now_ms = int(time.time() * 1000)
transcript_window_ms = 31 * 24 * 3600 * 1000


def emit(record):
    print(json.dumps(record))


def run(args, env=None):
    try:
        out = subprocess.run(args, capture_output=True, text=True, timeout=10, env=env)
    except (OSError, subprocess.TimeoutExpired):
        return None
    return out.stdout if out.returncode == 0 else None


def timezone():
    try:
        target = os.readlink("/etc/localtime")
        if "zoneinfo/" in target:
            return target.split("zoneinfo/", 1)[1]
    except OSError:
        pass
    try:
        with open("/etc/timezone") as fh:
            return fh.read().strip()
    except OSError:
        return "UTC"


def stamp(line):
    raw = line.get("timestamp")
    if not raw:
        return 0
    try:
        return int(datetime.fromisoformat(raw.replace("Z", "+00:00")).timestamp() * 1000)
    except ValueError:
        return 0


def live_sessions():
    live = {}
    for record in glob.glob(os.path.join(home, ".claude", "sessions", "*.json")):
        try:
            with open(record) as fh:
                data = json.load(fh)
        except (OSError, ValueError):
            continue
        pid = data.get("pid")
        if pid and os.path.isdir("/proc/%d" % pid) and data.get("sessionId"):
            live[data["sessionId"]] = int(data.get("startedAt") or 0)
    return live


def scan_transcript(path):
    uses = {}
    jobs = {}
    title = ""
    cwd = ""
    with open(path, errors="replace") as fh:
        lines = fh.readlines()
    for raw in lines:
        if '"type":"ai-title"' in raw:
            try:
                title = json.loads(raw).get("aiTitle") or title
            except ValueError:
                pass
        if '"CronCreate"' not in raw and '"CronDelete"' not in raw and not any(u in raw for u in uses):
            continue
        try:
            line = json.loads(raw)
        except ValueError:
            continue
        if line.get("isSidechain") or line.get("type") not in ("assistant", "user"):
            continue
        cwd = line.get("cwd") or cwd
        content = line.get("message", {}).get("content")
        if not isinstance(content, list):
            continue
        for block in content:
            if not isinstance(block, dict):
                continue
            if block.get("type") == "tool_use" and block.get("name") in ("CronCreate", "CronDelete"):
                uses[block.get("id", "")] = (block.get("name"), block.get("input") or {})
            if block.get("type") != "tool_result" or block.get("is_error"):
                continue
            use = uses.get(block.get("tool_use_id", ""))
            result = line.get("toolUseResult")
            if not use or not isinstance(result, dict):
                continue
            name, data = use
            if name == "CronCreate" and result.get("id"):
                jobs[result["id"]] = {
                    "id": result["id"],
                    "cron": data.get("cron") or result.get("humanSchedule") or "",
                    "prompt": data.get("prompt") or "",
                    "recurring": bool(result.get("recurring", data.get("recurring", True))),
                    "createdAt": stamp(line),
                    "nextFireAt": int(result.get("nextFireAt") or 0),
                    "maxAgeMs": int(result.get("maxAgeMs") or 0),
                    "deleted": False,
                    "lastRunAt": 0,
                }
            elif name == "CronDelete":
                deleted = result.get("id") or data.get("id")
                if deleted in jobs:
                    jobs[deleted]["deleted"] = True
    if not jobs:
        return None
    needles = {job_id: json.dumps(job["prompt"])[1:-1] for job_id, job in jobs.items() if job["prompt"]}
    for raw in lines:
        if '"CronCreate"' in raw or ('"type":"user"' not in raw and '"queued_command"' not in raw):
            continue
        hits = [job_id for job_id, needle in needles.items() if needle in raw]
        if not hits:
            continue
        try:
            when = stamp(json.loads(raw))
        except ValueError:
            continue
        for job_id in hits:
            if when > jobs[job_id]["createdAt"]:
                jobs[job_id]["lastRunAt"] = max(jobs[job_id]["lastRunAt"], when)
    return {"title": title, "cwd": cwd, "jobs": list(jobs.values())}


def claude_jobs():
    live = live_sessions()
    paths = glob.glob(os.path.join(home, ".claude", "projects", "*", "*.jsonl"))
    recent = []
    for path in paths:
        try:
            if now_ms - os.path.getmtime(path) * 1000 < transcript_window_ms:
                recent.append(path)
        except OSError:
            pass
    if not recent:
        return
    out = subprocess.run(["grep", "-l", "--", '"name":"CronCreate"'] + recent, capture_output=True, text=True)
    for path in out.stdout.splitlines():
        session_id = os.path.basename(path)[: -len(".jsonl")]
        try:
            found = scan_transcript(path)
        except OSError:
            continue
        if not found:
            continue
        emit({"type": "claude", "sessionId": session_id, "title": found["title"], "cwd": found["cwd"], "live": session_id in live, "processStartedAt": live.get(session_id, 0), "jobs": found["jobs"]})


def package_owned(paths):
    if not paths:
        return set()
    try:
        out = subprocess.run(["dpkg", "-S"] + paths, capture_output=True, text=True, timeout=10).stdout
    except (OSError, subprocess.TimeoutExpired):
        return set()
    return {line.rsplit(": ", 1)[1] for line in out.splitlines() if ": " in line}


def cron_runs():
    journal = run(["sudo", "-n", "journalctl", "-u", "cron", "--since", "-8d", "-o", "short-unix", "--no-pager", "-q"])
    if not journal:
        return
    pattern = re.compile(r"^(\d+)(?:\.\d+)? \S+ CRON\[\d+\]: \((\S+)\) CMD \((.*)\)$")
    latest = {}
    for line in journal.splitlines():
        match = pattern.match(line)
        if match:
            latest[(match.group(2), match.group(3))] = int(match.group(1)) * 1000
    emit({"type": "cron-runs", "runs": [{"owner": owner, "command": command, "at": at} for (owner, command), at in latest.items()]})


def crontabs():
    active = subprocess.run(["systemctl", "is-active", "--quiet", "cron"]).returncode == 0
    emit({"type": "cron-daemon", "active": active})
    cron_runs()
    user = os.environ.get("USER") or run(["id", "-un"]) or "user"
    user = user.strip()
    mine = run(["crontab", "-l"])
    if mine:
        emit({"type": "crontab", "owner": user, "source": "crontab -l", "text": mine, "userField": False})
    root = run(["sudo", "-n", "crontab", "-l", "-u", "root"])
    if root:
        emit({"type": "crontab", "owner": "root", "source": "sudo crontab -l", "text": root, "userField": False})
    files = [path for path in ["/etc/crontab"] + sorted(glob.glob("/etc/cron.d/*")) if os.path.isfile(path)]
    packaged = package_owned(files)
    for path in files:
        if path in packaged:
            continue
        try:
            with open(path, errors="replace") as fh:
                text = fh.read()
        except OSError:
            continue
        emit({"type": "crontab", "owner": "", "source": path, "text": text, "userField": True})


def unix_ms(value):
    value = (value or "").strip()
    if not value or value == "n/a":
        return 0
    if value.startswith("@"):
        value = value[1:]
    else:
        value = (run(["date", "-d", value, "+%s"]) or "").strip()
    try:
        return int(float(value) * 1000)
    except ValueError:
        return 0


def show_units(base, env, props, units):
    if not units:
        return []
    out = run(base + ["show", "-p", props] + units, env) or ""
    blocks = [dict(line.split("=", 1) for line in block.splitlines() if "=" in line) for block in out.split("\n\n")]
    blocks = [block for block in blocks if block]
    if len(blocks) != len(units):
        blocks = [dict(line.split("=", 1) for line in (run(base + ["show", "-p", props, unit], env) or "").splitlines() if "=" in line) for unit in units]
    return blocks


def timers(scope, prefix_dirs):
    base = ["systemctl"]
    env = None
    if scope == "user":
        base.append("--user")
        env = dict(os.environ, XDG_RUNTIME_DIR="/run/user/%d" % os.getuid())
    units = sorted({os.path.basename(path) for d in prefix_dirs for path in glob.glob(os.path.join(d, "*.timer"))})
    infos = show_units(base, env, "FragmentPath,TimersCalendar,TimersMonotonic,NextElapseUSecRealtime,LastTriggerUSec,ActiveState,LoadState,Description,Unit", units)
    service_names = sorted({info["Unit"] for info in infos if info.get("Unit")})
    services = dict(zip(service_names, show_units(base, env, "ExecStart", service_names)))
    for unit, info in zip(units, infos):
        fragment = info.get("FragmentPath", "")
        if info.get("LoadState") != "loaded" or not any(fragment.startswith(d) for d in prefix_dirs):
            continue
        calendars = re.findall(r"OnCalendar=([^;]+?)\s*;", info.get("TimersCalendar", ""))
        monotonic = re.findall(r"\{ (On\w+Sec)=([^;]+?)\s*;", info.get("TimersMonotonic", ""))
        expression = "; ".join(c.strip() for c in calendars) or "; ".join("%s=%s" % (k, v.strip()) for k, v in monotonic)
        service = info.get("Unit", "")
        command = ""
        if service:
            argv = re.search(r"argv\[\]=([^;]+?)\s*;", services.get(service, {}).get("ExecStart", ""))
            command = argv.group(1) if argv else service
        emit({
            "type": "timer",
            "scope": scope,
            "unit": unit,
            "source": fragment,
            "description": info.get("Description", ""),
            "expression": expression,
            "next": unix_ms(info.get("NextElapseUSecRealtime")),
            "last": unix_ms(info.get("LastTriggerUSec")),
            "active": info.get("ActiveState") == "active",
            "command": command,
        })


def guarded(section, *args):
    try:
        section(*args)
    except Exception as error:
        emit({"type": "error", "section": section.__name__, "message": str(error)})


emit({"type": "timezone", "name": timezone()})
guarded(claude_jobs)
guarded(crontabs)
guarded(timers, "system", ["/etc/systemd/system/"])
guarded(timers, "user", [os.path.join(home, ".config/systemd/user/")])
