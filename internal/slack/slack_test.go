package slack

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestMrkdwn(t *testing.T) {
	cases := map[string]string{
		"**bold** and *it*":           "*bold* and _it_",
		"see [docs](https://x.dev/a)": "see <https://x.dev/a|docs>",
		"## Title\n- one\n- two":      "*Title*\n• one\n• two",
		"a < b & c":                   "a &lt; b &amp; c",
		"`**raw**` stays":             "`**raw**` stays",
		"```go\nx := **y**\n```":      "```\nx := **y**\n```",
		"~~gone~~":                    "~gone~",
	}
	for in, want := range cases {
		if got := Mrkdwn(in); got != want {
			t.Errorf("Mrkdwn(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestVerify(t *testing.T) {
	body := []byte(`{"type":"event_callback"}`)
	now := time.Now()
	h := http.Header{}
	h.Set("X-Slack-Request-Timestamp", strconv.FormatInt(now.Unix(), 10))
	h.Set("X-Slack-Signature", Sign("secret", now.Unix(), body))
	if err := Verify("secret", h, body, now); err != nil {
		t.Fatal(err)
	}
	if Verify("other", h, body, now) == nil {
		t.Fatal("wrong secret accepted")
	}
	if Verify("secret", h, body, now.Add(10*time.Minute)) == nil {
		t.Fatal("stale request accepted")
	}
}

func TestChunks(t *testing.T) {
	text := strings.Repeat("word ", 100) + "\n\n" + strings.Repeat("more ", 100)
	parts := Chunks(text, 600)
	if len(parts) != 2 || !strings.HasPrefix(parts[1], "more") {
		t.Fatalf("got %d parts: %q", len(parts), parts)
	}
	for _, p := range parts {
		if len(p) > 600 {
			t.Fatalf("part too long: %d", len(p))
		}
	}
}

func TestPlainTextAndMentions(t *testing.T) {
	if got := PlainText("see <https://a.dev|the site> &amp; <https://b.dev>"); got != "see the site (https://a.dev) & https://b.dev" {
		t.Fatalf("got %q", got)
	}
	if got := StripMention("<@UBOT> fix it", "UBOT"); got != "fix it" {
		t.Fatalf("got %q", got)
	}
}
