package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/Askrike/ent/internal/api"
)

type Broker struct {
	mu   sync.Mutex
	subs map[chan api.Event]struct{}
}

func NewBroker() *Broker {
	return &Broker{subs: map[chan api.Event]struct{}{}}
}

func (b *Broker) Subscribe() chan api.Event {
	ch := make(chan api.Event, 64)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	return ch
}

func (b *Broker) Unsubscribe(ch chan api.Event) {
	b.mu.Lock()
	delete(b.subs, ch)
	b.mu.Unlock()
}

func (b *Broker) Publish(e api.Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs {
		select {
		case ch <- e:
		default:
			delete(b.subs, ch)
			close(ch)
		}
	}
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	hello, _ := json.Marshal(map[string]string{"version": versionString()})
	fmt.Fprintf(w, ": connected\n\nevent: hello\ndata: %s\n\n", hello)
	flusher.Flush()
	p := principalFrom(r.Context())
	ch := s.events.Subscribe()
	defer s.events.Unsubscribe(ch)
	tick := time.NewTicker(20 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
			fmt.Fprint(w, "event: ping\ndata: {}\n\n")
			flusher.Flush()
		case e, open := <-ch:
			if !open {
				return
			}
			e, ok := s.eventFor(r.Context(), p, e)
			if !ok {
				continue
			}
			b, _ := json.Marshal(e)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.Type, b)
			flusher.Flush()
		}
	}
}

func (s *Server) eventFor(ctx context.Context, p principal, e api.Event) (api.Event, bool) {
	if e.AdminOnly && !p.admin() {
		return e, false
	}
	if shared, ok := s.sharedEventFor(ctx, p, e); ok {
		e = shared
	} else {
		if e.Sandbox != nil && !p.admin() && e.Sandbox.UserID != p.user.ID {
			return e, false
		}
		if e.UserID != "" && !p.admin() && e.UserID != p.user.ID {
			return e, false
		}
	}
	if e.Node != nil && !p.admin() {
		member := memberNodeView(*e.Node)
		e.Node = &member
	}
	return e, true
}

func (s *Server) publishSandbox(id string) {
	rec, err := s.store.Sandbox(context.Background(), id)
	if err != nil {
		s.previewConns.closeSandbox(id)
		s.tcpConns.closeSandbox(id)
		owner, known := s.sandboxOwners.LoadAndDelete(id)
		if !known {
			owner = unknownOwner
		}
		s.events.Publish(api.Event{Type: "sandbox.deleted", Deleted: id, UserID: owner.(string)})
		return
	}
	s.sandboxOwners.Store(id, rec.UserID)
	if rec.TemplateCopy() {
		s.publishTemplate(rec.BackingFor)
		return
	}
	sb := s.sandboxView(rec)
	s.events.Publish(api.Event{Type: "sandbox", Sandbox: &sb})
}

func (s *Server) publishNode(id string) {
	n, err := s.nodeView(context.Background(), id)
	if err != nil {
		s.events.Publish(api.Event{Type: "node.deleted", Deleted: id})
		return
	}
	s.events.Publish(api.Event{Type: "node", Node: &n})
}
