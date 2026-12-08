package resume

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"github.com/anforsm/bat.dev/internal/agentproto"
)

const (
	frameData agentproto.FrameType = iota + 1
	frameAck
	frameClose
)

const (
	window     = 4 << 20
	chunkSize  = 32 << 10
	closeGrace = 3 * time.Second
)

var (
	ErrExpired    = errors.New("session expired")
	errBadOffset  = errors.New("peer resumed from an offset this session no longer has")
	errOverflow   = errors.New("peer sent more than the window allows")
	errBadAckSize = errors.New("malformed control frame")
)

type Session struct {
	mu   sync.Mutex
	cond *sync.Cond

	out     []byte
	outBase uint64
	sent    uint64

	in            []byte
	received      uint64
	consumed      uint64
	ackedConsumed uint64
	needAck       bool

	localClosed bool
	closeSent   bool
	peerEOF     bool

	transport    net.Conn
	gen          uint64
	detachedAt   time.Time
	finished     bool
	failure      error
	done         chan struct{}
	onDetach     func()
	detachSignal chan struct{}
}

func newSession() *Session {
	s := &Session{done: make(chan struct{}), detachedAt: time.Now()}
	s.cond = sync.NewCond(&s.mu)
	return s
}

func (s *Session) Done() <-chan struct{} {
	return s.done
}

func (s *Session) Read(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for len(s.in) == 0 {
		switch {
		case s.failure != nil:
			return 0, s.failure
		case s.peerEOF:
			return 0, io.EOF
		case s.localClosed:
			return 0, net.ErrClosed
		}
		s.cond.Wait()
	}
	n := copy(p, s.in)
	s.in = s.in[n:]
	s.consumed += uint64(n)
	s.cond.Broadcast()
	return n, nil
}

func (s *Session) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	written := 0
	for len(p) > 0 {
		for len(s.out) >= window && !s.localClosed && s.failure == nil {
			s.cond.Wait()
		}
		if s.failure != nil {
			return written, s.failure
		}
		if s.localClosed {
			return written, net.ErrClosed
		}
		n := min(len(p), window-len(s.out))
		s.out = append(s.out, p[:n]...)
		p = p[n:]
		written += n
		s.cond.Broadcast()
	}
	return written, nil
}

func (s *Session) Close() error {
	s.mu.Lock()
	if s.localClosed {
		s.mu.Unlock()
		return nil
	}
	s.localClosed = true
	s.discardInbound()
	attached := s.transport != nil
	s.cond.Broadcast()
	s.mu.Unlock()
	if attached {
		select {
		case <-s.done:
		case <-time.After(closeGrace):
		}
	}
	return nil
}

func (s *Session) discardInbound() {
	s.consumed += uint64(len(s.in))
	s.in = nil
}

func (s *Session) LocalAddr() net.Addr              { return sessionAddr{} }
func (s *Session) RemoteAddr() net.Addr             { return sessionAddr{} }
func (s *Session) SetDeadline(time.Time) error      { return nil }
func (s *Session) SetReadDeadline(time.Time) error  { return nil }
func (s *Session) SetWriteDeadline(time.Time) error { return nil }

type sessionAddr struct{}

func (sessionAddr) Network() string { return "bat-resume" }
func (sessionAddr) String() string  { return "bat-resume" }

func (s *Session) takeover() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.detachLocked()
	return s.received
}

func (s *Session) attach(t net.Conn, peerReceived uint64) (<-chan struct{}, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.finished {
		t.Close()
		if s.failure != nil {
			return nil, s.failure
		}
		return nil, net.ErrClosed
	}
	s.detachLocked()
	if peerReceived < s.outBase || peerReceived > s.outBase+uint64(len(s.out)) {
		t.Close()
		s.failLocked(errBadOffset)
		return nil, errBadOffset
	}
	s.gen++
	s.transport = t
	s.sent = peerReceived
	s.closeSent = false
	s.needAck = true
	s.detachedAt = time.Time{}
	signal := make(chan struct{})
	s.detachSignal = signal
	go s.sendLoop(t, s.gen)
	go s.receiveLoop(t, s.gen)
	s.cond.Broadcast()
	return signal, nil
}

func (s *Session) detach(gen uint64) {
	s.mu.Lock()
	if s.gen != gen || s.transport == nil {
		s.mu.Unlock()
		return
	}
	s.detachLocked()
	if s.readyToFinishLocked() {
		s.finishLocked()
	}
	notify := s.onDetach
	finished := s.finished
	s.mu.Unlock()
	if notify != nil && !finished {
		notify()
	}
}

func (s *Session) detachLocked() {
	if s.transport == nil {
		return
	}
	s.transport.Close()
	s.transport = nil
	s.gen++
	s.detachedAt = time.Now()
	close(s.detachSignal)
	s.detachSignal = nil
	s.cond.Broadcast()
}

func (s *Session) fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failLocked(err)
}

func (s *Session) failLocked(err error) {
	if s.finished {
		return
	}
	s.failure = err
	s.finishLocked()
}

func (s *Session) endAfterLostPeer(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.localClosed && s.peerEOF {
		if !s.finished {
			s.finishLocked()
		}
		return
	}
	s.failLocked(err)
}

func (s *Session) finishLocked() {
	s.finished = true
	s.detachLocked()
	close(s.done)
	s.cond.Broadcast()
}

func (s *Session) idleSince() (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.detachedAt, s.transport == nil && !s.finished
}

func (s *Session) readyToFinishLocked() bool {
	return s.localClosed && s.closeSent && s.peerEOF && len(s.out) == 0 && !s.needAck && s.ackedConsumed == s.consumed
}

func (s *Session) sendLoop(t net.Conn, gen uint64) {
	fw := agentproto.NewFrameWriter(t)
	var word [8]byte
	for {
		s.mu.Lock()
		var frame agentproto.FrameType
		var payload []byte
		for frame == 0 {
			if s.gen != gen || s.finished {
				s.mu.Unlock()
				return
			}
			end := s.outBase + uint64(len(s.out))
			switch {
			case s.needAck || s.consumed != s.ackedConsumed:
				s.needAck = false
				s.ackedConsumed = s.consumed
				binary.BigEndian.PutUint64(word[:], s.consumed)
				frame, payload = frameAck, word[:]
			case s.sent < end:
				from := s.sent - s.outBase
				n := min(uint64(chunkSize), end-s.sent)
				payload = append([]byte(nil), s.out[from:from+n]...)
				s.sent += n
				frame = frameData
			case s.localClosed && !s.closeSent:
				s.closeSent = true
				binary.BigEndian.PutUint64(word[:], end)
				frame, payload = frameClose, word[:]
			case s.readyToFinishLocked():
				s.finishLocked()
				s.mu.Unlock()
				return
			default:
				s.cond.Wait()
			}
		}
		s.mu.Unlock()
		if err := fw.Write(frame, payload); err != nil {
			s.detach(gen)
			return
		}
	}
}

func (s *Session) receiveLoop(t net.Conn, gen uint64) {
	for {
		typ, payload, err := agentproto.ReadFrame(t)
		if err != nil {
			s.detach(gen)
			return
		}
		s.mu.Lock()
		if s.gen != gen {
			s.mu.Unlock()
			return
		}
		err = s.applyLocked(typ, payload)
		if err != nil {
			s.failLocked(err)
			s.mu.Unlock()
			return
		}
		s.cond.Broadcast()
		s.mu.Unlock()
	}
}

func (s *Session) applyLocked(typ agentproto.FrameType, payload []byte) error {
	switch typ {
	case frameData:
		s.received += uint64(len(payload))
		if s.localClosed {
			s.consumed += uint64(len(payload))
			return nil
		}
		if len(s.in)+len(payload) > window {
			return errOverflow
		}
		s.in = append(s.in, payload...)
	case frameAck:
		if len(payload) != 8 {
			return errBadAckSize
		}
		acked := binary.BigEndian.Uint64(payload)
		if acked > s.outBase {
			drop := acked - s.outBase
			if drop > uint64(len(s.out)) {
				return errBadOffset
			}
			s.out = s.out[drop:]
			s.outBase = acked
			if len(s.out) == 0 {
				s.out = nil
			}
		}
	case frameClose:
		if len(payload) != 8 {
			return errBadAckSize
		}
		if binary.BigEndian.Uint64(payload) == s.received {
			s.peerEOF = true
		}
	}
	return nil
}
