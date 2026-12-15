package store

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
)

func adminStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func seedUser(t *testing.T, s *Store, id, login string, created time.Time) {
	t.Helper()
	if err := s.CreateUser(t.Context(), api.User{ID: id, Login: login, GitHubID: githubIDOf(id), CreatedAt: created}); err != nil {
		t.Fatal(err)
	}
}

func githubIDOf(id string) int64 {
	var n int64
	for _, c := range id {
		n = n*131 + int64(c)
	}
	return n
}

func logins(rows []api.AdminUser) []string {
	out := []string{}
	for _, r := range rows {
		out = append(out, r.Login)
	}
	return out
}

func TestUserPagePaginatesSearchesAndFilters(t *testing.T) {
	s := adminStore(t)
	ctx := t.Context()
	now := time.Now()
	for i := range 25 {
		seedUser(t, s, fmt.Sprintf("u%02d", i), fmt.Sprintf("person%02d", i), now.Add(-time.Duration(i)*24*time.Hour))
	}
	if err := s.TouchLogin(ctx, "u01"); err != nil {
		t.Fatal(err)
	}
	if err := s.TouchLogin(ctx, "u02"); err != nil {
		t.Fatal(err)
	}
	if err := s.SuspendUser(ctx, "u02", "spam", now); err != nil {
		t.Fatal(err)
	}

	first, total, err := s.UserPage(ctx, UserQuery{Limit: 10, Sort: "login"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if total != 25 || len(first) != 10 || first[0].Login != "person00" || first[9].Login != "person09" {
		t.Fatalf("first page total=%d %v", total, logins(first))
	}
	last, _, _ := s.UserPage(ctx, UserQuery{Limit: 10, Offset: 20, Sort: "login"}, now)
	if len(last) != 5 || last[4].Login != "person24" {
		t.Fatalf("last page %v", logins(last))
	}
	newest, _, _ := s.UserPage(ctx, UserQuery{Limit: 2}, now)
	if logins(newest)[0] != "person00" {
		t.Fatalf("default order is newest first: %v", logins(newest))
	}

	found, total, _ := s.UserPage(ctx, UserQuery{Search: "@PERSON1"}, now)
	if total != 10 || len(found) != 10 {
		t.Fatalf("search person1 matched %d", total)
	}
	underscore, total, _ := s.UserPage(ctx, UserQuery{Search: "_"}, now)
	if total != 0 || len(underscore) != 0 {
		t.Fatalf("an underscore is not a wildcard: %v", logins(underscore))
	}

	for status, want := range map[api.UserStatus][]string{
		api.UserActive:    {"person01"},
		api.UserSuspended: {"person02"},
	} {
		rows, total, _ := s.UserPage(ctx, UserQuery{Status: status}, now)
		if total != len(want) || fmt.Sprint(logins(rows)) != fmt.Sprint(want) || rows[0].Status != status {
			t.Errorf("%s: %v", status, logins(rows))
		}
	}
	invited, total, _ := s.UserPage(ctx, UserQuery{Status: api.UserInvited}, now)
	if total != 23 || invited[0].Status != api.UserInvited {
		t.Errorf("invited %d", total)
	}

	weekAgo := now.Add(-7*24*time.Hour + time.Minute)
	recent, total, _ := s.UserPage(ctx, UserQuery{CreatedAfter: &weekAgo}, now)
	if total != 7 || len(recent) != 7 {
		t.Errorf("signed up in the last week: %v", logins(recent))
	}
	hourAgo := now.Add(-time.Hour)
	seen, total, _ := s.UserPage(ctx, UserQuery{SeenAfter: &hourAgo}, now)
	if total != 2 {
		t.Errorf("seen in the last hour: %v", logins(seen))
	}
	never, total, _ := s.UserPage(ctx, UserQuery{SeenBefore: &hourAgo, Limit: 500}, now)
	if total != 23 || len(never) != 23 {
		t.Errorf("not seen lately: %d", total)
	}
}

func TestUserPageCountsSandboxesAndRunningHours(t *testing.T) {
	s := adminStore(t)
	s.RecordUsage(true)
	ctx := t.Context()
	now := time.Now()
	seedUser(t, s, "u1", "busy", now.Add(-48*time.Hour))
	seedUser(t, s, "u2", "idle", now.Add(-48*time.Hour))
	usageSandbox(t, s, "sb1", api.SandboxCreating)
	usageSandbox(t, s, "sb2", api.SandboxStopped)
	if err := s.SetSandboxState(ctx, "sb1", api.SandboxRunning, nil, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO usage_segments (user_id, sandbox_id, size, cpus, memory_mb, disk_gb, started_at, ended_at) VALUES ('u1', 'sb2', 'medium', 4, 8192, 50, ?, ?), ('u1', 'sb2', 'medium', 4, 8192, 50, ?, ?)`,
		now.Add(-3*time.Hour).Unix(), now.Add(-time.Hour).Unix(), now.Add(-40*24*time.Hour).Unix(), now.Add(-39*24*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	backdateOpenUsage(t, s, time.Hour)
	rows, _, err := s.UserPage(ctx, UserQuery{Sort: "hours", Desc: true}, now)
	if err != nil {
		t.Fatal(err)
	}
	busy := rows[0]
	if busy.Login != "busy" || busy.Running != 1 || busy.Sandboxes != 2 {
		t.Fatalf("busy %+v", busy)
	}
	if busy.RunningHours30d < 2.9 || busy.RunningHours30d > 3.1 {
		t.Fatalf("hours %v", busy.RunningHours30d)
	}
	if rows[1].RunningHours30d != 0 {
		t.Fatalf("idle %+v", rows[1])
	}
	days, err := s.UserRunningHoursByDay(ctx, "u1", 30, now)
	if err != nil {
		t.Fatal(err)
	}
	var sum float64
	for _, d := range days {
		sum += d.Value
	}
	if len(days) != 30 || sum < 2.9 || sum > 3.1 || days[29].Day != now.UTC().Format("2006-01-02") {
		t.Fatalf("days %v sum %v", days, sum)
	}
	top, err := s.TopUsersByRunningHours(ctx, now.Add(-7*24*time.Hour), now, 5)
	if err != nil || len(top) != 1 || top[0].Login != "busy" {
		t.Fatalf("top %v %v", top, err)
	}
	starts, _ := s.DailyCount(ctx, "sandbox_starts", now)
	creates, _ := s.DailyCount(ctx, "sandbox_creates", now)
	signups, _ := s.DailyCounts(ctx, "signups", 30, now)
	if starts != 1 || creates != 2 || signups[29].Value+signups[27].Value+signups[28].Value != 2 {
		t.Fatalf("starts %d creates %d signups %v", starts, creates, signups)
	}
	if n, _ := s.SandboxesCreatedSince(ctx, "u1", now.Add(-time.Minute)); n != 2 {
		t.Fatalf("created %d", n)
	}
}

func TestSuspendRevokesEveryCredential(t *testing.T) {
	s := adminStore(t)
	ctx := t.Context()
	seedUser(t, s, "u1", "bad", time.Now())
	usageSandbox(t, s, "sb1", api.SandboxRunning)
	if err := s.CreateSession(ctx, "sess", "u1", time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateAPIToken(ctx, api.APIToken{ID: "t1", Name: "cli", Prefix: "ent_", CreatedAt: time.Now()}, "h1", "u1"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSandboxToken(ctx, api.APIToken{ID: "t2", Name: "sb", Prefix: "ent_", CreatedAt: time.Now()}, "h2", "sb1"); err != nil {
		t.Fatal(err)
	}
	if err := s.SuspendUser(ctx, "u1", "crypto mining", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionUser(ctx, "sess"); err == nil {
		t.Error("session survived")
	}
	for _, h := range []string{"h1", "h2"} {
		if _, err := s.APITokenByHash(ctx, h); err == nil {
			t.Errorf("token %s survived", h)
		}
	}
	u, _ := s.User(ctx, "u1")
	if !u.Suspended() || u.SuspendReason != "crypto mining" || api.StatusOf(u) != api.UserSuspended {
		t.Fatalf("user %+v", u)
	}
	if err := s.UnsuspendUser(ctx, "u1"); err != nil {
		t.Fatal(err)
	}
	u, _ = s.User(ctx, "u1")
	if u.Suspended() || u.SuspendReason != "" {
		t.Fatalf("still suspended %+v", u)
	}
	if err := s.SuspendUser(ctx, "nobody", "x", time.Now()); err != ErrNotFound {
		t.Fatalf("unknown user: %v", err)
	}
}

func TestSignInsAreBounded(t *testing.T) {
	s := adminStore(t)
	ctx := t.Context()
	seedUser(t, s, "u1", "a", time.Now())
	now := time.Now()
	if err := s.RecordSignIn(ctx, "u1", api.SignIn{At: now.Add(-200 * 24 * time.Hour), IP: "1.1.1.1", Method: "github"}); err != nil {
		t.Fatal(err)
	}
	for i := range SignInsKept + 10 {
		if err := s.RecordSignIn(ctx, "u1", api.SignIn{At: now, IP: fmt.Sprintf("10.0.0.%d", i), UserAgent: string(make([]byte, 1000)), Method: "github"}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.SignIns(ctx, "u1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != SignInsKept || got[0].IP != fmt.Sprintf("10.0.0.%d", SignInsKept+9) || len(got[0].UserAgent) > 300 {
		t.Fatalf("%d sign-ins, newest %q", len(got), got[0].IP)
	}
	var stored int
	s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sign_ins`).Scan(&stored)
	if stored != SignInsKept {
		t.Fatalf("stored %d", stored)
	}
}

func TestAuditFiltersAndPages(t *testing.T) {
	s := adminStore(t)
	ctx := t.Context()
	base := time.Now().Add(-time.Hour)
	for i, e := range []api.AuditEntry{
		{ActorID: "a1", ActorLogin: "boss", Action: "user.suspend", TargetKind: "user", TargetID: "u1", TargetLabel: "mallory", Details: map[string]any{"reason": "spam"}},
		{ActorID: "a1", ActorLogin: "boss", Action: "user.quota", TargetKind: "user", TargetID: "u2", TargetLabel: "alice"},
		{ActorID: "a2", ActorLogin: "other", Action: "worker.update", TargetKind: "worker", TargetID: "n1", TargetLabel: "big-box"},
		{ActorID: "a1", ActorLogin: "boss", Action: "user.unsuspend", TargetKind: "user", TargetID: "u1", TargetLabel: "mallory"},
	} {
		e.At = base.Add(time.Duration(i) * time.Minute)
		if err := s.RecordAudit(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	all, _ := s.Audit(ctx, AuditQuery{})
	if len(all) != 4 || all[0].Action != "user.unsuspend" || all[3].Details["reason"] != "spam" {
		t.Fatalf("all %+v", all)
	}
	for name, c := range map[string]struct {
		q    AuditQuery
		want int
	}{
		"actor login":   {AuditQuery{Actor: "@BOSS"}, 3},
		"action":        {AuditQuery{Action: "user.quota"}, 1},
		"action prefix": {AuditQuery{Action: "user."}, 3},
		"target label":  {AuditQuery{Target: "mall"}, 2},
		"target id":     {AuditQuery{Target: "n1"}, 1},
		"before":        {AuditQuery{Before: all[1].ID}, 2},
		"limit":         {AuditQuery{Limit: 1}, 1},
		"since":         {AuditQuery{Since: ptr(base.Add(90 * time.Second))}, 2},
		"until":         {AuditQuery{Until: ptr(base.Add(30 * time.Second))}, 1},
	} {
		got, err := s.Audit(ctx, c.q)
		if err != nil || len(got) != c.want {
			t.Errorf("%s: %d entries, %v", name, len(got), err)
		}
	}
	actions, _ := s.AuditActions(ctx)
	if len(actions) != 4 {
		t.Errorf("actions %v", actions)
	}
	if err := s.PruneAudit(ctx, time.Now().Add(3*365*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if left, _ := s.Audit(ctx, AuditQuery{}); len(left) != 0 {
		t.Errorf("old entries kept: %d", len(left))
	}
}

func ptr[T any](v T) *T { return &v }

func TestFlagsRaiseOnceAndStayQuietAfterDismissal(t *testing.T) {
	s := adminStore(t)
	ctx := t.Context()
	seedUser(t, s, "u1", "miner", time.Now())
	usageSandbox(t, s, "sb1", api.SandboxRunning)
	now := time.Now()
	flag := api.AbuseFlag{SandboxID: "sb1", SandboxName: "n-sb1", UserID: "u1", Kind: api.FlagSustainedCPU, Reason: "CPU above 90% for 2h"}
	if raised, err := s.RaiseFlag(ctx, flag, now); err != nil || !raised {
		t.Fatalf("first raise %v %v", raised, err)
	}
	flag.Reason = "CPU above 90% for 3h"
	if raised, _ := s.RaiseFlag(ctx, flag, now.Add(time.Hour)); raised {
		t.Fatal("an open flag is updated, not raised again")
	}
	open, _ := s.OpenFlags(ctx, 10)
	if len(open) != 1 || open[0].Reason != "CPU above 90% for 3h" || open[0].Login != "miner" || open[0].State != "running" {
		t.Fatalf("open %+v", open)
	}
	if _, err := s.DismissFlag(ctx, open[0].ID, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DismissFlag(ctx, open[0].ID, now.Add(time.Hour)); err != ErrNotFound {
		t.Fatalf("second dismissal %v", err)
	}
	if raised, _ := s.RaiseFlag(ctx, flag, now.Add(2*time.Hour)); raised {
		t.Fatal("raised again right after a dismissal")
	}
	if raised, _ := s.RaiseFlag(ctx, flag, now.Add(time.Hour+FlagDismissQuiet+time.Minute)); !raised {
		t.Fatal("not raised again after the quiet period")
	}
	mine, _ := s.UserFlags(ctx, "u1")
	if len(mine) != 2 || mine[0].DismissedAt != nil {
		t.Fatalf("user flags %+v", mine)
	}
	if rows, _, _ := s.UserPage(ctx, UserQuery{}, now); rows[0].OpenFlags != 1 {
		t.Fatalf("open flags on the user row: %d", rows[0].OpenFlags)
	}
}

func TestActivityBucketsByHourAndPrunes(t *testing.T) {
	s := adminStore(t)
	ctx := t.Context()
	now := time.Now()
	if err := s.AddActivity(ctx, []ActivitySample{
		{SandboxID: "sb1", UserID: "u1", At: now, SentBytes: 100, CPUSeconds: 1},
		{SandboxID: "sb1", UserID: "u1", At: now, SentBytes: 50},
		{SandboxID: "sb2", UserID: "u2", At: now.Add(-48 * time.Hour), SentBytes: 7},
		{SandboxID: "sb3", UserID: "u1", At: now.Add(-40 * 24 * time.Hour), SentBytes: 9},
	}); err != nil {
		t.Fatal(err)
	}
	day, _ := s.SentBytesSince(ctx, "", now.Add(-24*time.Hour))
	if day["sb1"] != 150 || day["sb2"] != 0 {
		t.Fatalf("last day %v", day)
	}
	mine, _ := s.SentBytesSince(ctx, "u1", now.Add(-60*24*time.Hour))
	if len(mine) != 2 {
		t.Fatalf("u1 %v", mine)
	}
	if err := s.PruneActivity(ctx, now); err != nil {
		t.Fatal(err)
	}
	mine, _ = s.SentBytesSince(ctx, "u1", now.Add(-60*24*time.Hour))
	if len(mine) != 1 {
		t.Fatalf("after pruning %v", mine)
	}
}

func TestSignupsCountUsersFromBeforeTheCounter(t *testing.T) {
	s := adminStore(t)
	ctx := t.Context()
	now := time.Now()
	seedUser(t, s, "u1", "early", now.Add(-5*24*time.Hour))
	seedUser(t, s, "u2", "early2", now.Add(-5*24*time.Hour))
	seedUser(t, s, "u3", "today", now)
	if _, err := s.db.ExecContext(ctx, `DELETE FROM daily_counts WHERE name = 'signups' AND day < ?`, Day(now)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE settings SET value = ? WHERE key = ?`, strconv.Itoa(len(migrations)-1), schemaVersionKey); err != nil {
		t.Fatal(err)
	}
	if err := migrate(ctx, s.db, migrations); err != nil {
		t.Fatal(err)
	}
	signups, err := s.DailyCounts(ctx, "signups", 30, now)
	if err != nil {
		t.Fatal(err)
	}
	if signups[24].Value != 2 || signups[29].Value != 1 {
		t.Fatalf("signups %v", signups)
	}
}
