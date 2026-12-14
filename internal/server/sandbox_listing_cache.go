package server

import (
	"context"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/Askrike/ent/internal/api"
)

const (
	listingCacheForgetAt = 24 * time.Hour
	listingCacheTick     = time.Second
)

type listingPolicy struct {
	freshFor   time.Duration
	watchedFor time.Duration
	maxStale   time.Duration
	timeout    time.Duration
}

var (
	sessionListingPolicy = listingPolicy{freshFor: 2 * time.Second, watchedFor: 30 * time.Second, maxStale: 30 * time.Second, timeout: sessionListTimeout}
)

type sandboxListing[T any] func(context.Context, api.Sandbox) ([]T, error)

type listingCache[T any] struct {
	list    sandboxListing[T]
	policy  listingPolicy
	changed func(sandboxID string, items []T)
	loaded  func(sandboxID string, items []T)
	mu      sync.Mutex
	entries map[string]*listingCacheEntry[T]
}

type listingCacheEntry[T any] struct {
	sandbox    api.Sandbox
	items      []T
	err        error
	generation uint64
	loaded     uint64
	loadedBoot time.Time
	hasData    bool
	fetchedAt  time.Time
	readAt     time.Time
	refreshing chan struct{}
}

func newListingCache[T any](list sandboxListing[T], policy listingPolicy) *listingCache[T] {
	return &listingCache[T]{list: list, policy: policy, entries: map[string]*listingCacheEntry[T]{}}
}

func bootOf(sb api.Sandbox) time.Time {
	if sb.StartedAt == nil {
		return time.Time{}
	}
	return *sb.StartedAt
}

func (c *listingCache[T]) entry(sb api.Sandbox) *listingCacheEntry[T] {
	e, ok := c.entries[sb.ID]
	if !ok {
		e = &listingCacheEntry[T]{generation: 1}
		c.entries[sb.ID] = e
	}
	e.sandbox = sb
	return e
}

func (c *listingCache[T]) get(ctx context.Context, sb api.Sandbox) ([]T, error) {
	for {
		c.mu.Lock()
		e := c.entry(sb)
		e.readAt = time.Now()
		if e.loaded == e.generation && (!e.loadedBoot.Equal(bootOf(sb)) || time.Since(e.fetchedAt) > c.policy.maxStale) {
			e.generation++
		}
		if e.loaded == e.generation {
			if time.Since(e.fetchedAt) > c.policy.freshFor {
				c.refresh(e)
			}
			return c.snapshot(e)
		}
		done := c.refresh(e)
		c.mu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (c *listingCache[T]) snapshot(e *listingCacheEntry[T]) ([]T, error) {
	defer c.mu.Unlock()
	return slices.Clone(e.items), e.err
}

func (c *listingCache[T]) refresh(e *listingCacheEntry[T]) chan struct{} {
	if e.refreshing != nil {
		return e.refreshing
	}
	done := make(chan struct{})
	e.refreshing = done
	generation, sb := e.generation, e.sandbox
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), c.policy.timeout)
		defer cancel()
		items, err := c.list(ctx, sb)
		c.mu.Lock()
		defer c.mu.Unlock()
		switch {
		case err == nil:
			if e.hasData && c.changed != nil && !reflect.DeepEqual(e.items, items) {
				go c.changed(sb.ID, slices.Clone(items))
			}
			if !e.hasData && c.loaded != nil {
				go c.loaded(sb.ID, slices.Clone(items))
			}
			e.items, e.err, e.hasData = items, nil, true
		case !e.hasData:
			e.items, e.err = nil, err
		}
		e.loaded = generation
		e.loadedBoot = bootOf(sb)
		e.fetchedAt = time.Now()
		e.refreshing = nil
		close(done)
	}()
	return done
}

func (c *listingCache[T]) invalidate(sandboxID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[sandboxID]
	if !ok {
		return
	}
	e.generation++
	c.refresh(e)
}

func (c *listingCache[T]) keepWarm() {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	for id, e := range c.entries {
		idle := now.Sub(e.readAt)
		switch {
		case idle > listingCacheForgetAt && e.refreshing == nil:
			delete(c.entries, id)
		case idle < c.policy.watchedFor && now.Sub(e.fetchedAt) > c.policy.freshFor:
			c.refresh(e)
		}
	}
}

func (s *Server) keepListingsWarmLoop(ctx context.Context) {
	ticker := time.NewTicker(listingCacheTick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.sessionCache.keepWarm()
		}
	}
}

func (s *Server) cachedSandboxSessions(ctx context.Context, sb api.Sandbox) ([]api.ClaudeSession, error) {
	return s.sessionCache.get(ctx, sb)
}

func (s *Server) sessionsChanged(sandboxID string) {
	s.sessionCache.invalidate(sandboxID)
}

func (s *Server) sessionListingChanged(sandboxID string, sessions []api.ClaudeSession) {
	s.rememberSessionTitles(sandboxID, sessions)
	s.publishSessions(sandboxID)
	s.retryDeliveryOnStatusChange(sandboxID, sessions)
}

func (s *Server) retryDeliveryOnStatusChange(sandboxID string, sessions []api.ClaudeSession) {
	ctx := context.Background()
	for _, session := range sessions {
		if !session.Running || (session.Working && !session.Waiting) {
			continue
		}
		rec, err := s.store.SessionByClaude(ctx, sandboxID, session.ID)
		if err != nil {
			continue
		}
		if open, err := s.store.OpenMessageCount(ctx, rec.ID); err == nil && open > 0 {
			s.kickDelivery(ctx, rec.ID)
		}
	}
}

func (s *Server) publishSessions(sandboxID string) {
	owner := unknownOwner
	if rec, err := s.store.Sandbox(context.Background(), sandboxID); err == nil {
		owner = rec.UserID
	}
	s.events.Publish(api.Event{Type: "sessions", SandboxID: sandboxID, UserID: owner})
}

func (s *Server) publishSessionDeleted(sandboxID, sessionID string) {
	owner := unknownOwner
	if rec, err := s.store.Sandbox(context.Background(), sandboxID); err == nil {
		owner = rec.UserID
	}
	s.events.Publish(api.Event{Type: "session.deleted", SandboxID: sandboxID, Deleted: sessionID, UserID: owner})
}

func (s *Server) rememberSessionTitles(sandboxID string, sessions []api.ClaudeSession) {
	titles := map[string]string{}
	for _, session := range sessions {
		if session.Title != "" {
			titles[session.ID] = session.Title
		}
	}
	if len(titles) == 0 {
		return
	}
	if err := s.store.SetSessionTitles(context.Background(), sandboxID, titles); err != nil {
		s.log.Warn("remember session titles", "sandbox", sandboxID, "err", err)
	}
}
