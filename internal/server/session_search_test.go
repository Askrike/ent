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

func TestParseSessionPicks(t *testing.T) {
	for text, want := range map[string]string{
		`{"matches":[3,1]}`: "2,0",
		"Here you go:\n```json\n{\"matches\":[2, 2, 9, 0, \"1\"]}\n```": "1,0",
		`{"matches":[]}`: "",
		`no json at all`: "",
	} {
		var got []string
		for _, pick := range parseSessionPicks(text, 3) {
			got = append(got, string(rune('0'+pick)))
		}
		if strings.Join(got, ",") != want {
			t.Errorf("%q: got %v, want %s", text, got, want)
		}
	}
}

func TestSearchCandidatesSkipArchivedAndSortNewestFirst(t *testing.T) {
	now := time.Now()
	got := searchCandidates([]api.ClaudeSession{
		{ID: "old", UpdatedAt: now.Add(-time.Hour)},
		{ID: "gone", Archived: true, UpdatedAt: now},
		{ID: "new", UpdatedAt: now},
	})
	if len(got) != 2 || got[0].ID != "new" || got[1].ID != "old" {
		t.Fatalf("unexpected candidates %+v", got)
	}
}

func TestAskClaudeForSessions(t *testing.T) {
	var prompt string
	var models []string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" || r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body struct {
			Model    string            `json:"model"`
			Output   map[string]string `json:"output_config"`
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		models = append(models, body.Model)
		if (body.Output["effort"] == "low") != (body.Model == sessionSearchModels[0]) {
			t.Errorf("%s: output_config %v", body.Model, body.Output)
		}
		if len(models) == 1 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		prompt = body.Messages[0].Content
		w.Write([]byte(`{"content":[{"type":"text","text":"{\"matches\":[2]}"}]}`))
	}))
	defer fake.Close()
	t.Setenv("ENT_CLAUDE_API_URL", fake.URL)
	sessions := []api.ClaudeSession{
		{ID: "a", SandboxName: "web", Title: "Fix login", FirstPrompt: "the login form\nbreaks"},
		{ID: "b", SandboxName: "api", Title: "Billing export", Cwd: "/home/user/api", FirstPrompt: "export invoices", LastPrompt: "export invoices", LastMessage: "done"},
	}
	picks, err := askClaudeForSessions(context.Background(), "tok", "invoice csv", sessions)
	if err != nil || len(picks) != 1 || picks[0] != 1 {
		t.Fatalf("picks %v err %v", picks, err)
	}
	if len(models) != 2 || models[1] != sessionSearchModels[1] {
		t.Fatalf("should fall back to the next model, asked %v", models)
	}
	for _, want := range []string{"Search: invoice csv", "[2] Billing export", "dir: /home/user/api", "first prompt: the login form breaks", "last reply: done"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "last prompt: export invoices") {
		t.Errorf("prompt repeats a last prompt equal to the first:\n%s", prompt)
	}
}

func TestEmptyAnswerIsAnError(t *testing.T) {
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"stop_reason":"max_tokens","content":[{"type":"thinking","thinking":""}]}`))
	}))
	defer fake.Close()
	t.Setenv("ENT_CLAUDE_API_URL", fake.URL)
	_, err := askClaudeForSessions(context.Background(), "tok", "x", []api.ClaudeSession{{ID: "a"}})
	if err == nil || !strings.Contains(err.Error(), "max_tokens") {
		t.Fatalf("want an error naming the stop reason, got %v", err)
	}
}

func TestSearchSessionsNeedsTheSetting(t *testing.T) {
	s := newTestServer(t)
	user := addUser(t, s, "searcher", false)
	token := userToken(t, s, user)
	search := func() api.SessionSearchResult {
		req := httptest.NewRequest("POST", "/api/v1/sessions/search", strings.NewReader(`{"query":"login"}`))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		var result api.SessionSearchResult
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &result) != nil {
			t.Fatalf("search: %d %s", rec.Code, rec.Body.String())
		}
		return result
	}
	if result := search(); result.Enabled {
		t.Fatalf("search should be off by default: %+v", result)
	}
	req := httptest.NewRequest("PUT", "/api/v1/integrations/ai-search", strings.NewReader(`{"enabled":true}`))
	req.Header.Set("Authorization", "Bearer "+token)
	s.Handler().ServeHTTP(httptest.NewRecorder(), req)
	if result := search(); !result.Enabled || result.Error != errNoSearchAccount.Error() {
		t.Fatalf("search without a Claude account: %+v", result)
	}
	if !s.aiSearchEnabled(context.Background(), user.ID) {
		t.Fatal("setting not saved")
	}
}
