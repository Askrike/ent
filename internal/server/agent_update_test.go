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
	mu      sync.Mutex
	version string
	uptime  float64
	execs   []agentproto.Exec
	stdin   bytes.Buffer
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
		agentproto.WriteJSONLine(stream, agentproto.Response{OK: true, Version: a.version, Stats: &agentproto.Stats{Uptime: a.uptime}})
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
