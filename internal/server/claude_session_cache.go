package server

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
)

const (
	sessionCacheFreshFor   = 2 * time.Second
	sessionCacheWatchedFor = 30 * time.Second
	sessionCacheForgetAt   = 24 * time.Hour
	sessionCacheColdWait   = 250 * time.Millisecond
	sessionCacheTick       = time.Second
)

type sessionListing func(context.Context, api.Sandbox) ([]api.ClaudeSession, error)

type sessionCache struct {
	mu      sync.Mutex
	entries map[string]*sessionCacheEntry
}

type sessionCacheEntry struct {
	sandbox    api.Sandbox
	sessions   []api.ClaudeSession
	err        error
	generation uint64
	loaded     uint64
	loadedBoot time.Time
	hasData    bool
	fetchedAt  time.Time
	readAt     time.Time
	refreshing chan struct{}
}

func bootOf(sb api.Sandbox) time.Time {
	if sb.StartedAt == nil {
		return time.Time{}
	}
	return *sb.StartedAt
}

func (c *sessionCache) entry(sb api.Sandbox) *sessionCacheEntry {
	if c.entries == nil {
		c.entries = map[string]*sessionCacheEntry{}
	}
	e, ok := c.entries[sb.ID]
	if !ok {
		e = &sessionCacheEntry{generation: 1}
		c.entries[sb.ID] = e
	}
	e.sandbox = sb
	return e
}

func (c *sessionCache) get(ctx context.Context, sb api.Sandbox, list sessionListing) ([]api.ClaudeSession, error) {
	for {
		c.mu.Lock()
		e := c.entry(sb)
		cold := time.Since(e.readAt) > sessionCacheWatchedFor
		e.readAt = time.Now()
		if e.loaded == e.generation && !e.loadedBoot.Equal(bootOf(sb)) {
			e.generation++
		}
		if e.loaded == e.generation {
			if time.Since(e.fetchedAt) <= sessionCacheFreshFor {
				return c.snapshot(e)
			}
			done := c.refresh(e, list)
			if !cold {
				return c.snapshot(e)
			}
			c.mu.Unlock()
			select {
			case <-done:
			case <-time.After(sessionCacheColdWait):
			case <-ctx.Done():
			}
			c.mu.Lock()
			return c.snapshot(e)
		}
		done := c.refresh(e, list)
		c.mu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (c *sessionCache) snapshot(e *sessionCacheEntry) ([]api.ClaudeSession, error) {
	defer c.mu.Unlock()
	return slices.Clone(e.sessions), e.err
}

func (c *sessionCache) refresh(e *sessionCacheEntry, list sessionListing) chan struct{} {
	if e.refreshing != nil {
		return e.refreshing
	}
	done := make(chan struct{})
	e.refreshing = done
	generation, sb := e.generation, e.sandbox
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), sessionListTimeout)
		defer cancel()
		sessions, err := list(ctx, sb)
		c.mu.Lock()
		defer c.mu.Unlock()
		switch {
		case err == nil:
			e.sessions, e.err, e.hasData = sessions, nil, true
		case !e.hasData:
			e.sessions, e.err = nil, err
		}
		e.loaded = generation
		e.loadedBoot = bootOf(sb)
		e.fetchedAt = time.Now()
		e.refreshing = nil
		close(done)
	}()
	return done
}

func (c *sessionCache) invalidate(sandboxID string, list sessionListing) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[sandboxID]
	if !ok {
		return
	}
	e.generation++
	c.refresh(e, list)
}

func (c *sessionCache) keepWarm(list sessionListing) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	for id, e := range c.entries {
		idle := now.Sub(e.readAt)
		switch {
		case idle > sessionCacheForgetAt && e.refreshing == nil:
			delete(c.entries, id)
		case idle < sessionCacheWatchedFor && now.Sub(e.fetchedAt) > sessionCacheFreshFor:
			c.refresh(e, list)
		}
	}
}

func (s *Server) keepSessionsWarmLoop(ctx context.Context) {
	ticker := time.NewTicker(sessionCacheTick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.sessionCache.keepWarm(s.sandboxSessions)
		}
	}
}

func (s *Server) cachedSandboxSessions(ctx context.Context, sb api.Sandbox) ([]api.ClaudeSession, error) {
	return s.sessionCache.get(ctx, sb, s.sandboxSessions)
}

func (s *Server) sessionsChanged(sandboxID string) {
	s.sessionCache.invalidate(sandboxID, s.sandboxSessions)
}
