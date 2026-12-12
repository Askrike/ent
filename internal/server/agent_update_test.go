package server

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anforsm/bat.dev/internal/agentproto"
	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/store"
)

func TestAgentReadyForUpdate(t *testing.T) {
	cases := []struct {
		agent  string
		uptime float64
		target string
		want   bool
	}{
		{"old", 600, "new", true},
		{"new", 600, "new", false},
		{"old", 30, "new", false},
		{"old", 600, "dev", false},
		{"", 600, "new", true},
	}
	for _, c := range cases {
		if got := agentReadyForUpdate(c.agent, c.uptime, c.target); got != c.want {
			t.Errorf("agentReadyForUpdate(%q, %v, %q) = %v, want %v", c.agent, c.uptime, c.target, got, c.want)
		}
	}
}

func TestAgentUpdateCandidate(t *testing.T) {
	running := store.SandboxRecord{Sandbox: api.Sandbox{State: api.SandboxRunning}, Provisioned: true}
	if !agentUpdateCandidate(running, true) {
		t.Fatal("running provisioned sandbox on a connected worker should be updated")
	}
	if agentUpdateCandidate(running, false) {
		t.Fatal("sandbox on a disconnected worker should be skipped")
	}
	unprovisioned := running
	unprovisioned.Provisioned = false
	if agentUpdateCandidate(unprovisioned, true) {
		t.Fatal("sandbox still provisioning should be skipped")
	}
	settingUp := running
	settingUp.Setup = &api.SandboxSetup{State: api.SetupRunning}
	if agentUpdateCandidate(settingUp, true) {
		t.Fatal("sandbox running its setup command should be skipped")
	}
	setUp := running
	setUp.Setup = &api.SandboxSetup{State: api.SetupDone}
	if !agentUpdateCandidate(setUp, true) {
		t.Fatal("sandbox whose setup finished should be updated")
	}
	stopped := running
	stopped.State = api.SandboxStopped
	if agentUpdateCandidate(stopped, true) {
		t.Fatal("stopped sandbox should be skipped")
	}
}

func TestAgentUpdatesClaimAndBackoff(t *testing.T) {
	var u agentUpdates
	now := time.Now()
	if !u.claim("sb1", "v2", now) {
		t.Fatal("first claim refused")
	}
	if u.claim("sb1", "v2", now) {
		t.Fatal("concurrent update of the same sandbox allowed")
	}
	u.release("sb1", "v2", errors.New("boom"), now)
	if u.claim("sb1", "v2", now.Add(time.Minute)) {
		t.Fatal("failed update retried before the backoff")
	}
	if !u.claim("sb1", "v3", now.Add(time.Minute)) {
		t.Fatal("a newer version should not wait for the old failure's backoff")
	}
	u.release("sb1", "v3", nil, now)
	u.release("sb2", "v2", errors.New("boom"), now)
	if !u.claim("sb2", "v2", now.Add(agentUpdateBackoff+time.Second)) {
		t.Fatal("failed update not retried after the backoff")
	}
}

func TestFileSumsRecomputeWhenTheFileChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bat-agent-linux-amd64")
	os.WriteFile(path, []byte("one"), 0o755)
	var sums fileSums
	first, err := sums.get(path)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := sums.get(path); again != first {
		t.Fatal("cached sum changed")
	}
	os.WriteFile(path, []byte("two!"), 0o755)
	os.Chtimes(path, time.Now().Add(time.Hour), time.Now().Add(time.Hour))
	if second, _ := sums.get(path); second == first {
		t.Fatal("sum not recomputed after the file changed")
	}
}

func TestDownloadServesETagAndNotModified(t *testing.T) {
	dist := t.TempDir()
	os.WriteFile(filepath.Join(dist, "bat-agent-linux-amd64"), []byte("agent"), 0o755)
	s := newTestServer(t)
	s.cfg.DistDir = dist
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/download/bat-agent-linux-amd64", nil))
	etag := rec.Header().Get("ETag")
	if rec.Code != http.StatusOK || rec.Body.String() != "agent" || !strings.HasPrefix(etag, `"`) || len(etag) != 66 {
		t.Fatalf("code=%d body=%q etag=%q", rec.Code, rec.Body.String(), etag)
	}
	req := httptest.NewRequest("GET", "/download/bat-agent-linux-amd64", nil)
	req.Header.Set("If-None-Match", etag)
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotModified {
		t.Fatalf("conditional download returned %d", rec.Code)
	}
}

type fakeAgent struct {
	mu        sync.Mutex
	version   string
	uptime    float64
	handover  bool
	execs     []agentproto.Exec
	stdin     bytes.Buffer
	usageFrom *int64
}

func (a *fakeAgent) serve(stream net.Conn) {
	defer stream.Close()
	r := bufio.NewReader(stream)
	var hdr api.StreamHeader
	var req agentproto.Request
	if agentproto.ReadJSONLine(r, &hdr) != nil || agentproto.ReadJSONLine(r, &req) != nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	switch req.Op {
	case agentproto.OpStats:
		stats := &agentproto.Stats{Uptime: a.uptime}
		a.usageFrom = req.UsageFrom
		if req.UsageFrom != nil {
			stats.Usage = []agentproto.UsageSample{{Time: *req.UsageFrom + 10, CPU: 12.5, MemUsedMB: 900}}
		}
		agentproto.WriteJSONLine(stream, agentproto.Response{OK: true, Version: a.version, Handover: a.handover, Stats: stats})
	case agentproto.OpExec:
		a.execs = append(a.execs, *req.Exec)
		agentproto.WriteJSONLine(stream, agentproto.Response{OK: true})
		for {
			t, payload, err := agentproto.ReadFrame(r)
			if err != nil {
				return
			}
			if t == agentproto.FrameStdin {
				a.stdin.Write(payload)
			}
			if t == agentproto.FrameCloseStdin {
				break
			}
		}
		a.version = "v2"
		agentproto.NewFrameWriter(stream).WriteJSON(agentproto.FrameExit, agentproto.ExitStatus{Code: 0})
	}
}

func attachFakeAgent(t *testing.T, s *Server, nodeID string, a *fakeAgent) {
	t.Helper()
	_, worker, _ := connectWorker(t, s, nodeID)
	go func() {
		for {
			stream, err := worker.Accept()
			if err != nil {
				return
			}
			go a.serve(stream)
		}
	}()
}

func agentUpdateFixture(t *testing.T, a *fakeAgent) (*Server, store.SandboxRecord, []byte) {
	t.Helper()
	s := newTestServer(t)
	dist := t.TempDir()
	binary := []byte("the new agent binary")
	os.WriteFile(filepath.Join(dist, "bat-agent-linux-amd64"), binary, 0o755)
	s.cfg.DistDir = dist
	if err := s.store.CreateNode(t.Context(), api.Node{ID: "node1", Name: "node1", Info: api.NodeInfo{Arch: "amd64"}, CreatedAt: time.Now()}, "hash"); err != nil {
		t.Fatal(err)
	}
	attachFakeAgent(t, s, "node1", a)
	alice := addUser(t, s, "alice", false)
	return s, runningSandbox(t, s, alice, "node1"), binary
}

func TestUpdateAgentStreamsTheVerifiedBinaryAndWaitsForTheRestart(t *testing.T) {
	a := &fakeAgent{version: "v1", uptime: 600}
	s, rec, binary := agentUpdateFixture(t, a)
	updated, err := s.updateAgent(t.Context(), rec, "v2")
	if err != nil || !updated {
		t.Fatalf("updated=%v err=%v", updated, err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.execs) != 1 {
		t.Fatalf("got %d execs, want 1", len(a.execs))
	}
	ex := a.execs[0]
	sum := sha256.Sum256(binary)
	if ex.User != "root" || len(ex.Cmd) != 3 || ex.Cmd[0] != "/bin/sh" {
		t.Fatalf("unexpected exec %+v", ex)
	}
	if !strings.Contains(ex.Cmd[2], "--version 'v2' --sha256 '"+hex.EncodeToString(sum[:])+"'") {
		t.Fatalf("install script does not pin the version and checksum:\n%s", ex.Cmd[2])
	}
	if !bytes.Equal(a.stdin.Bytes(), binary) {
		t.Fatalf("streamed %q, want the dist binary", a.stdin.String())
	}
}

func TestUpdateAgentLeavesCurrentAndFreshlyBootedAgentsAlone(t *testing.T) {
	for _, a := range []*fakeAgent{{version: "v2", uptime: 600}, {version: "v1", uptime: 10}} {
		s, rec, _ := agentUpdateFixture(t, a)
		updated, err := s.updateAgent(t.Context(), rec, "v2")
		if err != nil || updated || len(a.execs) != 0 {
			t.Fatalf("agent %s up %vs: updated=%v err=%v execs=%d", a.version, a.uptime, updated, err, len(a.execs))
		}
	}
}

func TestPlanAgentUpdate(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name           string
		handover       bool
		handoverFailed bool
		streams        int
		deferredSince  time.Time
		want           agentUpdateMode
	}{
		{"handover ignores open streams", true, false, 5, time.Time{}, agentUpdateHandover},
		{"legacy agent with no streams restarts", false, false, 0, time.Time{}, agentUpdateRestart},
		{"legacy agent with streams waits", false, false, 2, now.Add(-time.Hour), agentUpdateDeferred},
		{"legacy agent restarts after the deferral cap", false, false, 2, now.Add(-agentMaxDeferral), agentUpdateRestart},
		{"failed handover falls back to an idle restart", true, true, 0, time.Time{}, agentUpdateRestart},
		{"failed handover still waits for streams", true, true, 1, now, agentUpdateDeferred},
	}
	for _, c := range cases {
		if got := planAgentUpdate(c.handover, c.handoverFailed, c.streams, c.deferredSince, now); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestFailedHandoverFallsBackToRestartAfterBackoff(t *testing.T) {
	var u agentUpdates
	now := time.Now()
	u.claim("sb", "v2", now)
	if u.plan("sb", "v2", true, 3, now) != agentUpdateHandover {
		t.Fatal("first attempt should hand over")
	}
	u.release("sb", "v2", errors.New("child never became ready"), now)
	later := now.Add(agentUpdateBackoff + time.Second)
	if !u.claim("sb", "v2", later) {
		t.Fatal("retry refused after the backoff")
	}
	if got := u.plan("sb", "v2", true, 0, later); got != agentUpdateRestart {
		t.Fatalf("retry after a failed handover: got %v, want restart", got)
	}
}

func TestDeferralStartsAtTheFirstBusyCheck(t *testing.T) {
	var u agentUpdates
	start := time.Now()
	u.claim("sb", "v2", start)
	if u.plan("sb", "v2", false, 1, start) != agentUpdateDeferred {
		t.Fatal("busy legacy agent should be deferred")
	}
	u.release("sb", "v2", nil, start)
	u.claim("sb", "v2", start.Add(time.Hour))
	if u.plan("sb", "v2", false, 1, start.Add(time.Hour)) != agentUpdateDeferred {
		t.Fatal("still busy an hour later should still defer")
	}
	u.release("sb", "v2", nil, start.Add(time.Hour))
	u.claim("sb", "v2", start.Add(agentMaxDeferral))
	if u.plan("sb", "v2", false, 1, start.Add(agentMaxDeferral)) != agentUpdateRestart {
		t.Fatal("deferral cap not counted from the first busy check")
	}
}

func TestHubCountsOpenStreamsExceptReattachableOnes(t *testing.T) {
	var counts streamCounts
	a, _ := net.Pipe()
	b, _ := net.Pipe()
	exec := counts.track("sb", a)
	term := counts.track("sb", b)
	if counts.open("sb") != 2 {
		t.Fatalf("open = %d", counts.open("sb"))
	}
	markReattachable(&agentproto.Conn{Conn: term})
	markReattachable(term)
	if counts.open("sb") != 1 {
		t.Fatalf("after marking the terminal reattachable: open = %d", counts.open("sb"))
	}
	term.Close()
	exec.Close()
	exec.Close()
	if counts.open("sb") != 0 {
		t.Fatalf("after closing: open = %d", counts.open("sb"))
	}
}

func TestHandoverCapableAgentIsUpdatedDespiteOpenStreams(t *testing.T) {
	a := &fakeAgent{version: "v1", uptime: 600, handover: true}
	s, rec, _ := agentUpdateFixture(t, a)
	busy, err := s.hub.DialSandbox(t.Context(), rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	updated, err := s.updateAgent(t.Context(), rec, "v2")
	if err != nil || !updated {
		t.Fatalf("updated=%v err=%v", updated, err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !strings.Contains(a.execs[0].Cmd[2], "--handover") {
		t.Fatalf("handover-capable agent was not asked to hand over:\n%s", a.execs[0].Cmd[2])
	}
}

func TestLegacyAgentWithOpenStreamsIsDeferred(t *testing.T) {
	a := &fakeAgent{version: "v1", uptime: 600}
	s, rec, _ := agentUpdateFixture(t, a)
	busy, err := s.hub.DialSandbox(t.Context(), rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := s.updateAgent(t.Context(), rec, "v2")
	if err != nil || updated || len(a.execs) != 0 {
		t.Fatalf("busy legacy agent: updated=%v err=%v execs=%d", updated, err, len(a.execs))
	}
	busy.Close()
	updated, err = s.updateAgent(t.Context(), rec, "v2")
	if err != nil || !updated {
		t.Fatalf("idle legacy agent: updated=%v err=%v", updated, err)
	}
	if strings.Contains(a.execs[0].Cmd[2], "--handover") {
		t.Fatal("legacy agent was asked to hand over")
	}
}

func TestSandboxStatsPassesUsageHistoryRange(t *testing.T) {
	a := &fakeAgent{version: "v1", uptime: 600}
	s := newTestServer(t)
	if err := s.store.CreateNode(t.Context(), api.Node{ID: "node1", Name: "node1", Info: api.NodeInfo{Arch: "amd64"}, CreatedAt: time.Now()}, "hash"); err != nil {
		t.Fatal(err)
	}
	attachFakeAgent(t, s, "node1", a)
	alice := addUser(t, s, "alice", false)
	rec := runningSandbox(t, s, alice, "node1")
	token := userToken(t, s, alice)
	res := callBody(s, "GET", "/api/v1/sandboxes/"+rec.ID+"/stats?usageFrom=1800000000", token, "")
	if res.Code != http.StatusOK {
		t.Fatalf("stats: %d %s", res.Code, res.Body.String())
	}
	got := decode[agentproto.Stats](t, res)
	if len(got.Usage) != 1 || got.Usage[0].Time != 1800000010 || got.Usage[0].CPU != 12.5 {
		t.Fatalf("usage %+v", got.Usage)
	}
	res = callBody(s, "GET", "/api/v1/sandboxes/"+rec.ID+"/stats", token, "")
	if got := decode[agentproto.Stats](t, res); res.Code != http.StatusOK || got.Usage != nil {
		t.Fatalf("plain stats: %d %+v", res.Code, got)
	}
	a.mu.Lock()
	if a.usageFrom != nil {
		t.Fatalf("plain stats asked for history from %d", *a.usageFrom)
	}
	a.mu.Unlock()
	if res := callBody(s, "GET", "/api/v1/sandboxes/"+rec.ID+"/stats?usageFrom=yesterday", token, ""); res.Code != http.StatusBadRequest {
		t.Fatalf("bad usageFrom: %d", res.Code)
	}
}

func TestDownloadServesWindowsCLIButNoWindowsAgent(t *testing.T) {
	dist := t.TempDir()
	os.WriteFile(filepath.Join(dist, "bat-windows-amd64.exe"), []byte("exe"), 0o755)
	os.WriteFile(filepath.Join(dist, "bat-agent-windows-amd64.exe"), []byte("agent"), 0o755)
	s := newTestServer(t)
	s.cfg.DistDir = dist
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/download/bat-windows-amd64.exe", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "exe" {
		t.Fatalf("windows cli: code=%d body=%q", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/download/bat-agent-windows-amd64.exe", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("windows agent: code=%d", rec.Code)
	}
}
