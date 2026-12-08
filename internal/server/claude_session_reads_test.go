package server

import (
	"strings"
	"testing"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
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
