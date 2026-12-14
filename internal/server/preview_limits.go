package server

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const (
	maxSharedPortsPerSandbox = 20
	maxSharedPortsPerUser    = 60
	newCertificatesPerHour   = 20
	newCertificatesPerWeek   = 45
	certificateGrantMemory   = time.Hour
)

type certificateBudget struct {
	mu      sync.Mutex
	issued  []time.Time
	granted map[string]time.Time
}

func (b *certificateBudget) prune(now time.Time) {
	b.issued = slices.DeleteFunc(b.issued, func(t time.Time) bool { return now.Sub(t) >= 7*24*time.Hour })
	for host, at := range b.granted {
		if now.Sub(at) >= certificateGrantMemory {
			delete(b.granted, host)
		}
	}
}

func (b *certificateBudget) waitLocked(host string, now time.Time) time.Duration {
	b.prune(now)
	if _, ok := b.granted[host]; ok {
		return 0
	}
	var wait time.Duration
	for _, window := range []struct {
		span  time.Duration
		limit int
	}{{time.Hour, newCertificatesPerHour}, {7 * 24 * time.Hour, newCertificatesPerWeek}} {
		var inside []time.Time
		for _, t := range b.issued {
			if now.Sub(t) < window.span {
				inside = append(inside, t)
			}
		}
		if len(inside) >= window.limit {
			wait = max(wait, inside[len(inside)-window.limit].Add(window.span).Sub(now))
		}
	}
	return wait
}

func (b *certificateBudget) wait(host string, now time.Time) time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.waitLocked(host, now)
}

func (b *certificateBudget) take(host string, now time.Time) time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	if wait := b.waitLocked(host, now); wait > 0 {
		return wait
	}
	if _, ok := b.granted[host]; ok {
		return 0
	}
	if b.granted == nil {
		b.granted = map[string]time.Time{}
	}
	b.granted[host] = now
	b.issued = append(b.issued, now)
	return 0
}

func certificateLimitMessage(wait time.Duration) string {
	return fmt.Sprintf("ent has asked for as many new preview certificates as it allows itself (%d an hour, %d a week) so Let's Encrypt keeps issuing them; try again in %s", newCertificatesPerHour, newCertificatesPerWeek, wait.Round(time.Minute).String())
}

func (s *Server) previewHost(id string, port int) string {
	return fmt.Sprintf("%s-%d.%s", id, port, s.cfg.PreviewDomain)
}

func (s *Server) checkNewSharedPort(ctx context.Context, rec store.SandboxRecord, port int) error {
	if slices.ContainsFunc(rec.Ports, func(p api.Port) bool { return p.Port == port }) {
		return nil
	}
	if len(rec.Ports) >= maxSharedPortsPerSandbox {
		return failWith(http.StatusConflict, fmt.Sprintf("%s already shares %d ports, the most one sandbox can; stop sharing one first with 'ent unhost' or from the dashboard", rec.Name, maxSharedPortsPerSandbox))
	}
	owned, err := s.store.ListUserSandboxes(ctx, rec.UserID)
	if err != nil {
		return err
	}
	shared := 0
	for _, sb := range owned {
		shared += len(sb.Ports)
	}
	if shared >= maxSharedPortsPerUser {
		return failWith(http.StatusConflict, fmt.Sprintf("your sandboxes already share %d ports, the most one person can; stop sharing some first with 'ent unhost' or from the dashboard", maxSharedPortsPerUser))
	}
	if s.certificates.Load() != nil {
		host := s.previewHost(rec.ID, port)
		if s.hasCachedCertificate(host) {
			return nil
		}
		if wait := s.newCertificates.wait(host, time.Now()); wait > 0 {
			return failWith(http.StatusTooManyRequests, certificateLimitMessage(wait))
		}
	}
	return nil
}
