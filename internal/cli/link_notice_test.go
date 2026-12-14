package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/agentproto"
)

func TestLinkNoticeStaysQuietForABlip(t *testing.T) {
	n := &linkNotice{sandbox: "mossy-oak", resize: make(chan agentproto.Resize, 2)}
	n.changed(false)
	n.changed(true)
	time.Sleep(linkNoticeAfter + 200*time.Millisecond)
	if n.shown {
		t.Fatal("a reconnect faster than the notice delay showed the banner")
	}
}

func TestLinkLostBannerRestoresTheCursor(t *testing.T) {
	banner := linkLostBanner("mossy-oak", 120)
	if !strings.HasPrefix(banner, "\x1b7") || !strings.HasSuffix(banner, "\x1b8") || !strings.Contains(banner, "mossy-oak") {
		t.Fatalf("banner %q", banner)
	}
	if narrow := stripANSI(strings.NewReplacer("\x1b7", "", "\x1b8", "").Replace(linkLostBanner("mossy-oak", 30))); displayWidth(narrow) > 29 {
		t.Fatalf("banner %q does not fit 30 columns", narrow)
	}
}
