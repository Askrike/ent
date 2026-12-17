package server

import (
	"testing"

	"github.com/Askrike/ent/internal/api"
)

func TestArchivingASessionCancelsTheMessagesWaitingForIt(t *testing.T) {
	s := newTestServer(t)
	addMetaNode(t, s)
	alice := addUser(t, s, "alice", false)
	rec := addSizedSandbox(t, s, alice.ID, "sbarch", "node", api.SandboxStopped)
	sess, err := s.ensureSession(t.Context(), rec, confirmClaudeID)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, text := range []string{"one", "two"} {
		m, err := s.enqueueMessage(t.Context(), sess, outgoing{text: text, author: "alice", source: "dashboard"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, m.ID)
	}
	s.cancelWaitingMessages(t.Context(), rec.ID, confirmClaudeID, "the session was archived")
	for _, id := range ids {
		m, err := s.store.Message(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if m.Status != api.MessageCancelled {
			t.Fatalf("message %s is %s", id, m.Status)
		}
	}
}

func TestCancellingTooLateSaysClaudeHasTheMessage(t *testing.T) {
	if got := tooLateToCancel(api.MessageDelivering); got != "Claude already has this message" {
		t.Fatalf("delivering: %q", got)
	}
	if got := tooLateToCancel(api.MessageCancelled); got != "this message was already cancelled" {
		t.Fatalf("cancelled: %q", got)
	}
}
