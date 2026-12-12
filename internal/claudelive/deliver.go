package claudelive

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/tuipane"
)

type Deliverer struct {
	Env           Env
	Term          Terminal
	Push          func(socket string, p ChannelPush) error
	Now           func() time.Time
	Poll          time.Duration
	ConfirmWithin time.Duration
	IdleWithin    time.Duration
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

func wait(reason string, pid int) api.DeliverResult {
	return api.DeliverResult{Result: api.DeliverWait, Reason: reason, PID: pid}
}

func (d *Deliverer) situation(ctx context.Context, req api.DeliverRequest, s Session) Situation {
	sit := Situation{
		Kind:       req.Kind,
		Status:     s.Status,
		WaitingFor: s.WaitingFor,
		IdleFor:    d.Now().Sub(s.StatusSince()),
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
	if req.Interrupt && s.Status != "idle" && s.Pane() != "" {
		if err := d.Term.Escape(ctx, s.Pane()); err == nil {
			s = d.waitIdle(ctx, s)
		}
	}
	if s.Status != "idle" {
		return wait(notIdleReason(s.Status, s.WaitingFor), s.PID)
	}
	s = d.settle(ctx, s)
	sit := d.situation(ctx, req, s)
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
		if err := d.Term.Paste(ctx, s.Pane(), req.Text); err != nil {
			return wait("the paste failed: "+err.Error(), s.PID)
		}
	}
	return d.confirm(ctx, req, route, s.PID)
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
