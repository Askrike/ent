package server

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
)

func scanLines(records ...any) string {
	var lines []string
	for _, r := range records {
		b, _ := json.Marshal(r)
		lines = append(lines, string(b))
	}
	return strings.Join(lines, "\n")
}

func TestParseSchedules(t *testing.T) {
	now := time.Date(2026, 12, 8, 0, 52, 0, 0, time.UTC)
	ms := func(t time.Time) int64 { return t.UnixMilli() }
	created := now.Add(-48 * time.Hour)
	out := scanLines(
		map[string]any{"type": "timezone", "name": "Europe/Stockholm"},
		map[string]any{"type": "claude", "sessionId": "aaaa1111", "title": "Nightly report", "live": true, "processStartedAt": ms(created.Add(-time.Hour)), "jobs": []map[string]any{
			{"id": "j1", "cron": "3 1 * * *", "prompt": "write the report", "recurring": true, "createdAt": ms(created), "lastRunAt": ms(now.Add(-24 * time.Hour))},
			{"id": "j2", "cron": "*/5 * * * *", "prompt": "gone", "recurring": true, "createdAt": ms(created), "deleted": true},
			{"id": "j3", "cron": "0 9 * * *", "prompt": "too old", "recurring": true, "createdAt": ms(now.Add(-31 * 24 * time.Hour))},
			{"id": "j4", "cron": "17 3 31 12 *", "prompt": "once", "recurring": false, "createdAt": ms(created), "nextFireAt": ms(time.Date(2026, 12, 31, 2, 17, 0, 0, time.UTC))},
		}},
		map[string]any{"type": "claude", "sessionId": "bbbb2222", "live": false, "jobs": []map[string]any{
			{"id": "k1", "cron": "0 1 * * *", "prompt": "lost", "recurring": true, "createdAt": ms(created)},
		}},
		map[string]any{"type": "cron-daemon", "active": true},
		map[string]any{"type": "cron-runs", "runs": []map[string]any{{"owner": "user", "command": "/home/user/backup.sh --full", "at": ms(now.Add(-24 * time.Hour))}}},
		map[string]any{"type": "crontab", "owner": "user", "source": "crontab -l", "text": "SHELL=/bin/bash\n# comment\n0 1 * * * /home/user/backup.sh --full\n@reboot /home/user/start.sh\nbad line\n"},
		map[string]any{"type": "crontab", "source": "/etc/cron.d/custom", "text": "*/30 * * * * root /usr/local/bin/sync\n", "userField": true},
		map[string]any{"type": "timer", "scope": "system", "unit": "backup.timer", "source": "/etc/systemd/system/backup.timer", "description": "Nightly backup", "expression": "*-*-* 01:00:00", "next": ms(now.Add(time.Hour)), "last": ms(now.Add(-23 * time.Hour)), "active": true, "command": "/usr/bin/backup"},
	)
	got := parseSchedules(out, api.Sandbox{ID: "sb1", Name: "dev"}, now)
	byCommand := map[string]api.Schedule{}
	for _, s := range got {
		byCommand[s.Command] = s
	}
	if len(got) != 7 {
		t.Fatalf("got %d schedules: %+v", len(got), got)
	}
	report := byCommand["write the report"]
	stockholm, _ := time.LoadLocation("Europe/Stockholm")
	if report.State != api.ScheduleActive || report.NextRunAt == nil || !report.NextRunAt.Equal(time.Date(2026, 12, 9, 1, 3, 0, 0, stockholm)) {
		t.Errorf("report: %+v", report)
	}
	if report.Summary != "Every day at 01:03 CET" || report.ExpiresAt == nil || report.SessionTitle != "Nightly report" || len(report.Upcoming) != 7 {
		t.Errorf("report details: %+v", report)
	}
	if sync := byCommand["/usr/local/bin/sync"]; len(sync.Upcoming) != 336 || sync.MoreUpcoming {
		t.Errorf("sync upcoming: %d %v", len(sync.Upcoming), sync.MoreUpcoming)
	}
	if once := byCommand["once"]; once.Recurring || len(once.Upcoming) != 1 || once.NextRunAt == nil {
		t.Errorf("once: %+v", once)
	}
	if lost := byCommand["lost"]; lost.State != api.ScheduleOrphaned || lost.NextRunAt != nil || len(lost.Upcoming) != 0 {
		t.Errorf("lost: %+v", lost)
	}
	if backup := byCommand["/home/user/backup.sh --full"]; backup.Owner != "user" || backup.Expression != "0 1 * * *" || backup.LastRunAt == nil {
		t.Errorf("backup: %+v", backup)
	}
	if boot := byCommand["/home/user/start.sh"]; boot.Summary != "At every boot" || boot.NextRunAt != nil {
		t.Errorf("boot: %+v", boot)
	}
	if sync := byCommand["/usr/local/bin/sync"]; sync.Owner != "root" || sync.Summary != "Every 30 minutes" {
		t.Errorf("sync: %+v", sync)
	}
	if timer := byCommand["/usr/bin/backup"]; timer.Summary != "Every day at 01:00 CET" || timer.Name != "Nightly backup" || timer.LastRunAt == nil || len(timer.Upcoming) != 1 {
		t.Errorf("timer: %+v", timer)
	}
}

func TestParseSchedulesUTCLabel(t *testing.T) {
	out := scanLines(
		map[string]any{"type": "timezone", "name": "Etc/UTC"},
		map[string]any{"type": "crontab", "owner": "user", "source": "crontab -l", "text": "15 11 1-24 12 * /x\n*/5 * * * * /y\n"},
	)
	got := parseSchedules(out, api.Sandbox{ID: "sb1"}, time.Now())
	if len(got) != 2 || got[0].Summary != "On days 1–24 in December at 11:15 UTC" || got[1].Summary != "Every 5 minutes" {
		t.Fatalf("%+v", got)
	}
}

func TestParseSchedulesCronStopped(t *testing.T) {
	out := scanLines(
		map[string]any{"type": "cron-daemon", "active": false},
		map[string]any{"type": "crontab", "owner": "user", "source": "crontab -l", "text": "0 1 * * * /x\n"},
	)
	got := parseSchedules(out, api.Sandbox{ID: "sb1"}, time.Now())
	if len(got) != 1 || got[0].State != api.ScheduleInactive || got[0].NextRunAt != nil {
		t.Fatalf("%+v", got)
	}
}

func TestParseSchedulesRestartedSession(t *testing.T) {
	now := time.Now()
	out := scanLines(map[string]any{"type": "claude", "sessionId": "cccc", "live": true, "processStartedAt": now.UnixMilli(), "jobs": []map[string]any{
		{"id": "x", "cron": "0 1 * * *", "prompt": "p", "recurring": true, "createdAt": now.Add(-time.Hour).UnixMilli()},
	}})
	got := parseSchedules(out, api.Sandbox{ID: "sb1"}, now)
	if len(got) != 1 || got[0].State != api.ScheduleOrphaned {
		t.Fatalf("%+v", got)
	}
}
