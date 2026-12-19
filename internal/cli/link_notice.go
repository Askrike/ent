package cli

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/term"

	"github.com/Askrike/ent/internal/agentproto"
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
	text := clip(" lost the connection to "+sandbox+", reconnecting… what you type is kept · ctrl-c leaves ", max(cols-1, 1))
	return "\x1b7\x1b[1;1H\x1b[2K\x1b[7m" + text + "\x1b[0m\x1b8"
}

func (n *linkNotice) down() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.shown && !n.stopped
}

type leaveWhileDown struct {
	r      io.Reader
	notice *linkNotice
	leave  func()
	left   atomic.Bool
}

func (l *leaveWhileDown) Read(p []byte) (int, error) {
	n, err := l.r.Read(p)
	if n > 0 && l.notice.down() && bytes.IndexByte(p[:n], ctrlC) >= 0 {
		l.left.Store(true)
		l.leave()
		return 0, io.EOF
	}
	return n, err
}

const ctrlC = 0x03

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
