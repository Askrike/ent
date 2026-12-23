package server

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

func TestGitHubTriggerSpecNormalizesAndRejects(t *testing.T) {
	spec, err := githubTriggerSpec(api.RoutineTriggerInput{Repo: "https://github.com/Acme/web.git", Events: []string{"tag", "pr", "push"}, Branch: "refs/heads/main"})
	if err != nil {
		t.Fatal(err)
	}
	if spec.Repo != "Acme/web" || !slices.Equal(spec.Events, []string{"push", "pull_request", "tag"}) || spec.Branch != "main" {
		t.Fatalf("spec %+v", spec)
	}
	if spec, _ := githubTriggerSpec(api.RoutineTriggerInput{Repo: "acme/web"}); !slices.Equal(spec.Events, []string{"push"}) {
		t.Fatalf("default events %v", spec.Events)
	}
	for _, in := range []api.RoutineTriggerInput{
		{Repo: "acme"},
		{Repo: "acme/web/extra"},
		{Repo: "acme/web", Events: []string{"issues"}},
		{Repo: "acme/web", Branch: "a b"},
		{Repo: "acme/web", Branch: "[oops"},
		{Repo: "acme/web", Events: []string{"tag"}, Branch: "main"},
	} {
		if _, err := githubTriggerSpec(in); err == nil {
			t.Errorf("%+v accepted", in)
		}
	}
}

func TestDescribeGitHubTrigger(t *testing.T) {
	for spec, want := range map[*store.TriggerSpec]string{
		{Repo: "acme/web", Events: []string{"push"}}:                                 "On a push in acme/web",
		{Repo: "acme/web", Events: []string{"push", "pull_request"}, Branch: "main"}: "On a push to main or a pull request into main in acme/web",
		{Repo: "acme/web", Events: []string{"push", "pull_request", "tag"}}:          "On a push, a pull request or a new tag in acme/web",
	} {
		if got := describeGitHubTrigger(*spec); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func fakeGitHubForAcme(t *testing.T, s *Server) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user/installations":
			if r.Header.Get("Authorization") != "token tok-alice" && r.Header.Get("Authorization") != "Bearer tok-alice" {
				json.NewEncoder(w).Encode(map[string]any{"installations": []githubInstallation{}})
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"installations": []githubInstallation{{ID: 8, Account: githubAccount{Login: "acme", ID: 500, Type: "Organization"}}}})
		case "/user/installations/8/repositories":
			json.NewEncoder(w).Encode(map[string]any{"repositories": []githubRepo{{ID: 1, FullName: "acme/web"}}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	oldAPI := githubAPI
	githubAPI = srv.URL
	t.Cleanup(func() { githubAPI = oldAPI })
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	pemKey := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	app := githubApp{AppID: 1, Slug: "ent-test", ClientID: "cid", PEM: string(pemKey), OwnerID: 11, WebhookSecret: "whs_test_secret", WebhookURL: s.githubEventsURL()}
	if err := s.store.SetSettingJSON(t.Context(), "github", app); err != nil {
		t.Fatal(err)
	}
}

func sendGitHubEvent(s *Server, event, delivery, secret string, payload any) *httptest.ResponseRecorder {
	body, _ := json.Marshal(payload)
	req := httptest.NewRequest("POST", "/api/v1/integrations/github/webhook", strings.NewReader(string(body)))
	req.Header.Set("X-GitHub-Event", event)
	req.Header.Set("X-GitHub-Delivery", delivery)
	req.Header.Set(signatureHeader, webhookSignature(secret, body))
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func pushEvent(ref, sha string) map[string]any {
	return map[string]any{
		"ref": ref, "before": "0000", "after": sha, "compare": "https://github.com/acme/web/compare/x",
		"repository": map[string]any{"full_name": "acme/web", "html_url": "https://github.com/acme/web"},
		"pusher":     map[string]any{"name": "alice"},
		"commits":    []map[string]any{{"id": sha, "message": "Fix the build\n\nlonger body", "author": map[string]any{"username": "alice"}}},
	}
}

func pullRequestEvent(action, headRepo, base string) map[string]any {
	return map[string]any{
		"action": action, "number": 7,
		"repository": map[string]any{"full_name": "acme/web"},
		"pull_request": map[string]any{
			"title": "Add a thing", "html_url": "https://github.com/acme/web/pull/7", "user": map[string]any{"login": "bob"},
			"head": map[string]any{"ref": "feature", "sha": "feedface", "repo": map[string]any{"full_name": headRepo}},
			"base": map[string]any{"ref": base},
		},
	}
}

func TestGitHubEventsFireMatchingRoutines(t *testing.T) {
	s := newTestServer(t)
	fakeGitHubForAcme(t, s)
	alice := addUser(t, s, "alice", false)
	if err := s.saveGitHubUserToken(t.Context(), alice.ID, githubUserToken{Token: "tok-alice"}); err != nil {
		t.Fatal(err)
	}
	mallory := addUser(t, s, "mallory", false)
	if err := s.saveGitHubUserToken(t.Context(), mallory.ID, githubUserToken{Token: "tok-mallory"}); err != nil {
		t.Fatal(err)
	}
	addSizedSandbox(t, s, alice.ID, "sbci", "node", api.SandboxStopped)
	addSizedSandbox(t, s, mallory.ID, "sbspy", "node", api.SandboxStopped)

	create := `{"name":"ci","prompt":"test {{sha}} on {{branch}}","action":"start","place":{"kind":"sandbox","sandbox":"%s"},"policy":{"overlap":"parallel"},"triggers":[{"kind":"github","repo":"acme/web","events":["push","pull_request"],"branch":"main"}]}`
	if res := callBody(s, "POST", "/api/v1/routines", userToken(t, s, mallory), strings.Replace(create, "%s", "sbspy", 1)); res.Code != http.StatusForbidden {
		t.Fatalf("someone without the repository could watch it: %d %s", res.Code, res.Body.String())
	}
	res := callBody(s, "POST", "/api/v1/routines", userToken(t, s, alice), strings.Replace(create, "%s", "sbci", 1))
	if res.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", res.Code, res.Body.String())
	}
	r := decode[api.Routine](t, res)
	if r.Triggers[0].Repo != "acme/web" || r.Describe != "On a push to main or a pull request into main in acme/web" {
		t.Fatalf("routine %+v", r)
	}

	if got := sendGitHubEvent(s, "push", "d1", "wrong-secret", pushEvent("refs/heads/main", "abc123")); got.Code != http.StatusUnauthorized {
		t.Fatalf("a bad signature was accepted: %d", got.Code)
	}
	first := sendGitHubEvent(s, "push", "d1", "whs_test_secret", pushEvent("refs/heads/main", "abc123"))
	runs := decode[api.HookWebhookResponse](t, first).Runs
	if first.Code != http.StatusAccepted || len(runs) != 1 || runs[0].Prompt != "" {
		t.Fatalf("push to main: %d %s", first.Code, first.Body.String())
	}
	if stored, err := s.store.Run(t.Context(), runs[0].ID); err != nil || !strings.Contains(stored.Prompt, "test abc123 on main") || !strings.Contains(stored.Prompt, "Fix the build") {
		t.Fatalf("push to main stored prompt %q %v", stored.Prompt, err)
	}
	if again := decode[api.HookWebhookResponse](t, sendGitHubEvent(s, "push", "d1", "whs_test_secret", pushEvent("refs/heads/main", "abc123"))).Runs; len(again) != 0 {
		t.Fatalf("a redelivered event started another run: %+v", again)
	}
	for name, c := range map[string]struct {
		event   string
		payload map[string]any
		want    int
	}{
		"push to another branch": {"push", pushEvent("refs/heads/dev", "def456"), 0},
		"tag not asked for":      {"push", pushEvent("refs/tags/v1.0.0", "def456"), 0},
		"pull request into main": {"pull_request", pullRequestEvent("synchronize", "acme/web", "main"), 1},
		"pull request from fork": {"pull_request", pullRequestEvent("opened", "stranger/web", "main"), 0},
		"closed pull request":    {"pull_request", pullRequestEvent("closed", "acme/web", "main"), 0},
		"other repository":       {"push", map[string]any{"ref": "refs/heads/main", "after": "1", "repository": map[string]any{"full_name": "acme/api"}}, 0},
	} {
		got := decode[api.HookWebhookResponse](t, sendGitHubEvent(s, c.event, "d-"+name, "whs_test_secret", c.payload)).Runs
		if len(got) != c.want {
			t.Errorf("%s: %d runs, want %d", name, len(got), c.want)
		}
	}
}

func TestGitHubWebhookIsClosedUntilTheAppHasASecret(t *testing.T) {
	s := newTestServer(t)
	if got := sendGitHubEvent(s, "push", "d1", "", pushEvent("refs/heads/main", "abc")); got.Code != http.StatusNotFound {
		t.Fatalf("no app: %d", got.Code)
	}
}

func TestGitHubBranchFilterLeavesTagsAlone(t *testing.T) {
	spec := store.TriggerSpec{Repo: "Acme/Web", Events: []string{"push", "pull_request", "tag"}, Branch: "release/*"}
	for _, c := range []struct {
		ev   githubEvent
		want bool
	}{
		{githubEvent{kind: "push", repo: "acme/web", branch: "release/1.2"}, true},
		{githubEvent{kind: "push", repo: "acme/web", branch: "main"}, false},
		{githubEvent{kind: "pull_request", repo: "acme/web", branch: "release/2"}, true},
		{githubEvent{kind: "tag", repo: "acme/web"}, true},
		{githubEvent{kind: "push", repo: "acme/api", branch: "release/1.2"}, false},
	} {
		if got := githubTriggerMatches(spec, c.ev); got != c.want {
			t.Errorf("%+v: %v, want %v", c.ev, got, c.want)
		}
	}
}
