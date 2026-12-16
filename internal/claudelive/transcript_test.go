package claudelive

import (
	"strings"
	"testing"
	"time"
)

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestScanRealTranscript(t *testing.T) {
	cases := []struct {
		name   string
		want   Wanted
		found  Found
		prompt string
	}{
		{"channel message by msg_id", Wanted{MessageID: "m-b2"}, FoundDelivered, "3dc6d7c4-abb1-4ffb-959f-d8dfde264123"},
		{"paste by its exact text after since", Wanted{MessageID: "m-c1", PasteText: "Reply with just the word BADGER.", Since: at("2026-12-11T22:31:10Z")}, FoundDelivered, "69ff2559-ac64-40b9-b030-ffa24eb9205b"},
		{"paste text before since does not count", Wanted{MessageID: "m-c1", PasteText: "Reply with just the word BADGER.", Since: at("2026-12-11T22:31:12Z")}, NotFound, ""},
		{"pasted slash command", Wanted{MessageID: "m-h1", PasteText: "/loop 10m reply with just the word TICK", Since: at("2026-12-11T22:32:00Z")}, FoundDelivered, "d6a91605-ccb7-4b83-b27d-eefcb443e6b9"},
		{"pushed mid-turn is absorbed", Wanted{MessageID: "m-abs1"}, FoundAbsorbed, ""},
		{"unknown msg_id", Wanted{MessageID: "m-zz"}, NotFound, ""},
		{"a prefix of a msg_id does not match", Wanted{MessageID: "m-b"}, NotFound, ""},
		{"channel text alone is not a paste", Wanted{MessageID: "m-x", PasteText: "Reply with just the word HERON.", Since: at("2026-12-11T00:00:00Z")}, NotFound, ""},
	}
	for _, c := range cases {
		m := ScanTranscriptFile("testdata/transcript.jsonl", c.want)
		if m.Found != c.found || m.PromptID != c.prompt {
			t.Errorf("%s: got %+v, want found=%v prompt=%q", c.name, m, c.found, c.prompt)
		}
	}
}

func TestTypedForm(t *testing.T) {
	cases := map[string]string{
		"plain text": "plain text",
		"<command-message>loop</command-message>\n<command-name>/loop</command-name>\n<command-args>10m hi</command-args>":               "/loop 10m hi",
		"<command-name>/clear</command-name>\n<command-message>clear</command-message>\n<command-args></command-args>":                   "/clear",
		"\n\n<pasted_content id=\"6f9f\">\ngit push -u origin main\nCould you try pushing to this one?\n</pasted_content id=\"6f9f\">\n": "git push -u origin main\nCould you try pushing to this one?",
		"<pasted_content id=\"a1\">\none line\n</pasted_content id=\"a1\">":                                                              "one line",
	}
	for in, want := range cases {
		if got := typedForm(in); got != want {
			t.Errorf("typedForm(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestScanMissingFile(t *testing.T) {
	if m := ScanTranscriptFile("", Wanted{MessageID: "x"}); m.Found != NotFound {
		t.Fatal(m)
	}
	if m := ScanTranscriptFile("testdata/none.jsonl", Wanted{MessageID: "x"}); m.Found != NotFound {
		t.Fatal(m)
	}
}

func TestWrappedPasteIsDelivered(t *testing.T) {
	entry := `{"type":"user","promptId":"p-wrapped","timestamp":"2026-12-12T17:46:40Z","message":{"role":"user","content":"\n\n<pasted_content id=\"6f9f\">\ngit branch -M main\nCould you try pushing to this one?\n</pasted_content id=\"6f9f\">\n"}}`
	w := Wanted{MessageID: "m-1", PasteText: "git branch -M main\nCould you try pushing to this one?", Since: at("2026-12-12T17:46:33Z")}
	m := ScanTranscript(strings.NewReader(entry+"\n"), w)
	if m.Found != FoundDelivered || m.PromptID != "p-wrapped" {
		t.Fatalf("got %+v", m)
	}
}

func TestLocalCommandIsDelivered(t *testing.T) {
	command := `{"type":"system","subtype":"local_command","content":"<command-name>/context</command-name>\n            <command-message>context</command-message>\n            <command-args></command-args>","timestamp":"2026-12-13T02:59:49.554Z","isMeta":false}`
	output := `{"type":"system","subtype":"local_command","content":"<local-command-stdout> Context usage</local-command-stdout>","timestamp":"2026-12-13T02:59:49.600Z"}`
	w := Wanted{MessageID: "m-1", PasteText: "/context", Since: at("2026-12-13T02:59:45Z")}
	if m := ScanTranscript(strings.NewReader(command+"\n"+output+"\n"), w); m.Found != FoundDelivered {
		t.Fatalf("got %+v", m)
	}
	if m := ScanTranscript(strings.NewReader(output+"\n"), w); m.Found != NotFound {
		t.Fatalf("command output counted as the command: %+v", m)
	}
}

func TestChannelTagsFromTheEntAndBatPluginsAreBothRecognized(t *testing.T) {
	for _, source := range []string{"plugin:ent:ent", "ent"} {
		if !isEntChannelTag(`<channel source="` + source + `" msg_id="m1">`) {
			t.Fatal(source)
		}
	}
	if isEntChannelTag(`<channel source="plugin:other:other" msg_id="m1">`) {
		t.Fatal("another plugin's channel")
	}
}

func TestAPastedCommandClaudeRanUnderItsOwnNameIsDelivered(t *testing.T) {
	usage := `{"type":"system","subtype":"local_command","content":"<command-name>/usage</command-name>\n            <command-message>usage</command-message>\n            <command-args></command-args>","timestamp":"2026-12-16T10:52:10.100Z","isMeta":false}`
	w := Wanted{MessageID: "m-1", PasteText: "/cost", Since: at("2026-12-16T10:51:00Z")}
	if m := ScanTranscript(strings.NewReader(usage+"\n"), w); m.Found != NotFound {
		t.Fatalf("matched before ent knew it pasted: %+v", m)
	}
	w.CommandPasted = at("2026-12-16T10:52:09Z")
	if m := ScanTranscript(strings.NewReader(usage+"\n"), w); m.Found != FoundDelivered {
		t.Fatalf("alias not recognized: %+v", m)
	}
	w.CommandPasted = at("2026-12-16T10:52:30Z")
	if m := ScanTranscript(strings.NewReader(usage+"\n"), w); m.Found != NotFound {
		t.Fatalf("an earlier command counted: %+v", m)
	}
}
