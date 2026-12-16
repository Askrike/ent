package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const (
	githubEventBodyLimit   = 25 << 20
	githubEventCommitLimit = 20
	githubBranchLimit      = 200
	githubLastEventSetting = "github-last-event"
)

var (
	githubRepoName       = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})/[A-Za-z0-9._-]{1,100}$`)
	githubEventOrder     = []string{api.GitHubPush, api.GitHubPullRequest, api.GitHubTag}
	githubWantedEvents   = []string{"pull_request", "push"}
	githubFiringPRAction = []string{"opened", "synchronize", "reopened", "ready_for_review"}
)

func githubTriggerSpec(in api.RoutineTriggerInput) (store.TriggerSpec, error) {
	repo := strings.Trim(strings.TrimSpace(in.Repo), "/")
	repo = strings.TrimPrefix(repo, "https://github.com/")
	repo = strings.TrimSuffix(repo, ".git")
	if !githubRepoName.MatchString(repo) {
		return store.TriggerSpec{}, errors.New("name the GitHub repository as owner/name, such as octo-org/web")
	}
	events := []string{}
	for _, e := range in.Events {
		e = strings.ToLower(strings.TrimSpace(e))
		if e == "pr" || e == "pull-request" {
			e = api.GitHubPullRequest
		}
		if !slices.Contains(githubEventOrder, e) {
			return store.TriggerSpec{}, fmt.Errorf("GitHub events are push, pull_request and tag, not %q", e)
		}
		events = append(events, e)
	}
	if len(events) == 0 {
		events = []string{api.GitHubPush}
	}
	ordered := []string{}
	for _, e := range githubEventOrder {
		if slices.Contains(events, e) {
			ordered = append(ordered, e)
		}
	}
	branch := strings.TrimPrefix(strings.TrimSpace(in.Branch), "refs/heads/")
	if len(branch) > githubBranchLimit || strings.ContainsAny(branch, " \t\n") {
		return store.TriggerSpec{}, errors.New("the branch is a name such as main, or a pattern such as release/*")
	}
	if _, err := path.Match(branch, ""); err != nil {
		return store.TriggerSpec{}, errors.New("the branch pattern is not valid; use * for any part, such as release/*")
	}
	if branch != "" && !slices.Contains(ordered, api.GitHubPush) && !slices.Contains(ordered, api.GitHubPullRequest) {
		return store.TriggerSpec{}, errors.New("a branch only narrows pushes and pull requests; leave it empty for tags")
	}
	return store.TriggerSpec{Repo: repo, Events: ordered, Branch: branch}, nil
}

func describeGitHubTrigger(spec store.TriggerSpec) string {
	var parts []string
	for _, e := range spec.Events {
		switch e {
		case api.GitHubPush:
			if spec.Branch != "" {
				parts = append(parts, "a push to "+spec.Branch)
			} else {
				parts = append(parts, "a push")
			}
		case api.GitHubPullRequest:
			if spec.Branch != "" {
				parts = append(parts, "a pull request into "+spec.Branch)
			} else {
				parts = append(parts, "a pull request")
			}
		case api.GitHubTag:
			parts = append(parts, "a new tag")
		}
	}
	switch len(parts) {
	case 0:
		return "On GitHub events in " + spec.Repo
	case 1:
		return "On " + parts[0] + " in " + spec.Repo
	}
	return "On " + strings.Join(parts[:len(parts)-1], ", ") + " or " + parts[len(parts)-1] + " in " + spec.Repo
}

func (s *Server) checkGitHubTriggers(ctx context.Context, userID string, triggers, existing []store.TriggerRecord) error {
	for _, t := range triggers {
		if t.Kind != api.TriggerGitHub {
			continue
		}
		unchanged := slices.ContainsFunc(existing, func(prev store.TriggerRecord) bool {
			return prev.Kind == api.TriggerGitHub && strings.EqualFold(prev.Spec.Repo, t.Spec.Repo)
		})
		if unchanged {
			continue
		}
		user, err := s.store.User(ctx, userID)
		if err != nil {
			return err
		}
		if !s.userCanReachRepo(ctx, user, t.Spec.Repo, true) {
			return failWith(http.StatusForbidden, "The GitHub App cannot reach "+t.Spec.Repo+" for you. Install it on that account and give it the repository under GitHub in Settings.")
		}
	}
	return nil
}

func (s *Server) userCanReachRepo(ctx context.Context, user api.User, repo string, fresh bool) bool {
	owner, _, ok := strings.Cut(repo, "/")
	if !ok {
		return false
	}
	installs, err := s.userInstallations(ctx, user, fresh)
	if err != nil {
		return false
	}
	inst, found := pickInstallation(installs, user, owner)
	if !found {
		return false
	}
	repos, err := s.reposFor(ctx, user, inst)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(repos, func(r githubRepo) bool { return strings.EqualFold(r.FullName, repo) })
}

type githubEvent struct {
	kind    string
	repo    string
	branch  string
	payload map[string]any
}

type githubRepoRef struct {
	FullName string `json:"full_name"`
	HTMLURL  string `json:"html_url"`
}

type githubPush struct {
	Ref     string        `json:"ref"`
	Before  string        `json:"before"`
	After   string        `json:"after"`
	Created bool          `json:"created"`
	Deleted bool          `json:"deleted"`
	Forced  bool          `json:"forced"`
	Compare string        `json:"compare"`
	Repo    githubRepoRef `json:"repository"`
	Pusher  struct {
		Name string `json:"name"`
	} `json:"pusher"`
	Commits []struct {
		ID      string `json:"id"`
		Message string `json:"message"`
		Author  struct {
			Username string `json:"username"`
			Name     string `json:"name"`
		} `json:"author"`
	} `json:"commits"`
}

type githubPullRequestEvent struct {
	Action      string        `json:"action"`
	Number      int           `json:"number"`
	Repo        githubRepoRef `json:"repository"`
	PullRequest struct {
		Title   string `json:"title"`
		HTMLURL string `json:"html_url"`
		Draft   bool   `json:"draft"`
		User    struct {
			Login string `json:"login"`
		} `json:"user"`
		Head struct {
			Ref  string        `json:"ref"`
			SHA  string        `json:"sha"`
			Repo githubRepoRef `json:"repo"`
		} `json:"head"`
		Base struct {
			Ref string `json:"ref"`
		} `json:"base"`
	} `json:"pull_request"`
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return clip(strings.TrimSpace(line), 200)
}

func parseGitHubEvent(name string, body []byte) (githubEvent, bool) {
	switch name {
	case "push":
		var p githubPush
		if json.Unmarshal(body, &p) != nil || p.Deleted || p.Repo.FullName == "" {
			return githubEvent{}, false
		}
		if tag, ok := strings.CutPrefix(p.Ref, "refs/tags/"); ok {
			return githubEvent{kind: api.GitHubTag, repo: p.Repo.FullName, payload: map[string]any{
				"event": api.GitHubTag, "repository": p.Repo.FullName, "tag": tag, "ref": p.Ref, "sha": p.After, "pusher": p.Pusher.Name,
				"url": p.Repo.HTMLURL + "/releases/tag/" + tag,
			}}, true
		}
		branch, ok := strings.CutPrefix(p.Ref, "refs/heads/")
		if !ok {
			return githubEvent{}, false
		}
		commits := []map[string]string{}
		for _, c := range p.Commits {
			if len(commits) == githubEventCommitLimit {
				break
			}
			author := c.Author.Username
			if author == "" {
				author = c.Author.Name
			}
			commits = append(commits, map[string]string{"sha": c.ID, "message": firstLine(c.Message), "author": author})
		}
		return githubEvent{kind: api.GitHubPush, repo: p.Repo.FullName, branch: branch, payload: map[string]any{
			"event": api.GitHubPush, "repository": p.Repo.FullName, "branch": branch, "ref": p.Ref, "sha": p.After, "before": p.Before,
			"forced": p.Forced, "pusher": p.Pusher.Name, "compare": p.Compare, "commits": commits,
		}}, true
	case "pull_request":
		var p githubPullRequestEvent
		if json.Unmarshal(body, &p) != nil || p.Repo.FullName == "" || !slices.Contains(githubFiringPRAction, p.Action) {
			return githubEvent{}, false
		}
		if !strings.EqualFold(p.PullRequest.Head.Repo.FullName, p.Repo.FullName) {
			return githubEvent{}, false
		}
		pr := p.PullRequest
		return githubEvent{kind: api.GitHubPullRequest, repo: p.Repo.FullName, branch: pr.Base.Ref, payload: map[string]any{
			"event": api.GitHubPullRequest, "action": p.Action, "repository": p.Repo.FullName, "number": p.Number, "title": pr.Title,
			"url": pr.HTMLURL, "author": pr.User.Login, "draft": pr.Draft, "branch": pr.Head.Ref, "base": pr.Base.Ref, "sha": pr.Head.SHA,
		}}, true
	}
	return githubEvent{}, false
}

func githubTriggerMatches(spec store.TriggerSpec, ev githubEvent) bool {
	if !strings.EqualFold(spec.Repo, ev.repo) || !slices.Contains(spec.Events, ev.kind) {
		return false
	}
	if spec.Branch == "" || ev.kind == api.GitHubTag {
		return true
	}
	matched, _ := path.Match(spec.Branch, ev.branch)
	return matched
}

func (s *Server) handleGitHubWebhook(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	app, ok := s.githubApp(ctx)
	if !ok || app.WebhookSecret == "" {
		writeError(w, http.StatusNotFound, "this server takes no GitHub events")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, githubEventBodyLimit+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(body) > githubEventBodyLimit {
		writeError(w, http.StatusRequestEntityTooLarge, "the event is too large")
		return
	}
	if !validWebhookSignature(app.WebhookSecret, body, r.Header.Get(signatureHeader)) {
		writeError(w, http.StatusUnauthorized, "bad or missing "+signatureHeader)
		return
	}
	now := time.Now().UTC()
	s.store.SetSettingJSON(ctx, githubLastEventSetting, now)
	ev, ok := parseGitHubEvent(r.Header.Get("X-GitHub-Event"), body)
	if !ok {
		writeJSON(w, http.StatusOK, api.HookWebhookResponse{Runs: []api.Run{}})
		return
	}
	delivery := clip(strings.TrimSpace(r.Header.Get("X-GitHub-Delivery")), 100)
	if delivery == "" {
		sum := sha256.Sum256(body)
		delivery = hex.EncodeToString(sum[:16])
	}
	triggers, err := s.store.TriggersOfKind(ctx, api.TriggerGitHub)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	fired := []api.Run{}
	for _, t := range triggers {
		if !githubTriggerMatches(t.Spec, ev) {
			continue
		}
		run, ok := s.fireGitHubTrigger(ctx, t, ev, delivery, now)
		if ok {
			fired = append(fired, s.runView(ctx, run))
		}
	}
	writeJSON(w, http.StatusAccepted, api.HookWebhookResponse{Runs: fired})
}

func (s *Server) fireGitHubTrigger(ctx context.Context, t store.TriggerRecord, ev githubEvent, delivery string, now time.Time) (store.RunRecord, bool) {
	if allowed, _ := s.gates.webhooks.allow(t.ID, now); !allowed {
		return store.RunRecord{}, false
	}
	rec, err := s.store.Routine(ctx, t.RoutineID)
	if err != nil || s.refuseSuspended(ctx, rec.UserID) != nil {
		return store.RunRecord{}, false
	}
	user, err := s.store.User(ctx, rec.UserID)
	if err != nil || !s.userCanReachRepo(ctx, user, ev.repo, false) {
		log.Printf("routine %s: not firing on %s: its owner can no longer reach the repository through the GitHub App", rec.ID, ev.repo)
		return store.RunRecord{}, false
	}
	body, _ := json.Marshal(ev.payload)
	run, created, err := s.admitTriggerEvent(ctx, rec, t, "github:"+delivery, body, now)
	if err != nil {
		log.Printf("routine %s: GitHub event %s: %v", rec.ID, delivery, err)
		return store.RunRecord{}, false
	}
	return run, created
}

func (s *Server) admitTriggerEvent(ctx context.Context, rec store.RoutineRecord, t store.TriggerRecord, dedup string, body []byte, now time.Time) (store.RunRecord, bool, error) {
	sum := sha256.Sum256(body)
	bodyHash := hex.EncodeToString(sum[:])
	ev := parseTriggerEvent(body)
	event := payloadBlock(ev)
	prompt := runPrompt(store.RoutineRecord{Prompt: webhookPrompt(rec.Prompt, ev), Consult: rec.Consult}, event)
	run, created, err := s.admit(ctx, store.Admission{Run: store.RunRecord{ID: newRunID(), RoutineID: rec.ID, TriggerID: t.ID, DedupKey: dedup, BodyHash: bodyHash, Prompt: prompt, Event: event, ScheduledFor: &now}, Now: now})
	if err != nil {
		return run, false, err
	}
	if created {
		s.store.AdvanceTrigger(ctx, t.ID, t.NextFireAt, t.NextFireAt, now)
		s.store.PruneRuns(ctx, rec.ID, routineRunsToKeep)
	}
	return run, created, nil
}

func (s *Server) githubEventsURL() string {
	return s.cfg.BaseURL + "/api/v1/integrations/github/webhook"
}

func (s *Server) ensureGitHubHook(ctx context.Context) error {
	app, ok := s.githubApp(ctx)
	if !ok || app.WebhookSecret != "" && app.WebhookURL == s.githubEventsURL() {
		return nil
	}
	secret := app.WebhookSecret
	if secret == "" {
		secret = "whs_" + randomHex(24)
	}
	config := map[string]string{"url": s.githubEventsURL(), "content_type": "json", "secret": secret, "insecure_ssl": "0"}
	if err := s.githubAppPatch(ctx, app, "/app/hook/config", config); err != nil {
		return err
	}
	app.WebhookSecret, app.WebhookURL = secret, s.githubEventsURL()
	return s.store.SetSettingJSON(ctx, "github", app)
}

func (s *Server) setUpGitHubEvents(ctx context.Context) {
	if err := s.ensureGitHubHook(ctx); err != nil {
		log.Printf("could not point the GitHub App's webhook at this server: %v", err)
	}
}

func missingGitHubEvents(have []string) []string {
	var missing []string
	for _, e := range githubWantedEvents {
		if !slices.Contains(have, e) {
			missing = append(missing, e)
		}
	}
	return missing
}

func (s *Server) githubLastEvent(ctx context.Context) *time.Time {
	var at time.Time
	if found, err := s.store.SettingJSON(ctx, githubLastEventSetting, &at); !found || err != nil || at.IsZero() {
		return nil
	}
	return &at
}
