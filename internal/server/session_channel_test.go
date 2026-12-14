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

func TestMessagesFromOtherSessionsShowWhoSentThem(t *testing.T) {
	content := "Another Claude session sent a message:\n<cross-session-message from=\"uds:/run/user/1001/cc-socks/15916.sock\" from-name=\"A1 ready\" from-mode=\"prompting\">\nping from A1\n</cross-session-message>\n\nThis came from another Claude session."
	raw, _ := json.Marshal(map[string]any{
		"type": "user", "uuid": "u1", "isMeta": true, "timestamp": "2026-12-14T01:16:43Z",
		"origin":  map[string]any{"kind": "peer", "name": "A1 ready"},
		"message": map[string]any{"role": "user", "content": content},
	})
	events := transcriptEvents(raw)
	if len(events) != 1 || events[0].Text != "ping from A1" || events[0].From == nil || events[0].From.Kind != "session" || events[0].From.Sender != "A1 ready" {
		t.Fatalf("events %+v", events)
	}
}

func TestAQueuedMessageFromAnotherSessionShowsItsText(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{
		"type": "queue-operation", "operation": "enqueue", "timestamp": "2026-12-14T02:04:29Z",
		"content": "<cross-session-message from=\"uds:/run/x.sock\" from-name=\"A1 ready\" from-mode=\"prompting\">\nsecond ping\n</cross-session-message>",
	})
	events := transcriptEvents(raw)
	if len(events) != 1 || events[0].Text != "second ping" || events[0].From == nil || events[0].From.Sender != "A1 ready" {
		t.Fatalf("events %+v", events)
	}
}

func TestAPeerMessageTakenMidTurnShowsInTheTranscript(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{
		"type": "attachment", "uuid": "a1", "timestamp": "2026-12-14T02:38:45Z",
		"attachment": map[string]any{
			"type": "queued_command", "commandMode": "prompt",
			"prompt": "<cross-session-message from=\"uds:/run/x.sock\" from-name=\"A1 ready\" from-mode=\"prompting\">\nthird ping\n</cross-session-message>",
			"origin": map[string]any{"kind": "peer", "name": "A1 ready"},
		},
	})
	events := transcriptEvents(raw)
	if len(events) != 1 || events[0].Text != "third ping" || events[0].From == nil || events[0].From.Sender != "A1 ready" {
		t.Fatalf("events %+v", events)
	}
}

func TestChannelMessagesFromTheEntAndBatPluginsBothShowAsUserMessages(t *testing.T) {
	for _, source := range []string{"plugin:ent:ent", "plugin:bat:bat"} {
		text, from, ok := channelMessage("<channel source=\"" + source + "\" msg_id=\"m1\" kind=\"dashboard\">\nhello\n</channel>")
		if !ok || text != "hello" || from.MessageID != "m1" || from.Kind != "dashboard" {
			t.Fatalf("%s: %q %+v %v", source, text, from, ok)
		}
	}
	if _, _, ok := channelMessage("<channel source=\"plugin:other:other\">\nhello\n</channel>"); ok {
		t.Fatal("another plugin's channel is not ent's")
	}
}
