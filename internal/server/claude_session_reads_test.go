package server

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
)

func TestSessionUnread(t *testing.T) {
	readAt := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	after := readAt.Add(time.Minute)
	cases := []struct {
		name    string
		session api.ClaudeSession
		want    bool
	}{
		{"replied after you looked", api.ClaudeSession{LastReplyAt: after}, true},
		{"replied before you looked", api.ClaudeSession{LastReplyAt: readAt.Add(-time.Minute)}, false},
		{"still working", api.ClaudeSession{LastReplyAt: after, Running: true, Working: true}, false},
		{"archived", api.ClaudeSession{LastReplyAt: after, Archived: true}, false},
		{"never replied", api.ClaudeSession{}, false},
		{"waiting on you", api.ClaudeSession{LastReplyAt: after, Running: true, Waiting: true}, true},
	}
	for _, c := range cases {
		if got := sessionUnread(c.session, readAt); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestListingMarksAttachedSessionsAndReplyTimes(t *testing.T) {
	out := strings.Join([]string{
		"",
		"file 10 1796660000 -work/" + sid + ".jsonl\n" +
			`{"type":"user","message":{"content":"hi"}}` + "\n" +
			`{"type":"assistant","timestamp":"2026-12-08T10:05:00Z","message":{"content":[{"type":"text","text":"done"}]}}` + "\n",
		"file 10 1796660000 -work/" + otherSid + ".jsonl\n" + `{"type":"user","message":{"content":"hi"}}` + "\n",
		"live\n" + `{"pid":1,"sessionId":"` + sid + `","status":"idle"}` + "\n" + `{"pid":2,"sessionId":"` + otherSid + `","status":"idle"}` + "\n",
		"attached\n" + sid + "\n",
		"archived\n",
	}, recordSeparator)
	sessions := parseSessionListing(out, api.Sandbox{ID: "sb1"})
	if !sessions[0].Attached || sessions[1].Attached {
		t.Fatalf("attached flags %+v", sessions)
	}
	if want := time.Date(2026, 12, 8, 10, 5, 0, 0, time.UTC); !sessions[0].LastReplyAt.Equal(want) {
		t.Fatalf("last reply at %v", sessions[0].LastReplyAt)
	}
}

func TestBaselineRead(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	tracking := now.Add(-time.Hour)
	old := api.ClaudeSession{StartedAt: tracking.Add(-24 * time.Hour), LastReplyAt: tracking.Add(-23 * time.Hour)}
	if got := baselineRead(old, tracking, now, time.Time{}); sessionUnread(old, got) {
		t.Fatal("a session from before tracking began came up unread")
	}
	fresh := api.ClaudeSession{StartedAt: now.Add(-2 * time.Minute), LastReplyAt: now.Add(-time.Minute)}
	if got := baselineRead(fresh, tracking, now, time.Time{}); !sessionUnread(fresh, got) {
		t.Fatal("a session started after tracking began hid its first reply")
	}
	if got := baselineRead(fresh, time.Time{}, now, time.Time{}); sessionUnread(fresh, got) {
		t.Fatal("everything should start out read the first time a user is tracked")
	}
	copied := api.ClaudeSession{StartedAt: now.Add(-30 * time.Minute), LastReplyAt: now.Add(-20 * time.Minute)}
	if got := baselineRead(copied, tracking, now, now.Add(-time.Minute)); sessionUnread(copied, got) {
		t.Fatal("a session copied from a template or fork came up unread in the new sandbox")
	}
	if got := baselineRead(fresh, tracking, now, now.Add(-10*time.Minute)); !sessionUnread(fresh, got) {
		t.Fatal("a session started in a forked sandbox after it was created hid its first reply")
	}
}

func TestMarkingReadTellsOtherTabsOnlyWhenTheUnreadStateCanChange(t *testing.T) {
	f := newShareFixture(t)
	events := f.s.events.Subscribe()
	defer f.s.events.Unsubscribe(events)
	path := "/api/v1/sandboxes/sbcarol/sessions/" + sid + "/read"
	published := func(body any) bool {
		t.Helper()
		if rec := sendJSON(f.s, "POST", path, f.carolToken, body); rec.Code != http.StatusNoContent {
			t.Fatalf("mark read: %d %s", rec.Code, rec.Body)
		}
		for {
			select {
			case e := <-events:
				if e.Type == "sessions" && e.SandboxID == "sbcarol" {
					return true
				}
			case <-time.After(200 * time.Millisecond):
				return false
			}
		}
	}
	if !published(api.SessionRead{}) {
		t.Fatal("the first read of a session was not published")
	}
	if published(api.SessionRead{}) {
		t.Fatal("reading a session again with no new reply was published")
	}
	if !published(api.SessionRead{Opened: true}) {
		t.Fatal("opening a session was not published")
	}
}
