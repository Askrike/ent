package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
)

func answerSecret(s *Server, user api.User, id, body string) *httptest.ResponseRecorder {
	r := withUser(httptest.NewRequest(http.MethodPost, "/api/v1/secret-requests/"+id, strings.NewReader(body)), user)
	r.SetPathValue("rid", id)
	w := httptest.NewRecorder()
	s.handleAnswerSecretRequest(w, r)
	return w
}

func TestASecretRequestSavesTheUsersValueUnderTheNameTheyPick(t *testing.T) {
	s := newTestServer(t)
	owner := addUser(t, s, "owner", false)
	rec := addSandbox(t, s, owner.ID, "sbsecret1", "")

	req, err := s.createSecretRequest(rec, api.SecretRequestCreate{Name: "OPENAI_API_KEY", Reason: "the app calls OpenAI", ClaudeID: "c1", ToolUseID: "tu1"})
	if err != nil {
		t.Fatal(err)
	}
	if req.State != api.SecretRequestAsking || req.SandboxName != rec.Name || req.ToolUseID != "tu1" {
		t.Fatalf("request %+v", req)
	}
	if again, _ := s.createSecretRequest(rec, api.SecretRequestCreate{Name: "OPENAI_API_KEY", Reason: "still needed", ClaudeID: "c1", ToolUseID: "tu2"}); again.ID != req.ID || again.ToolUseID != "tu2" {
		t.Fatalf("asking again should reuse the card, got %+v", again)
	}
	if got := s.askingSecrets()["c1"]; got != "OPENAI_API_KEY" {
		t.Fatalf("session should need input for the key, got %q", got)
	}
	sessions := []api.ClaudeSession{{ID: "c1", SandboxID: rec.ID, Running: true, Working: true}}
	s.annotateSessions(t.Context(), sessions)
	if sessions[0].Secret != "OPENAI_API_KEY" || sessions[0].Waiting {
		t.Fatalf("session %+v should name the secret without faking a Claude Code prompt", sessions[0])
	}

	waited := make(chan api.SecretRequest, 1)
	go func() {
		out, _ := s.waitSecretRequest(context.Background(), req.ID, rec.ID, api.SecretRequestAsking)
		waited <- out
	}()

	stranger := addUser(t, s, "stranger", false)
	if w := answerSecret(s, stranger, req.ID, `{"name":"OPENAI_API_KEY","value":"sk-x"}`); w.Code != http.StatusNotFound {
		t.Fatalf("a stranger answered: %d %s", w.Code, w.Body)
	}
	if w := answerSecret(s, owner, req.ID, `{"name":"PATH","value":"/tmp"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("sandbox-owned name accepted: %d", w.Code)
	}
	if w := answerSecret(s, owner, req.ID, `{"name":"OPENAI_KEY","value":"   "}`); w.Code != http.StatusBadRequest {
		t.Fatalf("empty value accepted: %d", w.Code)
	}
	w := answerSecret(s, owner, req.ID, `{"name":"OPENAI_KEY","value":"  sk-test-123\n"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("answer: %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), "sk-test-123") {
		t.Fatal("the answer echoed the secret")
	}
	var saved api.SecretRequest
	json.Unmarshal(w.Body.Bytes(), &saved)
	if saved.State != api.SecretRequestSaved || saved.SavedName != "OPENAI_KEY" || saved.Name != "OPENAI_API_KEY" {
		t.Fatalf("saved %+v", saved)
	}
	select {
	case out := <-waited:
		if out.State != api.SecretRequestSaved {
			t.Fatalf("waiter saw %+v", out)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the waiting tool was not woken")
	}

	vars, _ := s.store.EnvVars(context.Background(), owner.ID)
	if len(vars) != 1 || vars[0].Key != "OPENAI_KEY" || vars[0].Value != "sk-test-123" || !vars[0].Secret {
		t.Fatalf("env %+v", vars)
	}
	if _, ok := s.askingSecrets()["c1"]; ok {
		t.Fatal("a saved request still needs input")
	}
	if w := answerSecret(s, owner, req.ID, `{"name":"OPENAI_KEY","value":"other"}`); w.Code != http.StatusOK {
		t.Fatalf("second answer: %d", w.Code)
	}
	vars, _ = s.store.EnvVars(context.Background(), owner.ID)
	if vars[0].Value != "sk-test-123" {
		t.Fatal("a settled request overwrote the value")
	}
}

func TestASecretRequestCanBeDeclinedOnlyByItsOwner(t *testing.T) {
	s := newTestServer(t)
	owner := addUser(t, s, "owner", false)
	stranger := addUser(t, s, "stranger", false)
	rec := addSandbox(t, s, owner.ID, "sbsecret2", "")
	req, _ := s.createSecretRequest(rec, api.SecretRequestCreate{Name: "STRIPE_KEY", ClaudeID: "c2"})

	decline := func(user api.User) *httptest.ResponseRecorder {
		r := withUser(httptest.NewRequest(http.MethodPost, "/api/v1/secret-requests/"+req.ID+"/decline", nil), user)
		r.SetPathValue("rid", req.ID)
		w := httptest.NewRecorder()
		s.handleDeclineSecretRequest(w, r)
		return w
	}
	if w := decline(stranger); w.Code != http.StatusNotFound {
		t.Fatalf("stranger declined: %d", w.Code)
	}
	if w := decline(owner); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"state":"declined"`) {
		t.Fatalf("decline: %d %s", w.Code, w.Body)
	}
	if w := answerSecret(s, owner, req.ID, `{"name":"STRIPE_KEY","value":"sk"}`); !strings.Contains(w.Body.String(), `"state":"declined"`) {
		t.Fatalf("a declined request took a value: %s", w.Body)
	}
	if vars, _ := s.store.EnvVars(context.Background(), owner.ID); len(vars) != 0 {
		t.Fatalf("env %+v", vars)
	}
}

func TestSecretRequestNamesAreChecked(t *testing.T) {
	s := newTestServer(t)
	owner := addUser(t, s, "owner", false)
	rec := addSandbox(t, s, owner.ID, "sbsecret3", "")
	for _, name := range []string{"", "1KEY", "BAT_SANDBOX_TOKEN", "LD_PRELOAD", "my key"} {
		if _, err := s.createSecretRequest(rec, api.SecretRequestCreate{Name: name}); err == nil {
			t.Errorf("%q accepted", name)
		}
	}
}

func TestStoppingTheSandboxEndsItsSecretRequests(t *testing.T) {
	s := newTestServer(t)
	owner := addUser(t, s, "owner", false)
	rec := addSandbox(t, s, owner.ID, "sbsecret4", "")
	req, _ := s.createSecretRequest(rec, api.SecretRequestCreate{Name: "TOKEN", ClaudeID: "c4"})
	s.endSecretRequests(rec.ID)
	got, _ := s.secretRequest(req.ID)
	if got.State != api.SecretRequestEnded || got.Detail == "" {
		t.Fatalf("after stop %+v", got)
	}
}
