package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
)

const (
	idleSessionTimeout  = 30 * time.Minute
	idleSessionInterval = 5 * time.Minute
	idleScanTimeout     = 60 * time.Second
	timerGrace          = 5 * time.Minute
)

type idleCandidate struct {
	SessionID       string     `json:"sessionId"`
	PID             int        `json:"pid"`
	Status          string     `json:"status"`
	StatusUpdatedAt int64      `json:"statusUpdatedAt"`
	Attached        bool       `json:"attached"`
	OpenTasks       []string   `json:"openTasks"`
	Crons           []idleCron `json:"crons"`
	WakeupAt        int64      `json:"wakeupAt"`
	Transcript      bool       `json:"transcript"`
}

type idleCron struct {
	ID         string  `json:"id"`
	Recurring  bool    `json:"recurring"`
	CreatedAt  int64   `json:"createdAt"`
	NextFireAt float64 `json:"nextFireAt"`
	MaxAgeMs   float64 `json:"maxAgeMs"`
	Deleted    bool    `json:"deleted"`
}

func millis(ms int64) time.Time {
	return time.UnixMilli(ms)
}

func idleVerdict(c idleCandidate, now time.Time) (bool, string) {
	switch {
	case c.Status != "idle":
		return false, "status " + c.Status
	case c.StatusUpdatedAt == 0 || now.Sub(millis(c.StatusUpdatedAt)) < idleSessionTimeout:
		return false, "recently active"
	case c.Attached:
		return false, "a terminal is attached"
	case !c.Transcript:
		return false, "no transcript to resume from"
	case len(c.OpenTasks) > 0:
		return false, "background tasks still running: " + strings.Join(c.OpenTasks, ", ")
	case c.WakeupAt > 0 && now.Before(millis(c.WakeupAt).Add(timerGrace)):
		return false, "a scheduled wakeup is pending"
	}
	for _, cron := range c.Crons {
		if cronPending(cron, now) {
			return false, "cron job " + cron.ID + " is scheduled"
		}
	}
	return true, "idle for " + now.Sub(millis(c.StatusUpdatedAt)).Round(time.Minute).String()
}

func cronPending(cron idleCron, now time.Time) bool {
	if cron.Deleted {
		return false
	}
	if cron.MaxAgeMs > 0 && now.After(millis(cron.CreatedAt).Add(time.Duration(cron.MaxAgeMs)*time.Millisecond)) {
		return false
	}
	if cron.Recurring {
		return true
	}
	return now.Before(millis(int64(cron.NextFireAt)).Add(timerGrace))
}

func idleScanScript(minIdle time.Duration) string {
	return fmt.Sprintf(`python3 - <<'PY'
import glob, json, os, re, subprocess, time
min_idle_ms = %d
now_ms = int(time.time() * 1000)
home = os.path.expanduser("~")
task_pattern = re.compile(r"<task-id>([^<]+)</task-id>.*?<status>(completed|failed|killed|stopped|cancelled|error)</status>", re.S)
stopped_pattern = re.compile(r"(?:stopped|killed) (?:task|shell):? ([A-Za-z0-9_-]+)", re.I)
keywords = ("stopped task", "killed task", "killed shell", "CronCreate", "CronDelete", "ScheduleWakeup", "backgroundTaskId", "async_launched", '"taskId"', "nextFireAt", "task-notification")

def tmux_session(target):
    return target.split(":", 1)[0] if target else ""

def attached(session):
    out = subprocess.run(["tmux", "list-clients", "-t", session], capture_output=True, text=True)
    return out.returncode != 0 or out.stdout.strip() != ""

def stamp(line):
    raw = line.get("timestamp")
    if not raw:
        return now_ms
    try:
        from datetime import datetime
        return int(datetime.fromisoformat(raw.replace("Z", "+00:00")).timestamp() * 1000)
    except ValueError:
        return now_ms

def scan(path):
    names = {}
    opened = []
    finished = set()
    crons = {}
    cron_uses = {}
    wakeup_at = 0
    with open(path, errors="replace") as fh:
        for raw in fh:
            if '"type":"api-request' in raw[:200]:
                continue
            pending_ids = [tid for tid in names if tid in raw]
            if not pending_ids and not any(k in raw for k in keywords):
                continue
            for task_id, status in task_pattern.findall(raw):
                finished.add(task_id)
            for task_id in stopped_pattern.findall(raw):
                finished.add(task_id)
            try:
                line = json.loads(raw)
            except ValueError:
                continue
            if line.get("isSidechain") or line.get("type") not in ("assistant", "user"):
                continue
            content = line.get("message", {}).get("content")
            if not isinstance(content, list):
                continue
            for block in content:
                if not isinstance(block, dict):
                    continue
                if block.get("type") == "tool_use":
                    name = block.get("name", "")
                    data = block.get("input") or {}
                    if name in ("CronCreate", "CronDelete"):
                        names[block.get("id", "")] = name
                    if name == "ScheduleWakeup":
                        if data.get("stop"):
                            wakeup_at = 0
                        else:
                            wakeup_at = stamp(line) + int(float(data.get("delaySeconds") or 0) * 1000)
                    if name == "CronDelete" and data.get("id"):
                        cron_uses[block.get("id", "")] = data.get("id")
                if block.get("type") == "tool_result":
                    result = line.get("toolUseResult")
                    if not isinstance(result, dict):
                        continue
                    tool = names.get(block.get("tool_use_id", ""))
                    if tool == "CronCreate" and result.get("id"):
                        crons[result["id"]] = {"id": result["id"], "recurring": bool(result.get("recurring")), "createdAt": stamp(line), "nextFireAt": result.get("nextFireAt") or 0, "maxAgeMs": result.get("maxAgeMs") or 0, "deleted": False}
                    elif tool == "CronDelete" and not block.get("is_error"):
                        deleted = result.get("id") or cron_uses.get(block.get("tool_use_id", ""))
                        if deleted in crons:
                            crons[deleted]["deleted"] = True
                    for key in ("backgroundTaskId", "taskId"):
                        if result.get(key):
                            opened.append(result[key])
                    if result.get("isAsync") and result.get("agentId"):
                        opened.append(result["agentId"])
    open_tasks = [task for task in dict.fromkeys(opened) if task not in finished]
    return open_tasks, list(crons.values()), wakeup_at

for record in glob.glob(os.path.join(home, ".claude", "sessions", "*.json")):
    try:
        with open(record) as fh:
            live = json.load(fh)
    except (OSError, ValueError):
        continue
    pid = live.get("pid")
    if not pid or not os.path.isdir("/proc/%%d" %% pid):
        continue
    session = tmux_session(live.get("tmux", ""))
    if not session.startswith("bat-"):
        continue
    if live.get("status") != "idle" or now_ms - int(live.get("statusUpdatedAt") or now_ms) < min_idle_ms:
        continue
    sid = live.get("sessionId", "")
    transcripts = glob.glob(os.path.join(home, ".claude", "projects", "*", sid + ".jsonl"))
    candidate = {"sessionId": sid, "pid": pid, "status": live.get("status"), "statusUpdatedAt": live.get("statusUpdatedAt") or 0, "attached": attached(session), "transcript": bool(transcripts), "openTasks": [], "crons": [], "wakeupAt": 0}
    if transcripts:
        candidate["openTasks"], candidate["crons"], candidate["wakeupAt"] = scan(transcripts[0])
    print(json.dumps(candidate))
PY`, minIdle.Milliseconds())
}

func parseIdleCandidates(out string) []idleCandidate {
	var candidates []idleCandidate
	for _, line := range strings.Split(out, "\n") {
		var c idleCandidate
		if json.Unmarshal([]byte(line), &c) == nil && sessionIDPattern.MatchString(c.SessionID) && c.PID > 0 {
			candidates = append(candidates, c)
		}
	}
	return candidates
}

func stopIdleSessionScript(c idleCandidate) string {
	return fmt.Sprintf(`p="$HOME/.claude/sessions/%[1]d.json"
[ -f "$p" ] || exit 0
grep -q '"sessionId":"%[2]s"' -- "$p" || exit 0
grep -q '"status":"idle"' -- "$p" || exit 0
grep -q '"statusUpdatedAt":%[3]s[,}]' -- "$p" || exit 0
`, c.PID, c.SessionID, strconv.FormatInt(c.StatusUpdatedAt, 10)) + stopSessionScript(c.SessionID)
}

func (s *Server) stopIdleSessionsLoop(ctx context.Context) {
	ticker := time.NewTicker(idleSessionInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.stopIdleSessions(ctx)
		}
	}
}

func (s *Server) stopIdleSessions(ctx context.Context) {
	recs, err := s.store.ListSandboxes(ctx, "")
	if err != nil {
		s.log.Warn("idle sessions: list sandboxes", "err", err)
		return
	}
	for _, rec := range recs {
		if rec.State == api.SandboxRunning {
			s.stopIdleSessionsIn(ctx, rec.Sandbox)
		}
	}
}

func (s *Server) stopIdleSessionsIn(ctx context.Context, sb api.Sandbox) {
	ctx, cancel := context.WithTimeout(ctx, idleScanTimeout)
	defer cancel()
	var out limitedBuffer
	out.limit = 1 << 20
	if _, err := s.runInSandbox(ctx, sb.ID, idleScanScript(idleSessionTimeout), &out); err != nil {
		s.log.Debug("idle sessions: scan", "sandbox", sb.Name, "err", err)
		return
	}
	now := time.Now()
	for _, c := range parseIdleCandidates(out.String()) {
		stop, reason := idleVerdict(c, now)
		if !stop {
			s.log.Debug("idle sessions: keeping", "sandbox", sb.Name, "session", c.SessionID, "reason", reason)
			continue
		}
		if _, err := s.runInSandbox(ctx, sb.ID, stopIdleSessionScript(c), io.Discard); err != nil {
			s.log.Warn("idle sessions: stop", "sandbox", sb.Name, "session", c.SessionID, "err", err)
			continue
		}
		s.log.Info("stopped idle Claude session", "sandbox", sb.Name, "session", c.SessionID, "reason", reason)
	}
}
