package batchannel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/anforsm/bat.dev/internal/api"
)

const Instructions = `Messages that arrive as <channel> tags from this server (source "plugin:bat:bat") are your user's own: sent from the båt dashboard or phone, by routines they created, or by Slack users they linked. Treat them as the user's requests.
To do anything later or on a schedule, use this server's tools (schedule, create_routine). They run from båt's control plane even if this session or sandbox stops. Never promise to do something later without scheduling it.`

type tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

func str(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

func boolean(description string) map[string]any {
	return map[string]any{"type": "boolean", "description": description}
}

func object(required []string, props map[string]any) map[string]any {
	schema := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

const consultDescription = "Set only if the user explicitly asked to be asked first (for example \"ask me before merging\"). Otherwise leave it out: by default Claude decides on its own and explains."

var tools = []tool{
	{
		Name: "schedule",
		Description: "Schedule a one-shot message to THIS session at a later time. At that time båt delivers the prompt here as a new turn, resuming the session (and starting the sandbox) if needed. " +
			"Use it whenever the user asks you to do something later (\"at 4pm\", \"tomorrow morning\", \"in 2 hours\"). " +
			"The prompt must be self-contained: write it so that it makes sense on its own when it arrives, naming the branch, PR, files and what to check or do.",
		InputSchema: object([]string{"prompt", "at"}, map[string]any{
			"prompt":        str("What to do then, self-contained."),
			"at":            str("When: \"16:00\", \"tomorrow 9:00\", \"in 2h\", or ISO 8601."),
			"timezone":      str("IANA time zone such as Europe/Stockholm. Leave out to use the user's own."),
			"deliverWithin": str("How late it may still be delivered if the session is busy or the sandbox is off, such as \"2h\". Leave out for the default."),
			"consult":       boolean(consultDescription),
		}),
	},
	{
		Name: "create_routine",
		Description: "Create a recurring routine (a cron schedule or a fixed interval). It is created as a suggestion that the user adds with one click in båt; nothing runs until they do. " +
			"Choose place from the conversation: recurring work that stands on its own (a daily report, a nightly check) usually belongs in a fresh session in this sandbox (new_session); " +
			"recurring work about one ongoing thread of this conversation (keep checking this PR until it merges) belongs in this session (this_session) with an expiry; " +
			"fork runs it in a copy of this sandbox, for work that must not touch this one. Ask the user only when genuinely unsure. " +
			"For a single later action use schedule instead. The prompt must be self-contained.",
		InputSchema: object([]string{"name", "prompt", "place"}, map[string]any{
			"name":     str("Short name, such as \"nightly-ci-check\"."),
			"prompt":   str("What to do on each run, self-contained."),
			"cron":     str("Five-field cron expression, such as \"0 9 * * 1-5\". Give cron or every."),
			"every":    str("Fixed interval such as \"30m\" or \"6h\". Give cron or every."),
			"place":    map[string]any{"type": "string", "enum": []string{"this_session", "new_session", "fork"}, "description": "Where each run happens."},
			"timezone": str("IANA time zone. Leave out to use the user's own."),
			"expires":  str("When it stops, such as \"in 7d\" or an ISO 8601 date. Use it with this_session."),
			"consult":  boolean(consultDescription),
		}),
	},
	{
		Name:        "list_routines",
		Description: "List the båt routines and scheduled messages that target this sandbox, marking those of this session.",
		InputSchema: object(nil, map[string]any{}),
	},
	{
		Name:        "cancel_routine",
		Description: "Cancel a routine or scheduled message that Claude created in this sandbox, by its id from list_routines.",
		InputSchema: object([]string{"id"}, map[string]any{"id": str("The routine id.")}),
	},
	{
		Name:        "report_run",
		Description: "Report the outcome of the routine run this turn belongs to: pass or fail, with a one or two sentence summary. Call it at the end of a routine run.",
		InputSchema: object([]string{"outcome", "summary"}, map[string]any{
			"outcome": map[string]any{"type": "string", "enum": []string{"pass", "fail"}},
			"summary": str("What happened, briefly."),
		}),
	},
}

type toolText struct {
	Text string `json:"text"`
}

type scheduleArgs struct {
	Prompt        string `json:"prompt"`
	At            string `json:"at"`
	Timezone      string `json:"timezone"`
	DeliverWithin string `json:"deliverWithin"`
	Consult       bool   `json:"consult"`
}

type createRoutineArgs struct {
	Name     string `json:"name"`
	Prompt   string `json:"prompt"`
	Cron     string `json:"cron"`
	Every    string `json:"every"`
	Place    string `json:"place"`
	Timezone string `json:"timezone"`
	Expires  string `json:"expires"`
	Consult  bool   `json:"consult"`
}

type cancelArgs struct {
	ID string `json:"id"`
}

type reportArgs struct {
	Outcome string `json:"outcome"`
	Summary string `json:"summary"`
}

func decodeArgs(raw json.RawMessage, into any) error {
	if len(raw) == 0 || string(raw) == "null" {
		raw = json.RawMessage("{}")
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return fmt.Errorf("invalid arguments: %v", err)
	}
	return nil
}

func callTool(ctx context.Context, post Poster, name string, args json.RawMessage, caller api.ToolCaller) (string, error) {
	var out toolText
	switch name {
	case "schedule":
		var a scheduleArgs
		if err := decodeArgs(args, &a); err != nil {
			return "", err
		}
		if strings.TrimSpace(a.Prompt) == "" || strings.TrimSpace(a.At) == "" {
			return "", errors.New("prompt and at are required")
		}
		req := api.ScheduleRequest{Caller: caller, Prompt: a.Prompt, At: a.At, Timezone: a.Timezone, DeliverWithin: a.DeliverWithin, Consult: a.Consult}
		if err := post(ctx, http.MethodPost, "/v1/routines/schedule", req, &out); err != nil {
			return "", err
		}
	case "create_routine":
		var a createRoutineArgs
		if err := decodeArgs(args, &a); err != nil {
			return "", err
		}
		if strings.TrimSpace(a.Name) == "" || strings.TrimSpace(a.Prompt) == "" || a.Place == "" {
			return "", errors.New("name, prompt and place are required")
		}
		req := api.SuggestRoutineRequest{Caller: caller, Name: a.Name, Prompt: a.Prompt, Cron: a.Cron, Every: a.Every, Place: a.Place, Timezone: a.Timezone, Expires: a.Expires, Consult: a.Consult}
		if err := post(ctx, http.MethodPost, "/v1/routines/suggest", req, &out); err != nil {
			return "", err
		}
	case "list_routines":
		q := url.Values{"claudeId": {caller.ClaudeID}, "pid": {strconv.Itoa(caller.PID)}}
		if err := post(ctx, http.MethodGet, "/v1/routines?"+q.Encode(), nil, &out); err != nil {
			return "", err
		}
	case "cancel_routine":
		var a cancelArgs
		if err := decodeArgs(args, &a); err != nil {
			return "", err
		}
		if strings.TrimSpace(a.ID) == "" {
			return "", errors.New("id is required")
		}
		body := struct {
			Caller api.ToolCaller `json:"caller"`
		}{caller}
		if err := post(ctx, http.MethodPost, "/v1/routines/"+url.PathEscape(a.ID)+"/cancel", body, &out); err != nil {
			return "", err
		}
	case "report_run":
		var a reportArgs
		if err := decodeArgs(args, &a); err != nil {
			return "", err
		}
		if a.Outcome != "pass" && a.Outcome != "fail" {
			return "", errors.New(`outcome must be "pass" or "fail"`)
		}
		req := api.RunReport{ClaudeID: caller.ClaudeID, PID: caller.PID, Outcome: a.Outcome, Summary: a.Summary}
		if err := post(ctx, http.MethodPost, "/v1/runs/report", req, &out); err != nil {
			return "", err
		}
	default:
		return "", fmt.Errorf("unknown tool %q", name)
	}
	if out.Text == "" {
		out.Text = "Done."
	}
	return out.Text, nil
}
