package server

import (
	"encoding/json"
	"testing"
)

func TestChannelMessagesBecomeLabelledUserEvents(t *testing.T) {
	content := "<channel source=\"bat\" msg_id=\"msg42\" kind=\"routine\" sender=\"nightly\" routine=\"nightly\">\n" + unattendedPrefix + "Check CI.\n</channel>"
	raw, _ := json.Marshal(map[string]any{
		"type": "user", "uuid": "u1", "isMeta": true, "timestamp": "2026-12-11T15:00:00Z",
		"origin":  map[string]string{"kind": "channel", "server": "bat"},
		"message": map[string]any{"role": "user", "content": content},
	})
	events := transcriptEvents(raw)
	if len(events) != 1 || events[0].Text != "Check CI." || events[0].From == nil || events[0].From.Kind != "routine" || events[0].From.MessageID != "msg42" || events[0].From.Routine != "nightly" {
		t.Fatalf("events %+v", events)
	}
	if channelMessageID(content) != "msg42" {
		t.Fatal("msg id not read")
	}
	meta, _ := json.Marshal(map[string]any{"type": "user", "uuid": "u2", "isMeta": true, "message": map[string]any{"role": "user", "content": "<system-reminder>x</system-reminder>"}})
	if len(transcriptEvents(meta)) != 0 {
		t.Fatal("other meta entries must stay hidden")
	}
}
