package server

import (
	"bufio"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"github.com/anforsm/bat.dev/internal/agentproto"
	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/store"
	"github.com/anforsm/bat.dev/internal/tunnel"
)

type fakeWorker struct {
	requests chan agentproto.Request
	closed   chan struct{}
}

func attachFakeWorker(t *testing.T, s *Server, nodeID string) *fakeWorker {
	t.Helper()
	serverSide, workerSide := net.Pipe()
	sess, err := yamux.Client(serverSide, tunnel.YamuxConfig())
	if err != nil {
		t.Fatal(err)
	}
	workerSess, err := yamux.Server(workerSide, tunnel.YamuxConfig())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sess.Close(); workerSess.Close() })
	s.hub.mu.Lock()
	s.hub.conns[nodeID] = &workerConn{nodeID: nodeID, sess: sess, pending: map[uint64]chan api.WorkerMessage{}}
	s.hub.mu.Unlock()
	fw := &fakeWorker{requests: make(chan agentproto.Request, 8), closed: make(chan struct{}, 8)}
	go func() {
		for {
			stream, err := workerSess.Accept()
			if err != nil {
				return
			}
			go fw.serve(stream)
		}
	}()
	return fw
}

func (fw *fakeWorker) serve(stream net.Conn) {
	defer stream.Close()
	r := bufio.NewReader(stream)
	var hdr api.StreamHeader
	var req agentproto.Request
	if agentproto.ReadJSONLine(r, &hdr) != nil || agentproto.ReadJSONLine(r, &req) != nil {
		return
	}
	fw.requests <- req
	agentproto.WriteJSONLine(stream, agentproto.Response{OK: true})
	for {
		if _, _, err := agentproto.ReadFrame(r); err != nil {
			fw.closed <- struct{}{}
			return
		}
	}
}

func runningSandbox(t *testing.T, s *Server, owner api.User, nodeID string) store.SandboxRecord {
	t.Helper()
	rec := store.SandboxRecord{Sandbox: api.Sandbox{
		ID: "sb" + randomID(10), Name: "sb-" + randomID(6), NodeID: nodeID, State: api.SandboxRunning,
		Size: "small", CPUs: 1, MemoryMB: 1024, DiskGB: 20, UserID: owner.ID, CreatedAt: time.Now().UTC(),
	}}
	if err := s.store.CreateSandbox(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

func TestClosingTheTerminalEndsTheShell(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	fw := attachFakeWorker(t, s, "node1")
	rec := runningSandbox(t, s, alice, "node1")
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()

	header := http.Header{"Authorization": {"Bearer " + userToken(t, s, alice)}}
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/sandboxes/" + rec.ID + "/terminal"
	ws, _, err := websocket.Dial(t.Context(), url, &websocket.DialOptions{HTTPHeader: header})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case req := <-fw.requests:
		if req.Op != agentproto.OpExec || req.Exec == nil || !req.Exec.TTY {
			t.Fatalf("unexpected request %+v", req)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the terminal never reached the sandbox")
	}
	ws.Close(websocket.StatusNormalClosure, "")
	select {
	case <-fw.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the shell kept running after the browser closed the terminal")
	}
}
