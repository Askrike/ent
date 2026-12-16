package server

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

type AbuseThresholds struct {
	EgressGBPerDay     float64
	NewAccountEgressGB float64
	NewAccountAge      time.Duration
	CPUPercent         float64
	CPUFor             time.Duration
	SandboxesPerHour   int
}

func DefaultAbuseThresholds() AbuseThresholds {
	return AbuseThresholds{
		EgressGBPerDay:     50,
		NewAccountEgressGB: 5,
		NewAccountAge:      7 * 24 * time.Hour,
		CPUPercent:         90,
		CPUFor:             2 * time.Hour,
		SandboxesPerHour:   10,
	}
}

func (t AbuseThresholds) validate() error {
	if t.EgressGBPerDay < 0 || t.NewAccountEgressGB < 0 || t.NewAccountAge < 0 || t.CPUPercent < 0 || t.CPUPercent > 100 || t.CPUFor < 0 || t.SandboxesPerHour < 0 {
		return fmt.Errorf("abuse thresholds cannot be negative, and the CPU threshold is a percentage")
	}
	return nil
}

func (t AbuseThresholds) view() api.Thresholds {
	return api.Thresholds{
		EgressGBPerDay:     t.EgressGBPerDay,
		NewAccountEgressGB: t.NewAccountEgressGB,
		NewAccountDays:     t.NewAccountAge.Hours() / 24,
		CPUPercent:         t.CPUPercent,
		CPUMinutes:         t.CPUFor.Minutes(),
		SandboxesPerHour:   t.SandboxesPerHour,
	}
}

const (
	gigabyte         = 1 << 30
	abuseCheckEvery  = 5 * time.Minute
	hostSampleMaxGap = 5 * time.Minute
	cpuSampleMinSpan = 5 * time.Second
	usageKept        = 60 * 24 * time.Hour
)

type hostSample struct {
	node  string
	at    time.Time
	stats api.SandboxHostStats
}

type abuseWatch struct {
	mu      sync.Mutex
	last    map[string]hostSample
	hotFrom map[string]time.Time
}

func counterDelta(now, before uint64) uint64 {
	if now < before {
		return now
	}
	return now - before
}

func (s *Server) ingestHostStats(ctx context.Context, nodeID string, stats map[string]api.SandboxHostStats, now time.Time) {
	if len(stats) == 0 {
		return
	}
	recs, err := s.store.ListSandboxes(ctx, nodeID)
	if err != nil {
		s.log.Warn("listing sandboxes for host stats failed", "err", err)
		return
	}
	byID := make(map[string]store.SandboxRecord, len(recs))
	for _, rec := range recs {
		byID[rec.ID] = rec
	}
	var samples []store.ActivitySample
	var hot []store.SandboxRecord
	var hotFor []time.Duration
	w := &s.abuse
	w.mu.Lock()
	if w.last == nil {
		w.last, w.hotFrom = map[string]hostSample{}, map[string]time.Time{}
	}
	for id, cur := range stats {
		rec, ok := byID[id]
		if !ok {
			continue
		}
		prev, seen := w.last[id]
		w.last[id] = hostSample{node: nodeID, at: now, stats: cur}
		if !seen {
			continue
		}
		span := now.Sub(prev.at)
		sample := store.ActivitySample{
			SandboxID:     id,
			UserID:        rec.UserID,
			At:            now,
			SentBytes:     int64(counterDelta(cur.SentBytes, prev.stats.SentBytes)),
			ReceivedBytes: int64(counterDelta(cur.ReceivedBytes, prev.stats.ReceivedBytes)),
		}
		cpuMicros := counterDelta(cur.CPUMicros, prev.stats.CPUMicros)
		sample.CPUSeconds = float64(cpuMicros) / 1e6
		samples = append(samples, sample)
		if span < cpuSampleMinSpan || span > hostSampleMaxGap || rec.CPUs <= 0 || s.cfg.Abuse.CPUPercent <= 0 || s.cfg.Abuse.CPUFor <= 0 {
			continue
		}
		percent := float64(cpuMicros) / float64(span.Microseconds()) / float64(rec.CPUs) * 100
		if percent < s.cfg.Abuse.CPUPercent {
			delete(w.hotFrom, id)
			continue
		}
		from, already := w.hotFrom[id]
		if !already {
			w.hotFrom[id] = prev.at
			from = prev.at
		}
		if now.Sub(from) >= s.cfg.Abuse.CPUFor {
			hot = append(hot, rec)
			hotFor = append(hotFor, now.Sub(from))
		}
	}
	for id, sample := range w.last {
		if _, ok := stats[id]; !ok && sample.node == nodeID {
			delete(w.last, id)
			delete(w.hotFrom, id)
		}
	}
	w.mu.Unlock()
	if err := s.store.AddActivity(ctx, samples); err != nil {
		s.log.Warn("recording sandbox activity failed", "err", err)
	}
	for i, rec := range hot {
		s.raiseFlag(ctx, rec, api.FlagSustainedCPU, fmt.Sprintf("CPU above %s%% of its %d vCPU for %s", trimFloat(s.cfg.Abuse.CPUPercent), rec.CPUs, roughDuration(hotFor[i])), now)
	}
}

func (s *Server) raiseFlag(ctx context.Context, rec store.SandboxRecord, kind, reason string, now time.Time) {
	if rec.Admin {
		return
	}
	if owner, err := s.store.User(ctx, rec.UserID); err == nil && owner.Admin {
		return
	}
	raised, err := s.store.RaiseFlag(ctx, api.AbuseFlag{SandboxID: rec.ID, SandboxName: rec.Name, UserID: rec.UserID, Kind: kind, Reason: reason}, now)
	if err != nil {
		s.log.Warn("raising an abuse flag failed", "sandbox", rec.Name, "err", err)
		return
	}
	if raised {
		s.log.Warn("flagged a sandbox", "sandbox", rec.Name, "owner", rec.Owner, "kind", kind, "reason", reason)
		s.events.Publish(api.Event{Type: "admin.flag", AdminOnly: true})
		s.notifyFlag(ctx, rec, kind, reason)
	}
}

func (s *Server) notifyFlag(ctx context.Context, rec store.SandboxRecord, kind, reason string) {
	subs, err := s.store.PushSubscriptions(ctx)
	if err != nil {
		return
	}
	title := "Flagged: " + rec.Name
	if rec.Owner != "" {
		title += " (@" + rec.Owner + ")"
	}
	body := "Suspend them or dismiss it in Admin."
	if reason != "" {
		body = strings.ToUpper(reason[:1]) + reason[1:] + ". " + body
	}
	msg := pushMessage{Title: title, Body: clip(body, pushBodyLimit), URL: "/admin", Tag: "flag/" + rec.ID + "/" + kind}
	admins := map[string]bool{}
	for _, sub := range subs {
		admin, seen := admins[sub.UserID]
		if !seen {
			u, err := s.store.User(ctx, sub.UserID)
			admin = err == nil && u.Admin && !u.Suspended()
			admins[sub.UserID] = admin
		}
		if !admin {
			continue
		}
		if err := s.deliver(ctx, sub, msg); err != nil {
			s.log.Warn("flag push failed", "sandbox", rec.Name, "err", err)
		}
	}
}

func (s *Server) abuseLoop(ctx context.Context) {
	tick := time.NewTicker(abuseCheckEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.checkAbuse(ctx, time.Now())
		}
	}
}

func (s *Server) checkAbuse(ctx context.Context, now time.Time) {
	t := s.cfg.Abuse
	recs, err := s.store.ListSandboxes(ctx, "")
	if err != nil {
		s.log.Warn("abuse check failed", "err", err)
		return
	}
	byID := make(map[string]store.SandboxRecord, len(recs))
	for _, rec := range recs {
		byID[rec.ID] = rec
	}
	if t.EgressGBPerDay > 0 || t.NewAccountEgressGB > 0 {
		sent, err := s.store.SentBytesSince(ctx, "", now.Add(-24*time.Hour))
		if err != nil {
			s.log.Warn("abuse check failed", "err", err)
		}
		for id, bytes := range sent {
			rec, ok := byID[id]
			if !ok {
				continue
			}
			gb := float64(bytes) / gigabyte
			if t.EgressGBPerDay > 0 && gb >= t.EgressGBPerDay {
				s.raiseFlag(ctx, rec, api.FlagEgress, fmt.Sprintf("sent %s GB in the last 24 hours", trimFloat(gb)), now)
				continue
			}
			if t.NewAccountEgressGB > 0 && gb >= t.NewAccountEgressGB {
				owner, err := s.store.User(ctx, rec.UserID)
				if err == nil && now.Sub(owner.CreatedAt) < t.NewAccountAge {
					s.raiseFlag(ctx, rec, api.FlagNewAccountEgress, fmt.Sprintf("sent %s GB in the last 24 hours from an account %s old", trimFloat(gb), roughDuration(now.Sub(owner.CreatedAt))), now)
				}
			}
		}
	}
	if t.SandboxesPerHour > 0 {
		bursts, err := s.store.CreationBursts(ctx, now.Add(-time.Hour), t.SandboxesPerHour)
		if err != nil {
			s.log.Warn("abuse check failed", "err", err)
		}
		for _, b := range bursts {
			rec, ok := byID[b.LastSandboxID]
			if !ok {
				rec = store.SandboxRecord{Sandbox: api.Sandbox{ID: b.LastSandboxID, Name: b.LastSandboxID, UserID: b.UserID}}
			}
			s.raiseFlag(ctx, rec, api.FlagCreationBurst, fmt.Sprintf("created %d sandboxes in the last hour", b.Count), now)
		}
	}
	for _, prune := range []func(context.Context, time.Time) error{s.store.PruneActivity, s.store.PruneAudit, s.store.PruneDailyCounts} {
		if err := prune(ctx, now); err != nil {
			s.log.Warn("pruning admin history failed", "err", err)
		}
	}
	if err := s.store.PruneSandboxCreations(ctx, now.Add(-24*time.Hour)); err != nil {
		s.log.Warn("pruning admin history failed", "err", err)
	}
	if !s.ext.exportUsage {
		if err := s.store.PruneUsage(ctx, now.Add(-usageKept)); err != nil {
			s.log.Warn("pruning usage failed", "err", err)
		}
	}
}

func trimFloat(v float64) string {
	if v >= 10 || v == math.Trunc(v) {
		return fmt.Sprintf("%.0f", v)
	}
	return fmt.Sprintf("%.1f", v)
}

func roughDuration(d time.Duration) string {
	switch {
	case d >= 48*time.Hour:
		return fmt.Sprintf("%d days", int(d.Hours()/24))
	case d >= time.Hour:
		h := int(d.Hours())
		if m := int(d.Minutes()) % 60; m > 0 {
			return fmt.Sprintf("%dh %dm", h, m)
		}
		return fmt.Sprintf("%dh", h)
	}
	return fmt.Sprintf("%dm", int(d.Minutes()))
}
