package resume

import (
	"crypto/rand"
	"encoding/hex"
	"net"
	"sync"
	"time"
)

type Registry struct {
	linger   time.Duration
	mu       sync.Mutex
	sessions map[string]*Session
	once     sync.Once
}

func NewRegistry(linger time.Duration) *Registry {
	return &Registry{linger: linger, sessions: map[string]*Session{}}
}

func (r *Registry) Open() (string, *Session) {
	r.once.Do(func() { go r.sweep() })
	var raw [16]byte
	rand.Read(raw[:])
	id := hex.EncodeToString(raw[:])
	s := newSession()
	r.mu.Lock()
	r.sessions[id] = s
	r.mu.Unlock()
	go func() {
		<-s.Done()
		r.mu.Lock()
		delete(r.sessions, id)
		r.mu.Unlock()
	}()
	return id, s
}

func (r *Registry) Serve(id string, peerReceived uint64, t net.Conn, accept func(received uint64) error) error {
	r.mu.Lock()
	s, ok := r.sessions[id]
	r.mu.Unlock()
	if !ok {
		return ErrExpired
	}
	if err := accept(s.takeover()); err != nil {
		return err
	}
	detached, err := s.attach(t, peerReceived)
	if err != nil {
		return err
	}
	select {
	case <-detached:
	case <-s.Done():
	}
	return nil
}

func (r *Registry) sweep() {
	tick := time.NewTicker(r.linger / 10)
	defer tick.Stop()
	for range tick.C {
		r.mu.Lock()
		var idle []*Session
		for _, s := range r.sessions {
			if since, detached := s.idleSince(); detached && time.Since(since) > r.linger {
				idle = append(idle, s)
			}
		}
		r.mu.Unlock()
		for _, s := range idle {
			s.fail(ErrExpired)
		}
	}
}
