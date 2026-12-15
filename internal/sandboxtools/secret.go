package sandboxtools

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/metadata"
)

const (
	secretWaitTimeout = 20 * time.Minute
	SecretToolTimeout = secretWaitTimeout + time.Minute
)

type RequestSecretInput struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

type SecretCall struct {
	ToolUseID string
	ClaudeID  string
	Progress  func(message string)
}

type secretFlow struct {
	call    SecretCall
	request LoginRequester
	wait    time.Duration
}

func RequestSecret(ctx context.Context, call SecretCall, in RequestSecretInput) (string, error) {
	return secretFlow{call: call, request: metadata.RequestContext, wait: secretWaitTimeout}.run(ctx, in)
}

func secretCardLink(r api.SecretRequest) string {
	base := strings.TrimRight(os.Getenv("ENT_URL"), "/")
	link := base + "/sandboxes/" + url.PathEscape(r.SandboxName)
	if r.ClaudeID != "" {
		link += "/sessions/" + url.PathEscape(r.ClaudeID)
	}
	return link
}

func (f secretFlow) run(ctx context.Context, in RequestSecretInput) (string, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return "", fmt.Errorf("name is required, such as OPENAI_API_KEY")
	}
	var current api.SecretRequest
	create := api.SecretRequestCreate{Name: in.Name, Reason: in.Reason, ToolUseID: f.call.ToolUseID, ClaudeID: f.call.ClaudeID}
	if err := f.request(ctx, http.MethodPost, "/v1/secret-requests", create, &current); err != nil {
		return "", fmt.Errorf("ent could not ask for %s: %w", in.Name, err)
	}
	f.progress(fmt.Sprintf("Waiting for the user to paste %s in the ent dashboard: %s", current.Name, secretCardLink(current)))
	deadline := time.Now().Add(f.wait)
	for !current.Settled() {
		if ctx.Err() != nil {
			f.end(ctx, current.ID, "Claude stopped waiting")
			return "", ctx.Err()
		}
		if time.Now().After(deadline) {
			f.end(ctx, current.ID, "Claude stopped waiting after 20 minutes")
			return fmt.Sprintf("The user did not paste %s within 20 minutes. Carry on without it, or call request_secret again when they are back.", current.Name), nil
		}
		var next api.SecretRequest
		err := f.request(ctx, http.MethodGet, "/v1/secret-requests/"+url.PathEscape(current.ID)+"?since="+url.QueryEscape(current.State), nil, &next)
		if err != nil {
			if ctx.Err() != nil {
				continue
			}
			if strings.Contains(err.Error(), "secret request not found") {
				return "The request for " + current.Name + " is gone: it expired after a day or ent lost it. Call request_secret again.", nil
			}
			select {
			case <-ctx.Done():
			case <-time.After(loginRetryPause):
			}
			continue
		}
		current = next
	}
	return secretResult(current), nil
}

func (f secretFlow) progress(message string) {
	if f.call.Progress != nil {
		f.call.Progress(message)
	}
}

func (f secretFlow) end(ctx context.Context, id, detail string) {
	f.request(context.WithoutCancel(ctx), http.MethodPost, "/v1/secret-requests/"+url.PathEscape(id), map[string]string{"detail": detail}, nil)
}

func secretResult(r api.SecretRequest) string {
	switch r.State {
	case api.SecretRequestSaved:
		name := r.SavedName
		var b strings.Builder
		fmt.Fprintf(&b, "The user saved %s as a secret in Settings → Environment; it is now in /etc/ent/env in this sandbox and in the user's other sandboxes. Your Bash commands do not see it yet, because this session started before it was saved: load it in each command that needs it, such as `. /etc/ent/env && npm run dev`, and read it as $%s. New terminals and sessions get it by themselves. You never see the value: do not print, echo or log it, and pass it to programs through the environment, not on a command line.", name, name)
		if name != r.Name {
			fmt.Fprintf(&b, " The user changed the name from %s to %s, so use $%s.", r.Name, name, name)
		}
		if r.Shadowed {
			fmt.Fprintf(&b, " This sandbox was created with its own %s, which still wins over the saved one here.", name)
		}
		if r.Detail != "" {
			b.WriteString(" " + r.Detail)
		}
		b.WriteString(" Programs that were already running keep their old environment until you restart them that way.")
		return b.String()
	case api.SecretRequestDeclined:
		return fmt.Sprintf("The user declined to give %s. Carry on without it if you can, or explain what you cannot do without it. Do not ask for it in the chat.", r.Name)
	}
	detail := r.Detail
	if detail == "" {
		detail = "it was not answered"
	}
	return fmt.Sprintf("The request for %s ended: %s. Call request_secret again if you still need it.", r.Name, detail)
}
