package sandboxtools

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
)

type fakeSecretServer struct {
	answers []api.SecretRequest
	ended   string
	created api.SecretRequestCreate
}

func (f *fakeSecretServer) request(ctx context.Context, method, path string, body, out any) error {
	reply := func(v any) error {
		b, _ := json.Marshal(v)
		return json.Unmarshal(b, out)
	}
	switch {
	case method == http.MethodPost && path == "/v1/secret-requests":
		f.created = body.(api.SecretRequestCreate)
		return reply(api.SecretRequest{ID: "sr_1", Name: f.created.Name, SandboxName: "box", ClaudeID: f.created.ClaudeID, State: api.SecretRequestAsking})
	case method == http.MethodPost:
		f.ended = body.(map[string]string)["detail"]
		return nil
	}
	if len(f.answers) == 0 {
		<-ctx.Done()
		return ctx.Err()
	}
	next := f.answers[0]
	f.answers = f.answers[1:]
	return reply(next)
}

func TestRequestSecretReturnsTheSavedNameNotTheValue(t *testing.T) {
	fake := &fakeSecretServer{answers: []api.SecretRequest{{ID: "sr_1", Name: "OPENAI_API_KEY", SavedName: "OPENAI_KEY", State: api.SecretRequestSaved}}}
	var progress []string
	out, err := secretFlow{call: SecretCall{ToolUseID: "tu", ClaudeID: "c", Progress: func(m string) { progress = append(progress, m) }}, request: fake.request, wait: time.Minute}.run(context.Background(), RequestSecretInput{Name: " OPENAI_API_KEY ", Reason: "why"})
	if err != nil {
		t.Fatal(err)
	}
	if fake.created.Name != "OPENAI_API_KEY" || fake.created.ToolUseID != "tu" || fake.created.ClaudeID != "c" {
		t.Fatalf("created %+v", fake.created)
	}
	if !strings.Contains(out, "$OPENAI_KEY") || !strings.Contains(out, "changed the name from OPENAI_API_KEY to OPENAI_KEY") || !strings.Contains(out, ". /etc/ent/env") {
		t.Fatal(out)
	}
	if len(progress) != 1 || !strings.Contains(progress[0], "/sandboxes/box/sessions/c") {
		t.Fatalf("progress %v", progress)
	}
}

func TestRequestSecretReportsADecline(t *testing.T) {
	fake := &fakeSecretServer{answers: []api.SecretRequest{{ID: "sr_1", Name: "TOKEN", State: api.SecretRequestDeclined}}}
	out, _ := secretFlow{request: fake.request, wait: time.Minute}.run(context.Background(), RequestSecretInput{Name: "TOKEN"})
	if !strings.Contains(out, "declined") {
		t.Fatal(out)
	}
}

func TestRequestSecretEndsTheCardWhenItStopsWaiting(t *testing.T) {
	fake := &fakeSecretServer{}
	out, _ := secretFlow{request: fake.request, wait: 0}.run(context.Background(), RequestSecretInput{Name: "TOKEN"})
	if !strings.Contains(out, "did not paste TOKEN") || fake.ended == "" {
		t.Fatalf("%q ended=%q", out, fake.ended)
	}
}
