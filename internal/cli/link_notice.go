package cli

import (
	"fmt"
	"os"
	"sync"
	"time"

	"golang.org/x/term"

	"github.com/anforsm/bat.dev/internal/agentproto"
)

const linkNoticeAfter = 1500 * time.Millisecond

type linkNotice struct {
	sandbox string
	resize  chan agentproto.Resize
	mu      sync.Mutex
	timer   *time.Timer
	shown   bool
	stopped bool
}

func (n *linkNotice) changed(up bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.stopped {
		return
	}
	if !up {
		if n.timer == nil {
			n.timer = time.AfterFunc(linkNoticeAfter, n.show)
		}
		return
	}
	if n.timer != nil {
		n.timer.Stop()
		n.timer = nil
	}
	if n.shown {
		n.shown = false
		fmt.Fprint(os.Stdout, "\x1b7\x1b[1;1H\x1b[2K\x1b8")
		go n.redraw()
	}
}

func (n *linkNotice) show() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.timer == nil || n.stopped {
		return
	}
	n.shown = true
	cols, _, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil {
		cols = 80
	}
	fmt.Fprint(os.Stdout, linkLostBanner(n.sandbox, cols))
}

func linkLostBanner(sandbox string, cols int) string {
	text := clip(" lost the connection to "+sandbox+", reconnecting… what you type is kept ", max(cols-1, 1))
	return "\x1b7\x1b[1;1H\x1b[2K\x1b[7m" + text + "\x1b[0m\x1b8"
}

func (n *linkNotice) redraw() {
	cols, rows, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || rows < 2 {
		return
	}
	for _, size := range []agentproto.Resize{{Rows: rows - 1, Cols: cols}, {Rows: rows, Cols: cols}} {
		select {
		case n.resize <- size:
		case <-time.After(2 * time.Second):
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
}

func (n *linkNotice) stop() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.stopped = true
	if n.timer != nil {
		n.timer.Stop()
		n.timer = nil
	}
}
