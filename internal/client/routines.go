package client

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/Askrike/ent/internal/api"
)

const routinesPath = "/api/v1/routines"

func routinePath(id string) string {
	return routinesPath + "/" + url.PathEscape(id)
}

func (c *Client) StartSession(ctx context.Context, sandbox string, req api.NewSession) (api.ClaudeSession, error) {
	if parent, ok := SpawningSession(); ok && req.Parent == nil {
		req.Parent = &parent
	}
	var out api.ClaudeSession
	return out, c.Do(ctx, http.MethodPost, sandboxPath(sandbox)+"/sessions", req, &out)
}

func (c *Client) SendMessage(ctx context.Context, sandbox, session string, req api.SendMessage) (api.SendResult, error) {
	var out api.SendResult
	return out, c.Do(ctx, http.MethodPost, c.sessionPath(sandbox, session)+"/messages", req, &out)
}

func (c *Client) ListMessages(ctx context.Context, sandbox, session string) ([]api.Message, error) {
	var out []api.Message
	return out, c.Do(ctx, http.MethodGet, c.sessionPath(sandbox, session)+"/messages", nil, &out)
}

func (c *Client) InterruptSession(ctx context.Context, sandbox, session string) error {
	return c.Do(ctx, http.MethodPost, c.sessionPath(sandbox, session)+"/interrupt", nil, nil)
}

func (c *Client) StopSession(ctx context.Context, sandbox, session string) error {
	return c.Do(ctx, http.MethodPost, c.sessionPath(sandbox, session)+"/stop", nil, nil)
}

func (c *Client) ListRoutines(ctx context.Context) ([]api.Routine, error) {
	var out []api.Routine
	return out, c.Do(ctx, http.MethodGet, routinesPath, nil, &out)
}

func (c *Client) GetRoutine(ctx context.Context, id string) (api.Routine, error) {
	var out api.Routine
	return out, c.Do(ctx, http.MethodGet, routinePath(id), nil, &out)
}

func (c *Client) CreateRoutine(ctx context.Context, in api.RoutineInput) (api.Routine, error) {
	var out api.Routine
	return out, c.Do(ctx, http.MethodPost, routinesPath, in, &out)
}

func (c *Client) UpdateRoutine(ctx context.Context, id string, in api.RoutineInput) (api.Routine, error) {
	var out api.Routine
	return out, c.Do(ctx, http.MethodPatch, routinePath(id), in, &out)
}

func (c *Client) RotateWebhook(ctx context.Context, routine, trigger string) (api.RoutineTrigger, error) {
	var out api.RoutineTrigger
	return out, c.Do(ctx, http.MethodPost, routinePath(routine)+"/triggers/"+url.PathEscape(trigger)+"/rotate", nil, &out)
}

func (c *Client) SetWebhookSecret(ctx context.Context, routine, trigger, secret string) (api.RoutineTrigger, error) {
	var out api.RoutineTrigger
	path := routinePath(routine) + "/triggers/" + url.PathEscape(trigger) + "/signing"
	if secret == "" {
		return out, c.Do(ctx, http.MethodDelete, path, nil, &out)
	}
	return out, c.Do(ctx, http.MethodPut, path, api.WebhookSigningRequest{Secret: secret}, &out)
}

func (c *Client) DeleteRoutine(ctx context.Context, id string) error {
	return c.Do(ctx, http.MethodDelete, routinePath(id), nil, nil)
}

func (c *Client) RunRoutine(ctx context.Context, id string) (api.Run, error) {
	var out api.Run
	return out, c.Do(ctx, http.MethodPost, routinePath(id)+"/run", nil, &out)
}

func (c *Client) RoutineRuns(ctx context.Context, id string, limit int) ([]api.Run, error) {
	var out []api.Run
	return out, c.Do(ctx, http.MethodGet, routinePath(id)+"/runs?limit="+strconv.Itoa(limit), nil, &out)
}

func (c *Client) GetRun(ctx context.Context, id string) (api.Run, error) {
	var out api.Run
	return out, c.Do(ctx, http.MethodGet, "/api/v1/runs/"+url.PathEscape(id), nil, &out)
}

func (c *Client) CancelRun(ctx context.Context, id string) (api.Run, error) {
	var out api.Run
	return out, c.Do(ctx, http.MethodPost, "/api/v1/runs/"+url.PathEscape(id)+"/cancel", nil, &out)
}
