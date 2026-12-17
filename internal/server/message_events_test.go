package server

import (
	"net/http"
	"testing"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

func messageEvent(t *testing.T, s *Server, sess store.SessionRecord, source string) api.Event {
	t.Helper()
	events := s.events.Subscribe()
	defer s.events.Unsubscribe(events)
	queueMessage(t, s, sess, "from "+source, api.KindPerson, source)
	for {
		select {
		case e := <-events:
			if e.Type == "message" {
				return e
			}
		default:
			t.Fatal("no message event was published")
		}
	}
}

func TestEveryViewerOfASessionHearsItsMessages(t *testing.T) {
	s, sess, _ := mailboxFixture(t)
	rec, err := s.store.Sandbox(t.Context(), sess.SandboxID)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := s.store.User(t.Context(), rec.UserID)
	if err != nil {
		t.Fatal(err)
	}
	member := addUser(t, s, "bob", false)
	if err := s.store.PutSandboxMember(t.Context(), store.SandboxMember{SandboxID: rec.ID, UserID: member.ID, Role: string(api.RoleView), AddedBy: owner.ID}); err != nil {
		t.Fatal(err)
	}
	stranger := addUser(t, s, "eve", false)
	for _, source := range []string{"cli", "api", "dashboard"} {
		e := messageEvent(t, s, sess, source)
		for _, viewer := range []api.User{owner, member} {
			if _, ok := s.eventFor(t.Context(), principal{user: viewer}, e); !ok {
				t.Errorf("%s did not hear a message sent from the %s", viewer.Login, source)
			}
		}
		if _, ok := s.eventFor(t.Context(), principal{user: stranger}, e); ok {
			t.Errorf("a stranger heard a message sent from the %s", source)
		}
	}
}

func TestASubscriberThatFellBehindIsDisconnectedToResync(t *testing.T) {
	b := NewBroker()
	ch := b.Subscribe()
	for range cap(ch) + 1 {
		b.Publish(api.Event{Type: "message"})
	}
	for range cap(ch) {
		<-ch
	}
	if _, open := <-ch; open {
		t.Fatal("a subscriber that missed an event was left connected, so it never resyncs")
	}
	b.Unsubscribe(ch)
	b.Publish(api.Event{Type: "message"})
}

func TestCancellingAnAlreadyCancelledMessageSaysItIsGone(t *testing.T) {
	s, sess, _ := mailboxFixture(t)
	m := queueMessage(t, s, sess, "remove me", api.KindPerson, "dashboard")
	if ok, err := s.cancelMessage(t.Context(), m, "cancelled by you"); err != nil || !ok {
		t.Fatalf("cancel: %v %v", ok, err)
	}
	gone := statusOf(t, s, m.ID)
	if got := cancelRefusal(gone.Status); got != http.StatusGone {
		t.Fatalf("second cancel answers %d", got)
	}
	if got := tooLateToCancel(gone.Status); got != "this message was already cancelled" {
		t.Fatalf("second cancel says %q", got)
	}
	if got := cancelRefusal(api.MessageDelivered); got != http.StatusConflict {
		t.Fatalf("cancelling a delivered message answers %d", got)
	}
}
