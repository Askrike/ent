package server

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/hashicorp/yamux"

	"github.com/anforsm/bat.dev/internal/agentproto"
	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/tunnel"
)

func yamuxPair(t *testing.T) (*yamux.Session, *yamux.Session) {
	t.Helper()
	serverSide, workerSide := net.Pipe()
	sess, err := yamux.Client(serverSide, tunnel.YamuxConfig())
	if err != nil {
		t.Fatal(err)
	}
	worker, err := yamux.Server(workerSide, tunnel.YamuxConfig())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sess.Close(); worker.Close() })
	return sess, worker
}

func connectWorker(t *testing.T, s *Server, nodeID string) (*workerConn, *yamux.Session, *bufio.Reader) {
	t.Helper()
	ctrl, workerCtrl := net.Pipe()
	t.Cleanup(func() { ctrl.Close(); workerCtrl.Close() })
	sess, worker := yamuxPair(t)
	c := &workerConn{nodeID: nodeID, sess: sess, ctrl: ctrl, pending: map[uint64]chan api.WorkerMessage{}}
	s.hub.mu.Lock()
	s.hub.conns[nodeID] = c
	s.hub.mu.Unlock()
	return c, worker, bufio.NewReader(workerCtrl)
}

func requestID(t *testing.T, s *Server, nodeID string, worker *bufio.Reader) uint64 {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	go s.hub.Request(ctx, nodeID, api.MsgStopSandbox, api.SandboxRef{ID: "sbx"})
	var m api.WorkerMessage
	if err := agentproto.ReadJSONLine(worker, &m); err != nil {
		t.Fatal(err)
	}
	return m.ID
}

func TestRequestsAfterAReconnectNeverReuseIDs(t *testing.T) {
	s := newTestServer(t)
	_, _, first := connectWorker(t, s, "node1")
	before := requestID(t, s, "node1", first)
	_, _, second := connectWorker(t, s, "node1")
	after := requestID(t, s, "node1", second)
	if before == after {
		t.Fatalf("the reconnected worker got request id %d again, so a late reply from before the reconnect would answer the wrong request", after)
	}
}

func TestDuplicateRepliesDoNotStallTheWorkerConnection(t *testing.T) {
	s := newTestServer(t)
	c, _, _ := connectWorker(t, s, "node1")
	ch := make(chan api.WorkerMessage, 1)
	c.pending[7] = ch
	done := make(chan struct{})
	go func() {
		s.handleWorkerMessage(c, api.WorkerMessage{ID: 7, Type: api.MsgResult})
		s.handleWorkerMessage(c, api.WorkerMessage{ID: 7, Type: api.MsgResult})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("a second reply for the same request blocked the worker's message loop")
	}
}

func TestStoppingOrRestartingADeletingSandboxIsRefused(t *testing.T) {
	s := newTestServer(t)
	alice := addUser(t, s, "alice", false)
	token := userToken(t, s, alice)
	connectWorker(t, s, "node1")
	sb := runningSandbox(t, s, alice, "node1")
	s.store.SetSandboxState(t.Context(), sb.ID, api.SandboxDeleting, nil, "")
	for _, action := range []string{"stop", "restart"} {
		if got := call(s, "POST", "/api/v1/sandboxes/"+sb.ID+"/"+action, token).Code; got != http.StatusConflict {
			t.Fatalf("%s of a deleting sandbox: got %d, want 409", action, got)
		}
		rec, _ := s.store.Sandbox(t.Context(), sb.ID)
		if rec.State != api.SandboxDeleting {
			t.Fatalf("%s turned a deleting sandbox into %s", action, rec.State)
		}
	}
}
