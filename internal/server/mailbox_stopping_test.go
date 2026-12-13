package server

import (
	"testing"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
)

func TestAMessageToAStoppingSandboxIsRetriedSoon(t *testing.T) {
	s := newTestServer(t)
	addMetaNode(t, s)
	alice := addUser(t, s, "alice", false)
	rec := addSizedSandbox(t, s, alice.ID, "sbstop", "node", api.SandboxStopping)
	sess, err := s.ensureSession(t.Context(), rec, confirmClaudeID)
	if err != nil {
		t.Fatal(err)
	}
	m, err := s.enqueueMessage(t.Context(), sess, outgoing{text: "wake up", author: "alice", source: "dashboard"})
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := s.deliverNext(t.Context(), sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if wait := time.Until(out.waitUntil); wait <= 0 || wait > deliverWaitSandbox {
		t.Fatalf("retried in %v", wait)
	}
	got, err := s.store.Message(t.Context(), m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.StateDetail != rec.Name+" is stopping" {
		t.Fatalf("detail %q", got.StateDetail)
	}
}
