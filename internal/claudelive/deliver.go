package claudelive

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/tuipane"
)

type Deliverer struct {
	Env           Env
	Term          Terminal
	Push          func(socket string, p ChannelPush) error
	Now           func() time.Time
	Poll          time.Duration
	ConfirmWithin time.Duration
	IdleWithin    time.Duration
	SeenWithin    time.Duration
}

func NewDeliverer() *Deliverer {
	return &Deliverer{
		Env:           DefaultEnv(),
		Term:          Tmux{},
		Push:          PushToChannel,
		Now:           time.Now,
		Poll:          200 * time.Millisecond,
		ConfirmWithin: 5 * time.Second,
		IdleWithin:    10 * time.Second,
		SeenWithin:    time.Minute,
	}
}

func ValidateDeliver(req api.DeliverRequest) error {
	switch {
	case req.ClaudeID == "":
		return errors.New("claudeId is required")
	case req.MessageID == "":
		return errors.New("messageId is required")
	case req.Text == "":
		return errors.New("text is required")
	}
	return nil
}

func (d *Deliverer) wanted(req api.DeliverRequest, route Route) Wanted {
	w := Wanted{MessageID: req.MessageID, PasteText: req.Text, Since: req.Since}
	if route == RouteChannel {
		w.PasteText = ""
	}
	if pastedAt, ok := d.pastedAt(req.MessageID); ok && IsSlashCommand(req.Text) {
		w.CommandPasted = pastedAt
	}
	return w
}

func (d *Deliverer) lookup(req api.DeliverRequest, route Route) Match {
	return ScanTranscriptFile(d.Env.Transcript(req.ClaudeID), d.wanted(req, route))
}

func settled(m Match, route Route, pid int) (api.DeliverResult, bool) {
	r := api.DeliverResult{Route: string(route), PromptID: m.PromptID, PID: pid}
	switch m.Found {
	case FoundDelivered:
		r.Result = api.DeliverDelivered
	case FoundAbsorbed:
		r.Result = api.DeliverAbsorbed
	default:
		return r, false
	}
	return r, true
}

func (d *Deliverer) sleep(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d.Poll):
		return true
	}
}

func (d *Deliverer) waitIdle(ctx context.Context, s Session) Session {
	deadline := d.Now().Add(d.IdleWithin)
	for d.Now().Before(deadline) && d.sleep(ctx) {
		next, err := d.Env.Session(s.PID)
		if err != nil {
			return s
		}
		s = d.Env.AtPrompt(next)
		if s.Status == "idle" {
			return s
		}
	}
	return s
}

func (d *Deliverer) settle(ctx context.Context, s Session) Session {
	remaining := SettleTime - d.Now().Sub(s.StatusSince())
	if remaining <= 0 {
		return s
	}
	select {
	case <-ctx.Done():
		return s
	case <-time.After(remaining + 50*time.Millisecond):
	}
	if next, err := d.Env.Session(s.PID); err == nil {
		return d.Env.AtPrompt(next)
	}
	return s
}

func (d *Deliverer) pause(ctx context.Context, wait time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(wait):
	}
}

func wait(reason string, pid int) api.DeliverResult {
	return api.DeliverResult{Result: api.DeliverWait, Reason: reason, PID: pid}
}

func (d *Deliverer) situation(ctx context.Context, req api.DeliverRequest, s Session) Situation {
	sit := Situation{
		Kind:       req.Kind,
		Status:     s.Status,
		WaitingFor: s.WaitingFor,
		IdleFor:    d.Now().Sub(s.StatusSince()),
		Command:    IsSlashCommand(req.Text),
	}
	if pane := s.Pane(); pane != "" {
		if screen, err := d.Term.Capture(ctx, pane); err == nil {
			sit.Draft, sit.BoxRead = tuipane.InputDraft(screen)
		}
	}
	if name := s.TmuxSession(); name != "" {
		attached, err := d.Term.Attached(ctx, name)
		sit.Attached = attached || err != nil
	}
	if _, err := os.Stat(d.Env.ChannelSocket(s.PID)); err == nil && d.Env.ListensToChannels(s.PID) {
		sit.Channel = true
	}
	return sit
}

func (d *Deliverer) Deliver(ctx context.Context, req api.DeliverRequest) api.DeliverResult {
	s, ok := d.Env.FindLive(req.ClaudeID)
	if !ok {
		return api.DeliverResult{Result: api.DeliverNotRunning}
	}
	s = d.Env.AtPrompt(s)
	if r, done := settled(d.lookup(req, ""), "", s.PID); done {
		return r
	}
	if pastedAt, ok := d.pastedAt(req.MessageID); ok {
		return d.unseenPaste(pastedAt, s.PID)
	}
	interrupted := false
	if req.Interrupt && s.Status != "idle" && s.Pane() != "" {
		if err := d.Term.Escape(ctx, s.Pane()); err == nil {
			s = d.waitIdle(ctx, s)
			interrupted = s.Status == "idle"
		}
	}
	if s.Status != "idle" {
		return wait(notIdleReason(s.Status, s.WaitingFor), s.PID)
	}
	if d.turnStarting(req.ClaudeID) {
		return wait(ReasonWorking, s.PID)
	}
	if req.TurnOpen && !d.turnEnded(req.ClaudeID) {
		return wait(ReasonTurnEnding, s.PID)
	}
	if interrupted {
		d.pause(ctx, InterruptSettleTime)
	} else {
		s = d.settle(ctx, s)
	}
	sit := d.situation(ctx, req, s)
	if interrupted {
		sit.IdleFor = max(sit.IdleFor, SettleTime)
	}
	route, reason := Decide(sit)
	if route == RouteChannel {
		err := d.Push(d.Env.ChannelSocket(s.PID), ChannelPush{
			Content: req.Text,
			Meta:    ChannelMeta{MsgID: req.MessageID, Kind: req.Kind, Sender: req.Sender, Routine: req.Routine},
		})
		if err != nil {
			sit.Channel = false
			route, reason = Decide(sit)
			if route == RouteWait {
				return wait(reason, s.PID)
			}
		}
	}
	switch route {
	case RouteWait:
		return wait(reason, s.PID)
	case RoutePaste:
		if s.Pane() == "" {
			return wait(ReasonNoPane, s.PID)
		}
		d.markPasted(req.MessageID)
		if err := d.Term.Paste(ctx, s.Pane(), req.Text); err != nil {
			os.Remove(d.Env.PasteMark(req.MessageID))
			return wait("the paste failed: "+err.Error(), s.PID)
		}
	}
	return d.confirm(ctx, req, route, s.PID)
}

func (d *Deliverer) turnStarting(claudeID string) bool {
	tail, ok := transcriptTail(d.Env.Transcript(claudeID))
	return ok && PromptAwaitingTurn(tail, d.Now())
}

func (d *Deliverer) turnEnded(claudeID string) bool {
	path := d.Env.Transcript(claudeID)
	if _, ok := LastTurnEndFile(path); ok {
		return true
	}
	info, err := os.Stat(path)
	return err != nil || d.Now().Sub(info.ModTime()) >= quietTurnEnds
}

func (d *Deliverer) confirm(ctx context.Context, req api.DeliverRequest, route Route, pid int) api.DeliverResult {
	deadline := d.Now().Add(d.ConfirmWithin)
	for {
		if r, done := settled(d.lookup(req, route), route, pid); done {
			return r
		}
		if !d.Now().Before(deadline) || !d.sleep(ctx) {
			r := wait(ReasonUnconfirmed, pid)
			r.Route = string(route)
			return r
		}
	}
}

func (d *Deliverer) pastedAt(messageID string) (time.Time, bool) {
	path := d.Env.PasteMark(messageID)
	if path == "" {
		return time.Time{}, false
	}
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}, false
	}
	return info.ModTime(), true
}

func (d *Deliverer) markPasted(messageID string) {
	path := d.Env.PasteMark(messageID)
	if path == "" {
		return
	}
	dir := filepath.Dir(path)
	os.MkdirAll(dir, 0o700)
	pruneOlderThan(dir, d.Now().Add(-48*time.Hour))
	os.WriteFile(path, nil, 0o600)
}

func pruneOlderThan(dir string, cutoff time.Time) {
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && info.ModTime().Before(cutoff) {
			os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}

func (d *Deliverer) unseenPaste(pastedAt time.Time, pid int) api.DeliverResult {
	if d.Now().Sub(pastedAt) < d.SeenWithin {
		r := wait(ReasonUnconfirmed, pid)
		r.Route = string(RoutePaste)
		return r
	}
	return api.DeliverResult{Result: api.DeliverUnseen, Route: string(RoutePaste), Reason: ReasonUnseen, PID: pid}
}
