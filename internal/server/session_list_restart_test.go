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
