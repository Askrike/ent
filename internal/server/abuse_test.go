package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

func abuseServer(t *testing.T) *Server {
	t.Helper()
	return newServerWith(t, Config{Abuse: DefaultAbuseThresholds()})
}

func openFlags(t *testing.T, s *Server) []api.AbuseFlag {
	t.Helper()
	flags, err := s.store.OpenFlags(t.Context(), 100)
	if err != nil {
		t.Fatal(err)
	}
	return flags
}

func TestSustainedCPUIsFlaggedOnlyAfterTheWholeWindow(t *testing.T) {
	s := abuseServer(t)
	miner := addUser(t, s, "miner", false)
	box := ownedSandbox(t, s, miner, api.SandboxRunning)
	calm := ownedSandbox(t, s, miner, api.SandboxRunning)
	start := time.Now().Add(-3 * time.Hour)
	var busyCPU, calmCPU uint64
	step := 15 * time.Second
	for at := start; at.Before(start.Add(119 * time.Minute)); at = at.Add(step) {
		busyCPU += uint64(step.Microseconds()) * 95 / 100
		calmCPU += uint64(step.Microseconds()) * 30 / 100
		s.ingestHostStats(t.Context(), "node1", map[string]api.SandboxHostStats{box.ID: {CPUMicros: busyCPU}, calm.ID: {CPUMicros: calmCPU}}, at)
	}
	if flags := openFlags(t, s); len(flags) != 0 {
		t.Fatalf("flagged before two hours: %+v", flags)
	}
	for at := start.Add(119 * time.Minute); at.Before(start.Add(122 * time.Minute)); at = at.Add(step) {
		busyCPU += uint64(step.Microseconds()) * 95 / 100
		s.ingestHostStats(t.Context(), "node1", map[string]api.SandboxHostStats{box.ID: {CPUMicros: busyCPU}, calm.ID: {CPUMicros: calmCPU}}, at)
	}
	flags := openFlags(t, s)
	if len(flags) != 1 || flags[0].SandboxID != box.ID || flags[0].Kind != api.FlagSustainedCPU || !strings.Contains(flags[0].Reason, "for 2h") {
		t.Fatalf("flags %+v", flags)
	}
}

func TestADipInCPUResetsTheWindow(t *testing.T) {
	s := abuseServer(t)
	u := addUser(t, s, "builder", false)
	box := ownedSandbox(t, s, u, api.SandboxRunning)
	start := time.Now().Add(-4 * time.Hour)
	var cpu uint64
	step := 15 * time.Second
	for at := start; at.Before(start.Add(3 * time.Hour)); at = at.Add(step) {
		share := uint64(95)
		if at.Sub(start) > 90*time.Minute && at.Sub(start) < 92*time.Minute {
			share = 10
		}
		cpu += uint64(step.Microseconds()) * share / 100
		s.ingestHostStats(t.Context(), "node1", map[string]api.SandboxHostStats{box.ID: {CPUMicros: cpu}}, at)
	}
	if flags := openFlags(t, s); len(flags) != 0 {
		t.Fatalf("a build with a pause was flagged: %+v", flags)
	}
}

func TestEgressAndNewAccountEgressAndCreationBursts(t *testing.T) {
	s := abuseServer(t)
	ctx := t.Context()
	now := time.Now()
	veteran := addUser(t, s, "veteran", false)
	newbie := addUser(t, s, "newbie", false)
	old := ownedSandbox(t, s, veteran, api.SandboxRunning)
	fresh := ownedSandbox(t, s, newbie, api.SandboxRunning)
	quiet := ownedSandbox(t, s, newbie, api.SandboxRunning)
	backdateUser(t, s, veteran.ID, 60*24*time.Hour)
	if err := s.store.AddActivity(ctx, []store.ActivitySample{
		{SandboxID: old.ID, UserID: veteran.ID, At: now, SentBytes: 6 * gigabyte},
		{SandboxID: fresh.ID, UserID: newbie.ID, At: now, SentBytes: 6 * gigabyte},
		{SandboxID: quiet.ID, UserID: newbie.ID, At: now, SentBytes: gigabyte},
	}); err != nil {
		t.Fatal(err)
	}
	s.checkAbuse(ctx, now)
	flags := openFlags(t, s)
	if len(flags) != 1 || flags[0].SandboxID != fresh.ID || flags[0].Kind != api.FlagNewAccountEgress {
		t.Fatalf("new account egress %+v", flags)
	}
	if err := s.store.AddActivity(ctx, []store.ActivitySample{{SandboxID: old.ID, UserID: veteran.ID, At: now, SentBytes: 50 * gigabyte}}); err != nil {
		t.Fatal(err)
	}
	for range 10 {
		ownedSandbox(t, s, veteran, api.SandboxStopped)
	}
	s.checkAbuse(ctx, now)
	kinds := map[string]string{}
	for _, f := range openFlags(t, s) {
		kinds[f.Kind] = f.Reason
	}
	if !strings.Contains(kinds[api.FlagEgress], "56 GB") {
		t.Fatalf("egress %v", kinds)
	}
	if _, burst := kinds[api.FlagCreationBurst]; !burst {
		t.Fatalf("ten sandboxes in an hour were not flagged: %v", kinds)
	}
	if len(kinds) != 3 {
		t.Fatalf("flags %v", kinds)
	}
}

func TestAdminSandboxesAndTurnedOffThresholdsAreNeverFlagged(t *testing.T) {
	s := newServerWith(t, Config{})
	admin := addUser(t, s, "boss", true)
	u := addUser(t, s, "member", false)
	busy := ownedSandbox(t, s, admin, api.SandboxRunning)
	other := ownedSandbox(t, s, u, api.SandboxRunning)
	now := time.Now()
	s.store.AddActivity(t.Context(), []store.ActivitySample{{SandboxID: busy.ID, UserID: admin.ID, At: now, SentBytes: 500 * gigabyte}, {SandboxID: other.ID, UserID: u.ID, At: now, SentBytes: 500 * gigabyte}})
	s.checkAbuse(t.Context(), now)
	if flags := openFlags(t, s); len(flags) != 0 {
		t.Fatalf("flags with every threshold off: %+v", flags)
	}
	s.cfg.Abuse = DefaultAbuseThresholds()
	s.checkAbuse(t.Context(), now)
	flags := openFlags(t, s)
	if len(flags) != 1 || flags[0].SandboxID != other.ID {
		t.Fatalf("the admin's own sandbox was flagged: %+v", flags)
	}
}

func TestHostStatsNeverReachNodeViews(t *testing.T) {
	s := newTestServer(t)
	addUser(t, s, "boss", true)
	n := api.Node{ID: "node1", Name: "box", State: api.NodeOnline, CreatedAt: time.Now()}
	if err := s.store.CreateNode(t.Context(), n, "hash"); err != nil {
		t.Fatal(err)
	}
	st := api.NodeStats{SandboxHost: map[string]api.SandboxHostStats{"sbx": {SentBytes: 1}}}
	if err := s.store.UpdateNodeRuntime(t.Context(), "node1", nil, &st, nil, ""); err != nil {
		t.Fatal(err)
	}
	views, err := s.listNodeViews(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(views) != 1 || views[0].Stats.SandboxHost != nil {
		t.Fatalf("host stats leak into node views: %+v", views)
	}
}

func backdateUser(t *testing.T, s *Server, id string, by time.Duration) {
	t.Helper()
	u, err := s.store.User(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.store.DeleteUser(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	u.CreatedAt = u.CreatedAt.Add(-by)
	if err := s.store.CreateUser(t.Context(), u); err != nil {
		t.Fatal(err)
	}
}

func TestNewFlagsAreSentToAdminsOnly(t *testing.T) {
	s := abuseServer(t)
	ctx := t.Context()
	admin := addUser(t, s, "boss", true)
	u := addUser(t, s, "member", false)
	browser := newFakeBrowser(t)
	var got []string
	push := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = append(got, r.URL.Path+" "+string(browser.open(t, body)))
		w.WriteHeader(http.StatusCreated)
	}))
	defer push.Close()
	saved := pushHTTP
	pushHTTP = push.Client()
	defer func() { pushHTTP = saved }()
	for _, who := range []api.User{admin, u} {
		target := browser.target(push.URL + "/" + who.Login)
		s.store.SavePushSubscription(ctx, store.PushSubscription{Endpoint: target.Endpoint, UserID: who.ID, P256dh: target.P256dh, Auth: target.Auth})
	}
	rec := ownedSandbox(t, s, u, api.SandboxRunning)
	s.raiseFlag(ctx, rec, "egress", "sent 60 GB in the last 24 hours", time.Now())
	s.raiseFlag(ctx, rec, "egress", "sent 61 GB in the last 24 hours", time.Now())
	if len(got) != 1 || !strings.HasPrefix(got[0], "/boss ") || !strings.Contains(got[0], "Flagged: "+rec.Name) || !strings.Contains(got[0], "Sent 60 GB in the last 24 hours. Suspend them or dismiss it in Admin.") || !strings.Contains(got[0], `"url":"/admin"`) {
		t.Fatalf("pushes %q", got)
	}
}
