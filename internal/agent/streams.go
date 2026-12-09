package agent

import (
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/anforsm/bat.dev/internal/agentproto"
)

type trackedConn struct {
	net.Conn
	stream     atomic.Bool
	reattach   atomic.Bool
	lastActive atomic.Int64
}

func (t *trackedConn) Read(p []byte) (int, error) {
	n, err := t.Conn.Read(p)
	if n > 0 {
		t.touch()
	}
	return n, err
}

func (t *trackedConn) Write(p []byte) (int, error) {
	n, err := t.Conn.Write(p)
	if n > 0 {
		t.touch()
	}
	return n, err
}

func (t *trackedConn) touch() {
	t.lastActive.Store(time.Now().UnixNano())
}

func (t *trackedConn) classify(req agentproto.Request) {
	switch req.Op {
	case agentproto.OpExec, agentproto.OpTCP:
		t.stream.Store(true)
		t.reattach.Store(req.Reattach)
	}
}

func (t *trackedConn) info() streamInfo {
	return streamInfo{reattach: t.reattach.Load(), lastActive: time.Unix(0, t.lastActive.Load())}
}

type streamSet struct {
	mu    sync.Mutex
	conns map[*trackedConn]struct{}
}

func (s *streamSet) add(c net.Conn) *trackedConn {
	t := &trackedConn{Conn: c}
	t.touch()
	s.mu.Lock()
	if s.conns == nil {
		s.conns = map[*trackedConn]struct{}{}
	}
	s.conns[t] = struct{}{}
	s.mu.Unlock()
	return t
}

func (s *streamSet) remove(t *trackedConn) {
	s.mu.Lock()
	delete(s.conns, t)
	s.mu.Unlock()
}

func (s *streamSet) snapshot() []*trackedConn {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*trackedConn, 0, len(s.conns))
	for t := range s.conns {
		out = append(out, t)
	}
	return out
}

func (s *streamSet) handlers() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.conns)
}

func (s *streamSet) open() int {
	n := 0
	for _, t := range s.snapshot() {
		if t.stream.Load() {
			n++
		}
	}
	return n
}

type streamInfo struct {
	reattach   bool
	lastActive time.Time
}

type drainPolicy struct {
	reattachIdle time.Duration
	reattachMax  time.Duration
	max          time.Duration
}

var defaultDrain = drainPolicy{
	reattachIdle: 30 * time.Second,
	reattachMax:  15 * time.Minute,
	max:          24 * time.Hour,
}

func (p drainPolicy) cut(s streamInfo, started, now time.Time) bool {
	elapsed := now.Sub(started)
	if elapsed >= p.max {
		return true
	}
	return s.reattach && (now.Sub(s.lastActive) >= p.reattachIdle || elapsed >= p.reattachMax)
}

func (p drainPolicy) done(handlers int, started, now time.Time) bool {
	return handlers == 0 || now.Sub(started) >= p.max
}

func (s *streamSet) drain(p drainPolicy, tick time.Duration) {
	started := time.Now()
	for {
		now := time.Now()
		if p.done(s.handlers(), started, now) {
			return
		}
		for _, t := range s.snapshot() {
			if p.cut(t.info(), started, now) {
				t.Close()
			}
		}
		time.Sleep(tick)
	}
}
