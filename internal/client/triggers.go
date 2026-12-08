package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
)

const triggersPath = "/api/v1/triggers"

func triggerPath(id string) string {
	return triggersPath + "/" + url.PathEscape(id)
}

func (c *Client) ListTriggers(ctx context.Context) ([]api.Trigger, error) {
	var out []api.Trigger
	return out, c.Do(ctx, http.MethodGet, triggersPath, nil, &out)
}

func (c *Client) GetTrigger(ctx context.Context, id string) (api.Trigger, error) {
	var out api.Trigger
	return out, c.Do(ctx, http.MethodGet, triggerPath(id), nil, &out)
}

func (c *Client) CreateTrigger(ctx context.Context, req api.CreateTriggerRequest) (api.Trigger, error) {
	var out api.Trigger
	return out, c.Do(ctx, http.MethodPost, triggersPath, req, &out)
}

func (c *Client) UpdateTrigger(ctx context.Context, id string, req api.UpdateTriggerRequest) (api.Trigger, error) {
	var out api.Trigger
	return out, c.Do(ctx, http.MethodPatch, triggerPath(id), req, &out)
}

func (c *Client) DeleteTrigger(ctx context.Context, id string) error {
	return c.Do(ctx, http.MethodDelete, triggerPath(id), nil, nil)
}

func (c *Client) RotateTrigger(ctx context.Context, id string) (api.Trigger, error) {
	var out api.Trigger
	return out, c.Do(ctx, http.MethodPost, triggerPath(id)+"/rotate", nil, &out)
}

func (c *Client) RunTrigger(ctx context.Context, id string, payload json.RawMessage) (api.TriggerRun, error) {
	var body any
	if len(payload) > 0 {
		body = payload
	}
	var out api.TriggerRun
	return out, c.Do(ctx, http.MethodPost, triggerPath(id)+"/run", body, &out)
}

func (c *Client) TriggerRuns(ctx context.Context, id string) ([]api.TriggerRun, error) {
	var out []api.TriggerRun
	return out, c.Do(ctx, http.MethodGet, triggerPath(id)+"/runs", nil, &out)
}

func (c *Client) TriggerRun(ctx context.Context, id, run string) (api.TriggerRun, error) {
	var out api.TriggerRun
	return out, c.Do(ctx, http.MethodGet, triggerPath(id)+"/runs/"+url.PathEscape(run), nil, &out)
}

func (c *Client) WaitForTriggerRun(ctx context.Context, triggerID string, run api.TriggerRun, interval time.Duration, onChange func(before, now api.TriggerRun)) (api.TriggerRun, error) {
	before := api.TriggerRun{Status: run.Status, Outcome: api.TriggerOutcomeUnknown}
	for {
		if onChange != nil && run != before {
			onChange(before, run)
		}
		before = run
		if run.Status.Done() {
			return run, nil
		}
		select {
		case <-ctx.Done():
			return run, ctx.Err()
		case <-time.After(interval):
		}
		next, err := c.TriggerRun(ctx, triggerID, run.ID)
		if IsNotFound(err) {
			return run, err
		}
		if err == nil {
			run = next
		}
	}
}
