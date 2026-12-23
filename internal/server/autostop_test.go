package server

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

func TestAutoStopVerdictPerActivitySource(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	after := time.Hour
	old := now.Add(-3 * time.Hour)
	recent := now.Add(-10 * time.Minute)
	quiet := sandboxActivity{Since: old}
	idleSession := idleCandidate{SessionID: sid, PID: 1, Status: "idle", StatusUpdatedAt: old.UnixMilli(), Transcript: true}
	cases := []struct {
		name string
		edit func(*sandboxActivity)
		stop bool
	}{
		{"nothing happened", func(a *sandboxActivity) {}, true},
		{"started recently", func(a *sandboxActivity) { a.Since = recent }, false},
		{"busy Claude session", func(a *sandboxActivity) {
			a.Sessions = []idleCandidate{{SessionID: sid, PID: 1, Status: "busy", StatusUpdatedAt: old.UnixMilli()}}
		}, false},
		{"Claude session waiting for an answer for long", func(a *sandboxActivity) {
			a.Sessions = []idleCandidate{{SessionID: sid, PID: 1, Status: "waiting", StatusUpdatedAt: old.UnixMilli()}}
		}, true},
		{"Claude session waiting for an answer briefly", func(a *sandboxActivity) {
			a.Sessions = []idleCandidate{{SessionID: sid, PID: 1, Status: "waiting", StatusUpdatedAt: recent.UnixMilli()}}
		}, false},
		{"Claude session in an unknown state", func(a *sandboxActivity) {
			a.Sessions = []idleCandidate{{SessionID: sid, PID: 1, Status: "unknown"}}
		}, true},
		{"idle Claude session with a terminal attached", func(a *sandboxActivity) {
			c := idleSession
			c.Attached = true
			a.Sessions = []idleCandidate{c}
		}, true},
		{"Claude session idle for long", func(a *sandboxActivity) { a.Sessions = []idleCandidate{idleSession} }, true},
		{"Claude session idle only briefly", func(a *sandboxActivity) {
			c := idleSession
			c.StatusUpdatedAt = recent.UnixMilli()
			a.Sessions = []idleCandidate{c}
		}, false},
		{"Claude session with a recurring cron", func(a *sandboxActivity) {
			c := idleSession
			c.Crons = []idleCron{{ID: "c1", Recurring: true, CreatedAt: old.UnixMilli(), MaxAgeMs: float64(7 * 24 * time.Hour / time.Millisecond)}}
			a.Sessions = []idleCandidate{c}
		}, false},
		{"Claude session with a scheduled wakeup", func(a *sandboxActivity) {
			c := idleSession
			c.WakeupAt = now.Add(time.Hour).UnixMilli()
			a.Sessions = []idleCandidate{c}
		}, false},
		{"Claude session with a background task", func(a *sandboxActivity) {
			c := idleSession
			c.OpenTasks = []string{"b1"}
			a.Sessions = []idleCandidate{c}
		}, false},
		{"message waiting for a session", func(a *sandboxActivity) { a.OpenMessages = 1 }, false},
		{"recent terminal input", func(a *sandboxActivity) { a.LastTouched, a.TouchedBy = recent, activityTerminal }, false},
		{"terminal open with no input for long", func(a *sandboxActivity) { a.LastTouched, a.TouchedBy = old, activityTerminal }, true},
		{"desktop viewer open with no input for long", func(a *sandboxActivity) { a.LastTouched, a.TouchedBy = old, activityDesktop }, true},
		{"preview request in flight", func(a *sandboxActivity) { a.Holding = []string{activityPreview} }, false},
		{"recent API call", func(a *sandboxActivity) { a.LastTouched, a.TouchedBy = recent, activityAPI }, false},
		{"old API call", func(a *sandboxActivity) { a.LastTouched, a.TouchedBy = old, activityAPI }, true},
		{"recent preview traffic", func(a *sandboxActivity) { a.LastTouched, a.TouchedBy = recent, activityPreview }, false},
		{"routine running", func(a *sandboxActivity) { a.OpenRuns = 1 }, false},
		{"template setup running", func(a *sandboxActivity) { a.SetupRunning = true }, false},
		{"recent CPU use", func(a *sandboxActivity) { a.CPUBusyAt = recent }, false},
		{"old CPU use", func(a *sandboxActivity) { a.CPUBusyAt = old }, true},
	}
	for _, tc := range cases {
		a := quiet
		tc.edit(&a)
		if stop, _, reason := autoStopVerdict(a, after, now); stop != tc.stop {
			t.Errorf("%s: stop=%v (%s), want %v", tc.name, stop, reason, tc.stop)
		}
	}
	if stop, _, _ := autoStopVerdict(quiet, 0, now); stop {
		t.Error("a sandbox with auto-stop off was stopped")
	}
	_, since, _ := autoStopVerdict(sandboxActivity{Since: old, LastTouched: recent, TouchedBy: activityAPI}, after, now)
	if !since.Equal(recent) {
		t.Errorf("idle since %v, want the last API call at %v", since, recent)
	}
}

func TestBusiestSampleTimeUsesTheTenPercentLine(t *testing.T) {
	samples := []agentproto.UsageSample{{Time: 100, CPU: 50}, {Time: 200, CPU: 9.9}, {Time: 300, CPU: 10}, {Time: 400, CPU: 2}}
	if got := busiestSampleTime(samples); got.Unix() != 300 {
		t.Fatalf("busy at %v, want 300", got.Unix())
	}
	if got := busiestSampleTime([]agentproto.UsageSample{{Time: 1, CPU: 3}}); !got.IsZero() {
		t.Fatalf("an idle CPU counted as busy at %v", got)
	}
}

func TestAutoStopPrecedence(t *testing.T) {
	d := func(v time.Duration) *time.Duration { return &v }
	cases := []struct {
		name          string
		sandbox, user *time.Duration
		server        time.Duration
		want          time.Duration
		from          string
	}{
		{"server default only", nil, nil, time.Hour, time.Hour, api.AutoStopFromServer},
		{"server never", nil, nil, 0, 0, api.AutoStopFromServer},
		{"user beats server", nil, d(2 * time.Hour), time.Hour, 2 * time.Hour, api.AutoStopFromUser},
		{"user never beats server", nil, d(0), time.Hour, 0, api.AutoStopFromUser},
		{"sandbox beats user", d(30 * time.Minute), d(2 * time.Hour), time.Hour, 30 * time.Minute, api.AutoStopFromBox},
		{"sandbox never beats everything", d(0), d(2 * time.Hour), time.Hour, 0, api.AutoStopFromBox},
	}
	for _, tc := range cases {
		got, from := effectiveAutoStop(tc.sandbox, tc.user, tc.server)
		if got != tc.want || from != tc.from {
			t.Errorf("%s: %v from %s, want %v from %s", tc.name, got, from, tc.want, tc.from)
		}
	}
}

func TestRetentionSelection(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	retention := 14 * 24 * time.Hour
	since := now.Add(-60 * 24 * time.Hour)
	stopped := func(name string, ago time.Duration) store.SandboxRecord {
		at := now.Add(-ago)
		return store.SandboxRecord{Sandbox: api.Sandbox{ID: name, Name: name, State: api.SandboxStopped, StoppedAt: &at}}
	}
	template := stopped("template", 90*24*time.Hour)
	template.BackingFor = "tp1"
	running := stopped("running", 90*24*time.Hour)
	running.State = api.SandboxRunning
	recs := []store.SandboxRecord{stopped("old", 15*24*time.Hour), stopped("young", 13*24*time.Hour), stopped("exact", retention), template, running}
	var names []string
	for _, rec := range dueForDeletion(recs, retention, since, now) {
		names = append(names, rec.Name)
	}
	if strings.Join(names, ",") != "old,exact" {
		t.Fatalf("due %v, want old,exact", names)
	}
	if due := dueForDeletion(recs, 0, since, now); len(due) != 0 {
		t.Fatalf("retention 0 deleted %d sandboxes", len(due))
	}
	if due := dueForDeletion(recs, retention, now.Add(-time.Hour), now); len(due) != 0 {
		t.Fatalf("retention turned on an hour ago deleted %d sandboxes without the notice period", len(due))
	}
}

func TestDeletionDateAndWarning(t *testing.T) {
	stoppedAt := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	longAgo := stoppedAt.Add(-365 * 24 * time.Hour)
	at := deletionDate(stoppedAt, 14*24*time.Hour, longAgo)
	if want := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC); !at.Equal(want) {
		t.Fatalf("deleted on %v, want %v", at, want)
	}
	if deletionWarning(at, time.Date(2026, 12, 25, 8, 59, 0, 0, time.UTC)) {
		t.Error("warned more than 3 days before")
	}
	if !deletionWarning(at, time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)) {
		t.Error("no warning 3 days before")
	}
	turnedOn := stoppedAt.Add(-time.Hour)
	if got := deletionDate(stoppedAt.Add(-100*24*time.Hour), 14*24*time.Hour, turnedOn); !got.Equal(turnedOn.Add(api.DeletionNotice)) {
		t.Fatalf("a sandbox stopped before retention was turned on is deleted on %v, want 3 days after", got)
	}
}

func TestActivityTrackerHoldsAndTouches(t *testing.T) {
	var tracker activityTracker
	release := tracker.hold("sb1", activityTerminal)
	if _, _, holding := tracker.observe("sb1"); len(holding) != 1 || holding[0] != activityTerminal {
		t.Fatalf("holding %v", holding)
	}
	release()
	release()
	last, kind, holding := tracker.observe("sb1")
	if len(holding) != 0 || kind != activityTerminal || time.Since(last) > time.Minute {
		t.Fatalf("after release: %v %q %v", last, kind, holding)
	}
	tracker.touchAt("sb1", activityAPI, last.Add(-time.Hour))
	if _, kind, _ := tracker.observe("sb1"); kind != activityTerminal {
		t.Fatalf("an older touch replaced a newer one: %q", kind)
	}
	tracker.keepOnly(map[string]bool{})
	if last, _, _ := tracker.observe("sb1"); !last.IsZero() {
		t.Fatal("a deleted sandbox was kept")
	}
}

func TestUserAutoStopSettingAndSandboxView(t *testing.T) {
	s := newTestServer(t)
	s.cfg.AutoStopDefault = time.Hour
	ctx := context.Background()
	rec := store.SandboxRecord{Sandbox: api.Sandbox{ID: "sbauto", Name: "auto", NodeID: "n1", State: api.SandboxStopped, Size: "small", CPUs: 2, MemoryMB: 4096, DiskGB: 30, UserID: "u1", CreatedAt: time.Now()}}
	if err := s.store.CreateSandbox(ctx, rec); err != nil {
		t.Fatal(err)
	}
	view := func() api.Sandbox {
		got, err := s.store.Sandbox(ctx, rec.ID)
		if err != nil {
			t.Fatal(err)
		}
		return s.sandboxView(got)
	}
	if v := view(); v.AutoStopSeconds != 3600 || v.AutoStopFrom != api.AutoStopFromServer || v.AutoStop != "" || v.AutoStopDefaultSeconds != nil {
		t.Fatalf("server default: %+v", v)
	}
	two := 2 * time.Hour
	if err := s.setUserAutoStop(ctx, "u1", &two); err != nil {
		t.Fatal(err)
	}
	s.userAutoStops.Delete("u1")
	if v := view(); v.AutoStopSeconds != 7200 || v.AutoStopFrom != api.AutoStopFromUser {
		t.Fatalf("user default: %+v", v)
	}
	never := time.Duration(0)
	if err := s.store.SetSandboxAutoStop(ctx, rec.ID, &never); err != nil {
		t.Fatal(err)
	}
	if v := view(); v.AutoStopSeconds != 0 || v.AutoStopFrom != api.AutoStopFromBox || v.AutoStop != "never" || v.AutoStopDefaultSeconds == nil || *v.AutoStopDefaultSeconds != 7200 {
		t.Fatalf("sandbox override: %+v", v)
	}
	if v := view(); v.DeleteAt != nil {
		t.Fatalf("deletion date without retention: %v", v.DeleteAt)
	}
	s.cfg.StoppedRetention = 24 * time.Hour
	if v := view(); v.DeleteAt == nil || !v.DeleteWarning {
		t.Fatalf("a sandbox one day from deletion shows no warning: %+v", v)
	}
}

func TestSetAutoStopRoute(t *testing.T) {
	s := newTestServer(t)
	req := httptest.NewRequest(http.MethodPut, "/api/v1/integrations/auto-stop", strings.NewReader(`{"autoStop":"45d"}`))
	req = withUser(req, api.User{ID: "u1"})
	rr := httptest.NewRecorder()
	s.handleSetAutoStop(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("45d answered %d", rr.Code)
	}
	req = httptest.NewRequest(http.MethodPut, "/api/v1/integrations/auto-stop", strings.NewReader(`{"autoStop":"90m"}`))
	req = withUser(req, api.User{ID: "u1"})
	rr = httptest.NewRecorder()
	s.handleSetAutoStop(rr, req)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"autoStop":"1h30m"`) {
		t.Fatalf("90m answered %d %s", rr.Code, rr.Body.String())
	}
}

func TestAPICallsHoldTheSandboxOnlyForItsOwner(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	if err := s.store.CreateSandbox(ctx, store.SandboxRecord{Sandbox: api.Sandbox{ID: "sbapi", Name: "api", State: api.SandboxRunning, UserID: "u1", CreatedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	call := func(user api.User) (holdingDuring []string) {
		req := withUser(httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes/api/exec", nil), user)
		req.SetPathValue("id", "api")
		s.touchedBy(activityAPI, func(w http.ResponseWriter, r *http.Request) {
			_, _, holdingDuring = s.activity.observe("sbapi")
		})(httptest.NewRecorder(), req)
		return holdingDuring
	}
	if holding := call(api.User{ID: "u2"}); len(holding) != 0 {
		t.Fatalf("another member's call kept the sandbox up: %v", holding)
	}
	if last, _, _ := s.activity.observe("sbapi"); !last.IsZero() {
		t.Fatal("another member's call counted as activity")
	}
	if holding := call(api.User{ID: "u1"}); len(holding) != 1 || holding[0] != activityAPI {
		t.Fatalf("holding during the owner's call: %v", holding)
	}
	last, kind, holding := s.activity.observe("sbapi")
	if len(holding) != 0 || kind != activityAPI || time.Since(last) > time.Minute {
		t.Fatalf("after the owner's call: %v %q %v", last, kind, holding)
	}
}

func TestDesktopInputIgnoresFramebufferUpdateRequests(t *testing.T) {
	request := []byte{3, 1, 0, 0, 0, 0, 4, 0, 3, 0}
	cases := []struct {
		name  string
		bytes []byte
		input bool
	}{
		{"one update request", request, false},
		{"two update requests", append(append([]byte{}, request...), request...), false},
		{"pointer event", []byte{5, 0, 0, 10, 0, 20}, true},
		{"key event", []byte{4, 1, 0, 0, 0, 0, 0, 0x61}, true},
		{"update request followed by a key event", append(append([]byte{}, request...), 4, 1, 0, 0, 0, 0, 0, 0x61), true},
	}
	for _, tc := range cases {
		if got := notOnlyFramebufferUpdateRequests(tc.bytes); got != tc.input {
			t.Errorf("%s: input=%v, want %v", tc.name, got, tc.input)
		}
	}
}

func TestTouchOnInputCountsOnlyInput(t *testing.T) {
	var tracker activityTracker
	client, server := net.Pipe()
	defer client.Close()
	conn := tracker.touchOnInput("sb1", activityDesktop, server, notOnlyFramebufferUpdateRequests)
	defer conn.Close()
	opened, _, holding := tracker.observe("sb1")
	if len(holding) != 0 {
		t.Fatalf("an open viewer holds the sandbox: %v", holding)
	}
	tracker.touchAt("sb1", activityDesktop, opened.Add(-time.Hour))
	tracker.entries["sb1"].last = opened.Add(-time.Hour)
	read := func(b []byte) {
		go client.Write(b)
		buf := make([]byte, 64)
		if _, err := conn.Read(buf); err != nil {
			t.Fatal(err)
		}
	}
	read([]byte{3, 1, 0, 0, 0, 0, 4, 0, 3, 0})
	if last, _, _ := tracker.observe("sb1"); !last.Equal(opened.Add(-time.Hour)) {
		t.Fatal("a framebuffer update request counted as input")
	}
	read([]byte{5, 0, 0, 10, 0, 20})
	if last, _, _ := tracker.observe("sb1"); time.Since(last) > time.Minute {
		t.Fatal("a pointer event did not count as input")
	}
}

func TestAutoStopIdleClockSurvivesRestart(t *testing.T) {
	now := time.Date(2026, 12, 16, 17, 0, 0, 0, time.UTC)
	restarted := now.Add(-10 * time.Minute)
	lastSeen := now.Add(-3 * time.Hour)
	startedEarlier := now.Add(-5 * time.Hour)
	startedSince := now.Add(-5 * time.Minute)
	cases := []struct {
		name     string
		rec      store.SandboxRecord
		stop     bool
		wantKind string
	}{
		{"no activity recorded falls back to the restart", store.SandboxRecord{Sandbox: api.Sandbox{StartedAt: &startedEarlier}}, false, activityStart},
		{"activity recorded before the restart", store.SandboxRecord{Sandbox: api.Sandbox{StartedAt: &startedEarlier}, ActiveAt: &lastSeen}, true, activityRestored},
		{"sandbox started after the recorded activity", store.SandboxRecord{Sandbox: api.Sandbox{StartedAt: &startedSince}, ActiveAt: &lastSeen}, false, activityStart},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := sandboxActivity{}
			a.Since, a.SinceKind = activityBaseline(c.rec, restarted)
			stop, _, reason := autoStopVerdict(a, time.Hour, now)
			if stop != c.stop {
				t.Fatalf("stop = %v (%s), want %v", stop, reason, c.stop)
			}
			if _, kind := a.lastActive(); kind != c.wantKind {
				t.Fatalf("kind %q, want %q", kind, c.wantKind)
			}
		})
	}
}
