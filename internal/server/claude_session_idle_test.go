package server

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestIdleVerdict(t *testing.T) {
	now := time.UnixMilli(1796690000000)
	longAgo := now.Add(-2 * time.Hour).UnixMilli()
	idle := idleCandidate{SessionID: sid, PID: 1, Status: "idle", StatusUpdatedAt: longAgo, Transcript: true}
	cases := []struct {
		name string
		edit func(*idleCandidate)
		stop bool
	}{
		{"idle for long enough", func(c *idleCandidate) {}, true},
		{"busy", func(c *idleCandidate) { c.Status = "busy" }, false},
		{"background shell", func(c *idleCandidate) { c.Status = "shell" }, false},
		{"waiting for an answer", func(c *idleCandidate) { c.Status = "waiting" }, false},
		{"unknown status", func(c *idleCandidate) { c.Status = "something-new" }, false},
		{"recently active", func(c *idleCandidate) { c.StatusUpdatedAt = now.Add(-10 * time.Minute).UnixMilli() }, false},
		{"terminal attached", func(c *idleCandidate) { c.Attached = true }, false},
		{"no transcript", func(c *idleCandidate) { c.Transcript = false }, false},
		{"background agent", func(c *idleCandidate) { c.OpenTasks = []string{"ab64"} }, false},
		{"wakeup pending", func(c *idleCandidate) { c.WakeupAt = now.Add(20 * time.Minute).UnixMilli() }, false},
		{"wakeup long past", func(c *idleCandidate) { c.WakeupAt = now.Add(-time.Hour).UnixMilli() }, true},
		{"recurring cron", func(c *idleCandidate) {
			c.Crons = []idleCron{{ID: "c1", Recurring: true, CreatedAt: longAgo, MaxAgeMs: 2592000000}}
		}, false},
		{"deleted cron", func(c *idleCandidate) {
			c.Crons = []idleCron{{ID: "c1", Recurring: true, CreatedAt: longAgo, Deleted: true}}
		}, true},
		{"expired cron", func(c *idleCandidate) {
			c.Crons = []idleCron{{ID: "c1", Recurring: true, CreatedAt: now.Add(-48 * time.Hour).UnixMilli(), MaxAgeMs: float64(24 * time.Hour / time.Millisecond)}}
		}, true},
		{"one-shot cron still to fire", func(c *idleCandidate) {
			c.Crons = []idleCron{{ID: "c1", CreatedAt: longAgo, NextFireAt: float64(now.Add(time.Hour).UnixMilli())}}
		}, false},
		{"one-shot cron already fired", func(c *idleCandidate) {
			c.Crons = []idleCron{{ID: "c1", CreatedAt: longAgo, NextFireAt: float64(now.Add(-time.Hour).UnixMilli())}}
		}, true},
	}
	for _, tc := range cases {
		c := idle
		tc.edit(&c)
		if stop, reason := idleVerdict(c, now); stop != tc.stop {
			t.Errorf("%s: stop=%v (%s), want %v", tc.name, stop, reason, tc.stop)
		}
	}
}

func transcriptLines(lines ...string) string {
	return strings.Join(lines, "\n") + "\n"
}

func assistantToolUse(id, name, input string) string {
	return `{"isSidechain":false,"type":"assistant","timestamp":"2026-12-07T23:55:40.000Z","message":{"content":[{"type":"tool_use","id":"` + id + `","name":"` + name + `","input":` + input + `}]}}`
}

func toolResult(id, result string) string {
	return `{"isSidechain":false,"type":"user","timestamp":"2026-12-07T23:55:41.000Z","message":{"content":[{"type":"tool_result","tool_use_id":"` + id + `","content":"ok"}]},"toolUseResult":` + result + `}`
}

func notification(taskID, status string) string {
	return `{"type":"queue-operation","operation":"enqueue","content":"<task-notification>\n<task-id>` + taskID + `</task-id>\n<tool-use-id>x</tool-use-id>\n<status>` + status + `</status>\n</task-notification>"}`
}

func TestIdleScanReadsTasksAndTimersFromTheTranscript(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not installed")
	}
	home := fakeHome(t)
	t.Setenv("TMUX_TMPDIR", home)
	transcript := transcriptLines(
		assistantToolUse("t1", "Bash", `{"command":"sleep 900","run_in_background":true}`),
		toolResult("t1", `{"stdout":"","backgroundTaskId":"bdone"}`),
		notification("bdone", "failed"),
		assistantToolUse("t2", "Monitor", `{"command":"tail -f log"}`),
		toolResult("t2", `{"taskId":"bmon","persistent":false}`),
		assistantToolUse("t3", "Agent", `{"prompt":"work","run_in_background":true}`),
		toolResult("t3", `{"isAsync":true,"status":"async_launched","agentId":"agentopen"}`),
		assistantToolUse("t4", "Bash", `{"command":"npm run dev","run_in_background":true}`),
		toolResult("t4", `{"stdout":"","backgroundTaskId":"bstopped"}`),
		assistantToolUse("t5", "TaskStop", `{"task_id":"bstopped"}`),
		toolResult("t5", `{"message":"Successfully stopped task: bstopped (npm run dev)"}`),
		assistantToolUse("t6", "CronCreate", `{"cron":"*/20 * * * *","prompt":"hi"}`),
		toolResult("t6", `{"id":"cronkept","recurring":true,"durable":false,"nextFireAt":1796688135248.0796,"maxAgeMs":2592000000}`),
		assistantToolUse("t7", "CronCreate", `{"cron":"*/5 * * * *","prompt":"bye"}`),
		toolResult("t7", `{"id":"crongone","recurring":true,"nextFireAt":1796688135248,"maxAgeMs":2592000000}`),
		assistantToolUse("t8", "CronDelete", `{"id":"crongone"}`),
		toolResult("t8", `{"id":"crongone"}`),
		assistantToolUse("t9", "ScheduleWakeup", `{"delaySeconds":1200,"prompt":"again","reason":"r"}`),
		`{"type":"api-request-blob","message":{"content":"<task-id>agentopen</task-id> <status>completed</status>"}}`,
	)
	if err := os.WriteFile(filepath.Join(home, ".claude", "projects", "-work", sid+".jsonl"), []byte(transcript), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := fakeClaude(t, home, sid)
	record := `{"pid":` + strconv.Itoa(cmd.Process.Pid) + `,"sessionId":"` + sid + `","status":"idle","statusUpdatedAt":1,"tmux":"bat-28186a11:@0.%0"}`
	if err := os.WriteFile(filepath.Join(home, ".claude", "sessions", strconv.Itoa(cmd.Process.Pid)+".json"), []byte(record), 0o600); err != nil {
		t.Fatal(err)
	}
	other := fakeClaude(t, home, otherSid)
	unmanaged := `{"pid":` + strconv.Itoa(other.Process.Pid) + `,"sessionId":"` + otherSid + `","status":"idle","statusUpdatedAt":1,"tmux":"work:@0.%1"}`
	if err := os.WriteFile(filepath.Join(home, ".claude", "sessions", strconv.Itoa(other.Process.Pid)+".json"), []byte(unmanaged), 0o600); err != nil {
		t.Fatal(err)
	}

	out, err := runScript(t, home, idleScanScript(time.Minute))
	if err != nil {
		t.Fatalf("scan failed: %v %s", err, out)
	}
	var c idleCandidate
	for _, candidate := range parseIdleCandidates(string(out)) {
		switch candidate.SessionID {
		case sid:
			c = candidate
		case otherSid:
			if candidate.Transcript || candidate.Status != "idle" {
				t.Fatalf("a session outside ent's tmux was scanned like a managed one: %+v", candidate)
			}
			if stop, _ := idleVerdict(candidate, time.Now()); stop {
				t.Fatal("a session outside ent's tmux would be stopped")
			}
		default:
			t.Fatalf("unexpected candidate %+v", candidate)
		}
	}
	if strings.Join(c.OpenTasks, ",") != "bmon,agentopen" {
		t.Fatalf("open tasks %v", c.OpenTasks)
	}
	crons := map[string]bool{}
	for _, cron := range c.Crons {
		crons[cron.ID] = cron.Deleted
	}
	if deleted, ok := crons["cronkept"]; !ok || deleted {
		t.Fatalf("crons %+v", c.Crons)
	}
	if deleted := crons["crongone"]; !deleted {
		t.Fatalf("deleted cron not noticed: %+v", c.Crons)
	}
	wakeup := time.Date(2026, 12, 7, 23, 55, 40, 0, time.UTC).Add(1200 * time.Second)
	if c.WakeupAt != wakeup.UnixMilli() {
		t.Fatalf("wakeup at %v, want %v", millis(c.WakeupAt), wakeup)
	}
	if !c.Transcript || c.Status != "idle" {
		t.Fatalf("candidate %+v", c)
	}
}

func TestStopIdleSessionChecksItIsStillIdle(t *testing.T) {
	home := fakeHome(t)
	cmd := fakeClaude(t, home, sid)
	record := filepath.Join(home, ".claude", "sessions", strconv.Itoa(cmd.Process.Pid)+".json")
	write := func(status string, updated int64) {
		body := `{"pid":` + strconv.Itoa(cmd.Process.Pid) + `,"sessionId":"` + sid + `","status":"` + status + `","statusUpdatedAt":` + strconv.FormatInt(updated, 10) + `}`
		if err := os.WriteFile(record, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c := idleCandidate{SessionID: sid, PID: cmd.Process.Pid, Status: "idle", StatusUpdatedAt: 1000}

	write("busy", 2000)
	if out, err := runScript(t, home, stopIdleSessionScript(c)); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if waitForExit(cmd) {
		t.Fatal("a session that became busy was stopped")
	}
	write("idle", 2000)
	runScript(t, home, stopIdleSessionScript(c))
	if waitForExit(cmd) {
		t.Fatal("a session that was used since the scan was stopped")
	}
	write("idle", 1000)
	runScript(t, home, stopIdleSessionScript(c))
	if !waitForExit(cmd) {
		t.Fatal("the idle session was not stopped")
	}
}
