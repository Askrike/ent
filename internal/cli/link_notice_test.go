package cli

import (
	"io"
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

func TestCtrlCLeavesOnlyWhileTheLinkIsDown(t *testing.T) {
	n := &linkNotice{sandbox: "mossy-oak", resize: make(chan agentproto.Resize, 2)}
	left := 0
	in := &leaveWhileDown{r: strings.NewReader("\x03"), notice: n, leave: func() { left++ }}
	buf := make([]byte, 8)
	if k, err := in.Read(buf); k != 1 || err != nil || buf[0] != ctrlC || left != 0 || in.left.Load() {
		t.Fatalf("ctrl-c while connected must reach Claude: %d %v left=%d", k, err, left)
	}
	n.shown = true
	in = &leaveWhileDown{r: strings.NewReader("ab\x03"), notice: n, leave: func() { left++ }}
	if k, err := in.Read(buf); k != 0 || err != io.EOF || left != 1 || !in.left.Load() {
		t.Fatalf("ctrl-c while the link is down must leave: %d %v left=%d", k, err, left)
	}
	in = &leaveWhileDown{r: strings.NewReader("hi"), notice: n, leave: func() { left++ }}
	if k, err := in.Read(buf); k != 2 || err != nil || left != 1 {
		t.Fatalf("typing while the link is down is kept: %d %v", k, err)
	}
	if !strings.Contains(linkLostBanner("mossy-oak", 120), "ctrl-c leaves") {
		t.Fatal("the banner does not say how to leave")
	}
}
