package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

func TestSessionListRightAfterARestartAsksToRetryInsteadOfAnsweringEmpty(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	if err := s.store.CreateSandbox(ctx, store.SandboxRecord{Sandbox: api.Sandbox{ID: "sbquiet", Name: "quiet", NodeID: "gone", State: api.SandboxRunning, UserID: "u1", CreatedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	list := func() *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		s.handleListAllSessions(rr, withUser(httptest.NewRequest(http.MethodGet, "/api/v1/sessions?scope=mine", nil), api.User{ID: "u1"}))
		return rr
	}
	if rr := list(); rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("right after a restart: %d %s", rr.Code, rr.Body.String())
	}
	s.started = s.started.Add(-2 * reconnectGrace)
	if rr := list(); rr.Code != http.StatusOK || rr.Body.String() != "[]\n" {
		t.Fatalf("long after a restart: %d %s", rr.Code, rr.Body.String())
	}
}

func TestSessionListRightAfterARestartDoesNotWaitForAWorkerThatWasAlreadyOffline(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	for _, node := range []api.Node{{ID: "node_back", Name: "back", State: api.NodeOnline, CreatedAt: time.Now()}, {ID: "node_gone", Name: "gone-for-days", State: api.NodeOnline, CreatedAt: time.Now()}} {
		if err := s.store.CreateNode(ctx, node, "hash-"+node.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.store.UpdateNodeRuntime(ctx, "node_back", nil, nil, nil, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.store.CreateSandbox(ctx, store.SandboxRecord{Sandbox: api.Sandbox{ID: "sbstale", Name: "stale", NodeID: "node_gone", State: api.SandboxRunning, UserID: "u1", CreatedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	list := func() *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		s.handleListAllSessions(rr, withUser(httptest.NewRequest(http.MethodGet, "/api/v1/sessions?scope=mine", nil), api.User{ID: "u1"}))
		return rr
	}
	if rr := list(); rr.Code != http.StatusOK {
		t.Fatalf("a worker offline since before the restart held up the list: %d %s", rr.Code, rr.Body.String())
	}
	if err := s.store.CreateSandbox(ctx, store.SandboxRecord{Sandbox: api.Sandbox{ID: "sbback", Name: "back", NodeID: "node_back", State: api.SandboxRunning, UserID: "u1", CreatedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	if rr := list(); rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("a worker seen just before the restart: %d %s", rr.Code, rr.Body.String())
	}
}
