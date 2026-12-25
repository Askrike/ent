package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/cronexpr"
	"github.com/Askrike/ent/internal/schedule"
	"github.com/Askrike/ent/internal/store"
)

const (
	routinePromptLimit     = 100 << 10
	routineTitleLimit      = 80
	minRoutinePeriod       = 5 * time.Minute
	minClaudeRoutinePeriod = 15 * time.Minute
	defaultDeliverWithin   = 2 * time.Hour
	minDeliverWithin       = 15 * time.Minute
	maxDeliverWithin       = 7 * 24 * time.Hour
	defaultCatchupWindow   = 6 * time.Hour
	defaultRunTimeout      = 60 * time.Minute
	defaultMaxRunsPerDay   = 48
	defaultPauseAfter      = 3
	defaultRetryAfter      = 10 * time.Minute
	minRetryAfter          = time.Minute
	maxRetryAfter          = 24 * time.Hour
	maxTries               = 10
	routineRunHistory      = 200
	routineNameRule        = "routine names may contain lowercase letters, digits and dashes (max 40) and need at least one letter"
)

func newRoutineID() string { return "rt_" + randomID(10) }
func newTriggerID() string { return "tg" + randomID(10) }
func newRunID() string     { return "run" + randomID(10) }

func newWebhookToken() string { return "whr_" + randomHex(24) }

func (s *Server) webhookURL(token string) string {
	return s.cfg.BaseURL + "/hooks/r/" + token
}

var nameJunk = regexp.MustCompile(`[^a-z0-9]+`)

func slugName(text string) string {
	slug := strings.Trim(nameJunk.ReplaceAllString(strings.ToLower(text), "-"), "-")
	if len(slug) > 32 {
		cut := slug[:33]
		if i := strings.LastIndexByte(cut, '-'); i >= 12 {
			cut = cut[:i]
		}
		slug = strings.Trim(cut[:min(len(cut), 32)], "-")
	}
	if !validSandboxName(slug) {
		slug = "routine"
	}
	return slug
}

func (s *Server) uniqueRoutineName(ctx context.Context, userID, base string) string {
	name := base
	for i := 2; ; i++ {
		taken, err := s.store.RoutineNameTaken(ctx, userID, name, "")
		if err != nil || !taken {
			return name
		}
		name = fmt.Sprintf("%s-%d", base, i)
	}
}

func routineLocation(tz string) *time.Location {
	if loc, err := time.LoadLocation(tz); err == nil && tz != "" {
		return loc
	}
	return time.UTC
}

func parseDur(text string, fallback time.Duration) (time.Duration, error) {
	if strings.TrimSpace(text) == "" {
		return fallback, nil
	}
	return schedule.ParseEvery(text)
}

func cronPeriod(expr cronexpr.Schedule, loc *time.Location, now time.Time) time.Duration {
	shortest := time.Duration(0)
	at := expr.NextIn(now, loc)
	for range 48 {
		next := expr.NextIn(at, loc)
		if next.IsZero() {
			break
		}
		if gap := next.Sub(at); shortest == 0 || gap < shortest {
			shortest = gap
		}
		at = next
	}
	return shortest
}

func triggerPeriod(t store.TriggerRecord, loc *time.Location, now time.Time) time.Duration {
	switch t.Kind {
	case api.TriggerCron:
		if expr, err := cronexpr.Parse(t.Spec.Cron); err == nil {
			return cronPeriod(expr, loc, now)
		}
	case api.TriggerInterval:
		d, _ := schedule.ParseEvery(t.Spec.Every)
		return d
	}
	return 0
}

func nextFire(t store.TriggerRecord, after time.Time, loc *time.Location) *time.Time {
	var next time.Time
	switch t.Kind {
	case api.TriggerOnce:
		if t.Spec.At == nil {
			return nil
		}
		next = *t.Spec.At
	case api.TriggerCron:
		expr, err := cronexpr.Parse(t.Spec.Cron)
		if err != nil {
			return nil
		}
		next = expr.NextIn(after, loc)
	case api.TriggerInterval:
		d, err := schedule.ParseEvery(t.Spec.Every)
		if err != nil {
			return nil
		}
		next = after.Add(d)
	default:
		return nil
	}
	if next.IsZero() {
		return nil
	}
	next = next.UTC()
	return &next
}

type triggerBuild struct {
	triggers []store.TriggerRecord
	tokens   map[string]string
}

func (s *Server) buildTriggers(inputs []api.RoutineTriggerInput, existing []store.TriggerRecord, loc *time.Location, now time.Time, minPeriod time.Duration) (triggerBuild, error) {
	out := triggerBuild{tokens: map[string]string{}}
	webhooks := []store.TriggerRecord{}
	for _, t := range existing {
		if t.Kind == api.TriggerWebhook {
			webhooks = append(webhooks, t)
		}
	}
	for _, in := range inputs {
		t := store.TriggerRecord{ID: newTriggerID(), Kind: in.Kind, Enabled: true}
		switch in.Kind {
		case api.TriggerOnce:
			at, err := schedule.ParseAt(in.At, now, loc)
			if err != nil {
				return out, failWith(http.StatusBadRequest, err.Error())
			}
			at = at.UTC()
			t.Spec.At = &at
		case api.TriggerCron:
			expr, err := cronexpr.Parse(in.Cron)
			if err != nil {
				return out, failWith(http.StatusBadRequest, err.Error())
			}
			if expr.NextIn(now, loc).IsZero() {
				return out, failWith(http.StatusBadRequest, "this schedule never runs: none of its months has that day")
			}
			if p := cronPeriod(expr, loc, now); p > 0 && p < minPeriod {
				return out, failWith(http.StatusBadRequest, fmt.Sprintf("runs must be at least %s apart", schedule.FormatDuration(minPeriod)))
			}
			t.Spec.Cron = strings.Join(strings.Fields(in.Cron), " ")
		case api.TriggerInterval:
			d, err := schedule.ParseEvery(in.Every)
			if err != nil {
				return out, failWith(http.StatusBadRequest, err.Error())
			}
			if d < minPeriod {
				return out, failWith(http.StatusBadRequest, fmt.Sprintf("runs must be at least %s apart", schedule.FormatDuration(minPeriod)))
			}
			t.Spec.Every = schedule.FormatDuration(d)
		case api.TriggerWebhook:
			if i := slices.IndexFunc(webhooks, func(w store.TriggerRecord) bool { return w.ID == in.ID }); in.ID != "" && i >= 0 {
				t = webhooks[i]
				webhooks = slices.Delete(webhooks, i, i+1)
			} else if len(webhooks) > 0 && in.ID == "" {
				t = webhooks[0]
				webhooks = webhooks[1:]
			} else {
				token := newWebhookToken()
				t.SecretHash = hashToken(token)
				out.tokens[t.ID] = token
			}
			if in.Secret != nil {
				secret, err := webhookSigningSecret(*in.Secret)
				if err != nil {
					return out, err
				}
				t.Signing = secret
				if secret != "" {
					out.tokens[signingKey(t.ID)] = secret
				}
			}
		case api.TriggerGitHub:
			spec, err := githubTriggerSpec(in)
			if err != nil {
				return out, failWith(http.StatusBadRequest, err.Error())
			}
			t.Spec = spec
		default:
			return out, failWith(http.StatusBadRequest, "trigger kind must be once, cron, interval, webhook or github")
		}
		for _, prev := range existing {
			if prev.Kind == t.Kind && prev.Kind != api.TriggerWebhook && prev.Spec.Same(t.Spec) && prev.Enabled {
				t.ID, t.LastFireAt = prev.ID, prev.LastFireAt
			}
		}
		t.NextFireAt = nextFire(t, now, loc)
		if t.Kind == api.TriggerOnce && t.Spec.At != nil && !t.Spec.At.After(now.Add(-time.Minute)) {
			i := slices.IndexFunc(existing, func(prev store.TriggerRecord) bool { return prev.Kind == api.TriggerOnce && prev.Spec.Same(t.Spec) })
			if i < 0 {
				return out, failWith(http.StatusBadRequest, "that time has already passed; pick a time in the future")
			}
			t = existing[i]
		}
		out.triggers = append(out.triggers, t)
	}
	return out, nil
}

func defaultPolicy(action api.RoutineAction, p *api.Policy) api.Policy {
	out := api.Policy{Overlap: "skip", Catchup: "once", CatchupWindow: "6h", MaxRunsPerDay: defaultMaxRunsPerDay, Timeout: "60m", PauseAfter: defaultPauseAfter, Tries: 1}
	if action == api.ActionMessage {
		out.Overlap = "queue"
	}
	return mergePolicy(out, p)
}

func mergePolicy(out api.Policy, p *api.Policy) api.Policy {
	if p == nil {
		return out
	}
	if p.Overlap != "" {
		out.Overlap = p.Overlap
	}
	if p.Catchup != "" {
		out.Catchup = p.Catchup
	}
	if p.CatchupWindow != "" {
		out.CatchupWindow = p.CatchupWindow
	}
	if p.MaxRunsPerDay != 0 {
		out.MaxRunsPerDay = p.MaxRunsPerDay
	}
	if p.Timeout != "" {
		out.Timeout = p.Timeout
	}
	if p.PauseAfter != 0 {
		out.PauseAfter = p.PauseAfter
	}
	if p.DeliverWithin != "" {
		out.DeliverWithin = p.DeliverWithin
	}
	if p.Notify != "" {
		out.Notify = p.Notify
	}
	if p.Tries != 0 {
		out.Tries = p.Tries
	}
	if p.RetryAfter != "" {
		out.RetryAfter = p.RetryAfter
	}
	return out
}

func retryDelay(p api.Policy) time.Duration {
	d, err := parseDur(p.RetryAfter, defaultRetryAfter)
	if err != nil {
		return defaultRetryAfter
	}
	return d
}

func validatePolicy(p api.Policy) error {
	switch {
	case p.Overlap != "skip" && p.Overlap != "queue" && p.Overlap != "parallel":
		return failWith(http.StatusBadRequest, "overlap must be skip, queue or parallel")
	case p.Catchup != "skip" && p.Catchup != "once":
		return failWith(http.StatusBadRequest, "catchup must be skip or once")
	case p.MaxRunsPerDay < 0 || p.MaxRunsPerDay > 1000:
		return failWith(http.StatusBadRequest, "maxRunsPerDay must be between 0 and 1000")
	case p.PauseAfter < 0:
		return failWith(http.StatusBadRequest, "pauseAfterFailures can't be negative")
	case p.Tries < 0 || p.Tries > maxTries:
		return failWith(http.StatusBadRequest, fmt.Sprintf("tries must be between 1 and %d", maxTries))
	}
	if p.RetryAfter != "" {
		d, err := schedule.ParseEvery(p.RetryAfter)
		if err != nil {
			return failWith(http.StatusBadRequest, "retryAfter: "+err.Error())
		}
		if d < minRetryAfter || d > maxRetryAfter {
			return failWith(http.StatusBadRequest, "retryAfter must be between 1m and 24h")
		}
	}
	for _, d := range []string{p.CatchupWindow, p.Timeout} {
		if _, err := parseDur(d, 0); err != nil {
			return failWith(http.StatusBadRequest, err.Error())
		}
	}
	if p.DeliverWithin != "" {
		d, err := schedule.ParseEvery(p.DeliverWithin)
		if err != nil {
			return failWith(http.StatusBadRequest, err.Error())
		}
		if d < minDeliverWithin || d > maxDeliverWithin {
			return failWith(http.StatusBadRequest, "deliverWithin must be between 15m and 7d")
		}
	}
	return nil
}

func deliverWithin(r store.RoutineRecord, triggers []store.TriggerRecord, now time.Time) time.Duration {
	if d, err := schedule.ParseEvery(r.Policy.DeliverWithin); err == nil && r.Policy.DeliverWithin != "" {
		return d
	}
	window := defaultDeliverWithin
	loc := routineLocation(r.Timezone)
	for _, t := range triggers {
		if p := triggerPeriod(t, loc, now); p > 0 && p/2 < window {
			window = max(p/2, minDeliverWithin)
		}
	}
	return window
}

func (s *Server) resolveSessionRef(ctx context.Context, p principal, ref *api.SessionRef) (store.SessionRecord, store.SandboxRecord, error) {
	if ref == nil || (ref.Key == "" && ref.ClaudeID == "") {
		return store.SessionRecord{}, store.SandboxRecord{}, failWith(http.StatusBadRequest, "pick the session to message")
	}
	if ref.Key != "" {
		sess, err := s.store.Session(ctx, ref.Key)
		if err != nil {
			return sess, store.SandboxRecord{}, failWith(http.StatusBadRequest, "that session no longer exists")
		}
		rec, err := s.store.Sandbox(ctx, sess.SandboxID)
		if err != nil || !s.manages(ctx, p, rec) {
			return sess, rec, failWith(http.StatusBadRequest, "that session no longer exists")
		}
		return sess, rec, nil
	}
	rec, err := s.store.Sandbox(ctx, cmpOr(ref.SandboxID, ref.SandboxName))
	if err != nil || rec.TemplateCopy() || !s.manages(ctx, p, rec) {
		return store.SessionRecord{}, rec, failWith(http.StatusBadRequest, "sandbox not found")
	}
	if !sessionIDPattern.MatchString(ref.ClaudeID) {
		return store.SessionRecord{}, rec, failWith(http.StatusBadRequest, "invalid session id")
	}
	sess, err := s.ensureSession(ctx, rec, ref.ClaudeID)
	return sess, rec, err
}

func (s *Server) resolvePlace(ctx context.Context, p principal, place *api.Place) (api.Place, error) {
	if place == nil || place.Kind == "" {
		return api.Place{}, failWith(http.StatusBadRequest, "pick where new sessions start: a sandbox, a fork of one, or a template")
	}
	out := api.Place{Kind: place.Kind, Size: place.Size, Cleanup: place.Cleanup}
	switch place.Kind {
	case "sandbox", "fork":
		rec, err := s.store.Sandbox(ctx, strings.TrimSpace(place.Sandbox))
		if err != nil || rec.TemplateCopy() || !s.manages(ctx, p, rec) {
			return out, failWith(http.StatusBadRequest, "sandbox not found")
		}
		out.Sandbox = rec.ID
	case "template":
		tpl, err := s.findTemplate(ctx, place.Template)
		if err != nil {
			return out, failWith(http.StatusBadRequest, "template not found")
		}
		out.Template = tpl.ID
	default:
		return out, failWith(http.StatusBadRequest, "place must be sandbox, fork or template")
	}
	if place.Kind == "sandbox" {
		out.Cleanup = ""
	} else if out.Cleanup == "" {
		out.Cleanup = "stop"
	} else if out.Cleanup != "stop" && out.Cleanup != "delete" && out.Cleanup != "keep" {
		return out, failWith(http.StatusBadRequest, "cleanup must be stop, delete or keep")
	}
	return out, nil
}

type routineDraft struct {
	routine  store.RoutineRecord
	triggers []store.TriggerRecord
	tokens   map[string]string
}

func (s *Server) applyRoutineInput(ctx context.Context, p principal, r store.RoutineRecord, existing []store.TriggerRecord, in api.RoutineInput, creating bool) (routineDraft, error) {
	now := time.Now().UTC()
	if in.Name != nil {
		name := strings.ToLower(strings.TrimSpace(*in.Name))
		if !validSandboxName(name) {
			return routineDraft{}, failWith(http.StatusBadRequest, routineNameRule)
		}
		if taken, _ := s.store.RoutineNameTaken(ctx, r.UserID, name, r.ID); taken {
			return routineDraft{}, failWith(http.StatusConflict, "you already have a routine named "+name)
		}
		r.Name = name
	}
	if in.Title != nil {
		title := strings.TrimSpace(*in.Title)
		if utf8.RuneCountInString(title) > routineTitleLimit {
			return routineDraft{}, failWith(http.StatusBadRequest, fmt.Sprintf("the title is %d characters, and the most is %d", utf8.RuneCountInString(title), routineTitleLimit))
		}
		r.Title = title
	}
	if in.Prompt != nil {
		r.Prompt = strings.TrimSpace(*in.Prompt)
	}
	if r.Prompt == "" {
		return routineDraft{}, failWith(http.StatusBadRequest, "write what Claude should do")
	}
	if len(r.Prompt) > routinePromptLimit {
		return routineDraft{}, failWith(http.StatusBadRequest, "the prompt is longer than 100 KB")
	}
	if creating && r.Name == "" {
		base := r.Title
		if base == "" {
			base = r.Prompt
		}
		r.Name = s.uniqueRoutineName(ctx, r.UserID, slugName(base))
	}
	if in.Timezone != nil {
		if !validTimezone(*in.Timezone) {
			return routineDraft{}, failWith(http.StatusBadRequest, unknownTimezone(*in.Timezone))
		}
		r.Timezone = *in.Timezone
	}
	if r.Timezone == "" {
		r.Timezone = s.userLocation(ctx, r.UserID).String()
	}
	if in.Action != "" {
		r.Action = in.Action
	}
	switch r.Action {
	case api.ActionMessage:
		if in.Session != nil || creating {
			sess, _, err := s.resolveSessionRef(ctx, p, in.Session)
			if err != nil {
				return routineDraft{}, err
			}
			r.SessionID, r.Place = sess.ID, api.Place{}
		}
	case api.ActionStart:
		if in.Place != nil || creating {
			place, err := s.resolvePlace(ctx, p, in.Place)
			if err != nil {
				return routineDraft{}, err
			}
			r.Place, r.SessionID = place, ""
		}
	default:
		return routineDraft{}, failWith(http.StatusBadRequest, "action must be message or start")
	}
	if in.SessionOpts != nil {
		opts := *in.SessionOpts
		if !validModel(opts.Model) || !validModel(opts.SubagentModel) {
			return routineDraft{}, failWith(http.StatusBadRequest, "invalid model")
		}
		if opts.Cwd != "" {
			cwd, err := sessionFolder(opts.Cwd)
			if err != nil {
				return routineDraft{}, failWith(http.StatusBadRequest, err.Error())
			}
			opts.Cwd = cwd
		}
		if opts.PermissionMode != "" && !validPermissionMode(opts.PermissionMode) {
			return routineDraft{}, failWith(http.StatusBadRequest, "permissionMode must be auto, default, acceptEdits, plan or bypassPermissions")
		}
		r.SessionOpts = opts
	}
	if in.Consult != nil {
		r.Consult = *in.Consult
	}
	if creating {
		r.Policy = defaultPolicy(r.Action, in.Policy)
	} else if in.Policy != nil {
		r.Policy = mergePolicy(r.Policy, in.Policy)
	}
	if err := validatePolicy(r.Policy); err != nil {
		return routineDraft{}, err
	}
	if in.ExpiresAt != nil {
		if *in.ExpiresAt == "" {
			r.ExpiresAt = nil
		} else {
			at, err := schedule.ParseAt(*in.ExpiresAt, now, routineLocation(r.Timezone))
			if err != nil {
				return routineDraft{}, failWith(http.StatusBadRequest, err.Error())
			}
			r.ExpiresAt = &at
		}
	}
	if in.Status != nil {
		switch *in.Status {
		case api.RoutineActive, api.RoutinePaused:
			if r.Status == api.RoutineDone && *in.Status == api.RoutineActive {
				return routineDraft{}, failWith(http.StatusConflict, "this routine has ended; use Run again or add a new time")
			}
			r.Status, r.StatusReason = *in.Status, ""
			if *in.Status == api.RoutineActive {
				r.Failures = 0
			}
		default:
			return routineDraft{}, failWith(http.StatusBadRequest, "status must be active or paused")
		}
	}
	draft := routineDraft{routine: r}
	loc := routineLocation(r.Timezone)
	if in.Triggers != nil || creating {
		built, err := s.buildTriggers(in.Triggers, existing, loc, now, minRoutinePeriod)
		if err != nil {
			return routineDraft{}, err
		}
		if err := s.checkGitHubTriggers(ctx, r.UserID, built.triggers, existing); err != nil {
			return routineDraft{}, err
		}
		draft.triggers, draft.tokens = built.triggers, built.tokens
		if r.Status == api.RoutineDone && !allFired(draft.triggers) {
			draft.routine.Status = api.RoutineActive
		}
	} else if in.Status != nil || in.Timezone != nil {
		for _, t := range existing {
			t.NextFireAt = nextFire(t, now, loc)
			if t.Kind == api.TriggerOnce && t.Spec.At != nil && t.Spec.At.Before(now) {
				t.NextFireAt = nil
			}
			draft.triggers = append(draft.triggers, t)
		}
	}
	return draft, nil
}

func validPermissionMode(mode string) bool {
	switch mode {
	case "auto", "default", "acceptEdits", "plan", "bypassPermissions":
		return true
	}
	return false
}

func (s *Server) sessionRef(ctx context.Context, sessionID string) *api.SessionRef {
	if sessionID == "" {
		return nil
	}
	sess, err := s.store.Session(ctx, sessionID)
	if err != nil {
		return nil
	}
	ref := &api.SessionRef{Key: sess.ID, SandboxID: sess.SandboxID, ClaudeID: sess.ClaudeID, Title: sess.Title}
	if rec, err := s.store.Sandbox(ctx, sess.SandboxID); err == nil {
		ref.SandboxName = rec.Name
	}
	return ref
}

func (s *Server) describeTrigger(t store.TriggerRecord, loc *time.Location, now time.Time) string {
	switch t.Kind {
	case api.TriggerOnce:
		if t.Spec.At != nil {
			return schedule.DescribeOnce(*t.Spec.At, loc, now)
		}
	case api.TriggerCron:
		return schedule.DescribeCron(t.Spec.Cron, loc, now)
	case api.TriggerInterval:
		if d, err := schedule.ParseEvery(t.Spec.Every); err == nil {
			return schedule.DescribeEvery(d)
		}
	case api.TriggerWebhook:
		return "When its link is called"
	case api.TriggerGitHub:
		return describeGitHubTrigger(t.Spec)
	}
	return string(t.Kind)
}

func (s *Server) placeName(ctx context.Context, place api.Place) string {
	switch place.Kind {
	case "sandbox", "fork":
		if rec, err := s.store.Sandbox(ctx, place.Sandbox); err == nil {
			return rec.Name
		}
		return "a deleted sandbox"
	case "template":
		if tpl, err := s.store.Template(ctx, place.Template); err == nil {
			return tpl.Name
		}
		return "a deleted template"
	}
	return ""
}

func (s *Server) routineTarget(r store.RoutineRecord, ref *api.SessionRef, name string) string {
	if r.Action == api.ActionMessage {
		if ref == nil {
			return "→ a deleted session"
		}
		title := ref.Title
		if title == "" {
			title = "session " + shortID(ref.ClaudeID)
		}
		return "→ " + title + " in " + ref.SandboxName
	}
	switch r.Place.Kind {
	case "fork":
		return "→ new session in a fork of " + name
	case "template":
		return "→ new session in a new sandbox from " + name
	}
	return "→ new session in " + name
}

func lowerFirst(text string) string {
	r, size := utf8.DecodeRuneInString(text)
	if size == 0 {
		return text
	}
	return string(unicode.ToLower(r)) + text[size:]
}

func isReminder(r store.RoutineRecord, triggers []store.TriggerRecord) bool {
	return r.Action == api.ActionMessage && len(triggers) == 1 && triggers[0].Kind == api.TriggerOnce
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

type routineFacts struct {
	triggers  []store.TriggerRecord
	lastRun   *store.RunRecord
	runsToday int
}

type routineViewCache struct {
	sessions map[string]*api.SessionRef
	places   map[api.Place]string
}

func newRoutineViewCache() *routineViewCache {
	return &routineViewCache{sessions: map[string]*api.SessionRef{}, places: map[api.Place]string{}}
}

func (c *routineViewCache) sessionRef(ctx context.Context, s *Server, sessionID string) *api.SessionRef {
	if ref, ok := c.sessions[sessionID]; ok {
		return copySessionRef(ref)
	}
	ref := s.sessionRef(ctx, sessionID)
	c.sessions[sessionID] = ref
	return copySessionRef(ref)
}

func copySessionRef(ref *api.SessionRef) *api.SessionRef {
	if ref == nil {
		return nil
	}
	copied := *ref
	return &copied
}

func (c *routineViewCache) placeName(ctx context.Context, s *Server, place api.Place) string {
	if name, ok := c.places[place]; ok {
		return name
	}
	name := s.placeName(ctx, place)
	c.places[place] = name
	return name
}

func (s *Server) loadRoutineFacts(ctx context.Context, r store.RoutineRecord, now time.Time) routineFacts {
	var facts routineFacts
	facts.triggers, _ = s.store.RoutineTriggers(ctx, r.ID)
	if last, err := s.store.LastRun(ctx, r.ID); err == nil {
		facts.lastRun = &last
	}
	facts.runsToday, _ = s.store.RoutineStartedSince(ctx, r.ID, now.Add(-24*time.Hour))
	return facts
}

func (s *Server) routineView(ctx context.Context, r store.RoutineRecord, tokens map[string]string) api.Routine {
	now := time.Now().UTC()
	return s.buildRoutineView(ctx, r, tokens, s.loadRoutineFacts(ctx, r, now), newRoutineViewCache(), now)
}

func (s *Server) routineViews(ctx context.Context, userID string, recs []store.RoutineRecord) []api.Routine {
	now := time.Now().UTC()
	triggers, errTriggers := s.store.UserRoutineTriggers(ctx, userID)
	lastRuns, errRuns := s.store.UserLastRuns(ctx, userID)
	counts, errCounts := s.store.UserRoutinesStartedSince(ctx, userID, now.Add(-24*time.Hour))
	batched := errTriggers == nil && errRuns == nil && errCounts == nil
	cache := newRoutineViewCache()
	out := make([]api.Routine, 0, len(recs))
	for _, rec := range recs {
		facts := routineFacts{triggers: triggers[rec.ID], runsToday: counts[rec.ID]}
		if last, ok := lastRuns[rec.ID]; ok {
			facts.lastRun = &last
		}
		if !batched {
			facts = s.loadRoutineFacts(ctx, rec, now)
		}
		out = append(out, s.buildRoutineView(ctx, rec, nil, facts, cache, now))
	}
	return out
}

func (s *Server) buildRoutineView(ctx context.Context, r store.RoutineRecord, tokens map[string]string, facts routineFacts, cache *routineViewCache, now time.Time) api.Routine {
	loc := routineLocation(r.Timezone)
	triggers := facts.triggers
	view := api.Routine{
		ID: r.ID, Name: r.Name, Title: r.Title, Prompt: r.Prompt, Status: r.Status, StatusReason: r.StatusReason, Action: r.Action,
		SessionOpts: r.SessionOpts, Consult: r.Consult, Policy: r.Policy, Timezone: r.Timezone, CreatedBy: r.CreatedBy,
		ExpiresAt: r.ExpiresAt, Version: r.Version, Owner: r.Owner, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		Triggers: []api.RoutineTrigger{},
	}
	if r.Policy.DeliverWithin == "" {
		view.Policy.DeliverWithin = schedule.FormatDuration(deliverWithin(r, triggers, now))
	}
	view.Policy.Tries = max(r.Policy.Tries, 1)
	view.Policy.RetryAfter = schedule.FormatDuration(retryDelay(r.Policy))
	view.Session = cache.sessionRef(ctx, s, r.SessionID)
	if r.Action == api.ActionStart {
		place := r.Place
		view.Place, view.PlaceName = &place, cache.placeName(ctx, s, place)
	}
	view.Target = s.routineTarget(r, view.Session, view.PlaceName)
	view.CreatedIn = cache.sessionRef(ctx, s, r.CreatedIn)
	var words []string
	for _, t := range triggers {
		rt := api.RoutineTrigger{ID: t.ID, Kind: t.Kind, At: t.Spec.At, Cron: t.Spec.Cron, Every: t.Spec.Every, Repo: t.Spec.Repo, Events: t.Spec.Events, Branch: t.Spec.Branch, NextFireAt: t.NextFireAt, LastFireAt: t.LastFireAt, Enabled: t.Enabled}
		rt.Describe = s.describeTrigger(t, loc, now)
		if token, ok := tokens[t.ID]; ok {
			rt.URL = s.webhookURL(token)
		}
		rt.Signed = t.Signing != ""
		rt.Secret = tokens[signingKey(t.ID)]
		if len(words) > 0 {
			words = append(words, lowerFirst(rt.Describe))
		} else {
			words = append(words, rt.Describe)
		}
		view.Triggers = append(view.Triggers, rt)
		if t.NextFireAt != nil && (view.NextFireAt == nil || t.NextFireAt.Before(*view.NextFireAt)) && r.Status == api.RoutineActive {
			next := *t.NextFireAt
			view.NextFireAt = &next
		}
	}
	view.Reminder = isReminder(r, triggers)
	view.Describe = strings.Join(words, " and ")
	if view.Describe == "" {
		view.Describe = "Only when run by hand"
	}
	if facts.lastRun != nil {
		run := s.runView(ctx, *facts.lastRun)
		view.LastRun = &run
	}
	view.RunsToday = facts.runsToday
	return view
}

func (s *Server) runView(ctx context.Context, r store.RunRecord) api.Run {
	view := api.Run{
		ID: r.ID, RoutineID: r.RoutineID, RoutineName: r.RoutineName, TriggerID: r.TriggerID, TriggerKind: api.TriggerKind(r.TriggerKind),
		Manual: strings.HasPrefix(r.DedupKey, "manual:"), ScheduledFor: r.ScheduledFor, Status: r.Status, Reason: r.Reason,
		Outcome: r.Outcome, Summary: r.Summary, Prompt: displayText(r.Prompt), Event: shownPayload(r.Event), SandboxID: r.SandboxID, SandboxName: r.SandboxName,
		MessageID: r.MessageID, StateDetail: r.StateDetail, CreatedAt: r.CreatedAt, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt,
		URL: s.cfg.BaseURL + "/api/v1/runs/" + r.ID, Attempt: max(r.Attempt, 1), Tries: max(r.Tries, 1), FirstRunID: r.FirstRunID, PrevRunID: r.PrevRunID, NextRunID: r.NextRunID,
	}
	if r.RetryPending() {
		view.RetryAt = r.RetryAt
	}
	if r.SessionID != "" && r.ClaudeID != "" {
		view.Session = &api.SessionRef{Key: r.SessionID, SandboxID: cmpOr(r.SessionSandboxID, r.SandboxID), SandboxName: cmpOr(r.SessionSandbox, r.SandboxName), ClaudeID: r.ClaudeID}
	}
	return view
}

func (s *Server) hookRunView(r store.RunRecord) api.Run {
	view := api.Run{
		ID: r.ID, RoutineID: r.RoutineID, TriggerID: r.TriggerID, TriggerKind: api.TriggerKind(r.TriggerKind),
		ScheduledFor: r.ScheduledFor, Status: r.Status, Reason: r.Reason, CreatedAt: r.CreatedAt, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt,
		URL: s.cfg.BaseURL + "/api/v1/runs/" + r.ID, Attempt: max(r.Attempt, 1), Tries: max(r.Tries, 1),
	}
	if r.RetryPending() {
		view.RetryAt = r.RetryAt
	}
	return view
}

func (s *Server) publishRoutine(ctx context.Context, id string) {
	r, err := s.store.Routine(ctx, id)
	if err != nil {
		return
	}
	view := s.routineView(ctx, r, nil)
	s.events.Publish(api.Event{Type: "routine", Routine: &view, UserID: r.UserID})
}

func (s *Server) publishRun(ctx context.Context, id string) {
	r, err := s.store.Run(ctx, id)
	if err != nil {
		return
	}
	view := s.runView(ctx, r)
	s.events.Publish(api.Event{Type: "run", Run: &view, UserID: r.UserID})
}

func (s *Server) visibleRoutine(ctx context.Context, p principal, r store.RoutineRecord) bool {
	return p.admin() || r.UserID == p.user.ID && s.routineInReach(ctx, p, r)
}

func (s *Server) lookupRoutine(w http.ResponseWriter, r *http.Request) (store.RoutineRecord, bool) {
	ctx := r.Context()
	p := principalFrom(ctx)
	ref := r.PathValue("id")
	rec, err := s.store.Routine(ctx, ref)
	if errors.Is(err, store.ErrNotFound) {
		rec, err = s.store.RoutineByName(ctx, p.user.ID, ref)
	}
	if errors.Is(err, store.ErrNotFound) || err == nil && !s.visibleRoutine(ctx, p, rec) {
		writeError(w, http.StatusNotFound, fmt.Sprintf("routine %q not found", ref))
		return rec, false
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return rec, false
	}
	return rec, true
}

func (s *Server) routineRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/routines", s.auth(s.handleListRoutines))
	mux.HandleFunc("POST /api/v1/routines", s.auth(s.handleCreateRoutine))
	mux.HandleFunc("GET /api/v1/routines/health", s.auth(s.handleRoutinesHealth))
	mux.HandleFunc("GET /api/v1/routines/{id}", s.auth(s.handleGetRoutine))
	mux.HandleFunc("PATCH /api/v1/routines/{id}", s.auth(s.handleUpdateRoutine))
	mux.HandleFunc("DELETE /api/v1/routines/{id}", s.auth(s.handleDeleteRoutine))
	mux.HandleFunc("POST /api/v1/routines/{id}/run", s.auth(s.handleRunRoutine))
	mux.HandleFunc("GET /api/v1/routines/{id}/runs", s.auth(s.handleListRuns))
	mux.HandleFunc("POST /api/v1/routines/{id}/triggers/{tid}/rotate", s.auth(s.handleRotateTrigger))
	mux.HandleFunc("PUT /api/v1/routines/{id}/triggers/{tid}/signing", s.auth(s.handleSetWebhookSigning))
	mux.HandleFunc("DELETE /api/v1/routines/{id}/triggers/{tid}/signing", s.auth(s.handleSetWebhookSigning))
	mux.HandleFunc("GET /api/v1/runs/{id}", s.handleGetRun)
	mux.HandleFunc("POST /api/v1/runs/{id}/cancel", s.auth(s.handleCancelRun))
	mux.HandleFunc("POST /api/v1/runs/{id}/retry", s.auth(s.handleRetryRun))
	mux.HandleFunc("POST /api/v1/automation/pause", s.auth(s.handlePauseAutomation))
	mux.HandleFunc("POST /api/v1/automation/resume", s.auth(s.handleResumeAutomation))
	mux.HandleFunc("POST /api/v1/automation/stop", s.auth(s.handleStopAutomation))
	mux.HandleFunc("POST /hooks/r/{token}", s.handleRoutineWebhook)
	mux.HandleFunc("GET /hooks/r/{token}", s.handleRoutineWebhookOpened)
	mux.HandleFunc("POST /hooks/{token}", s.handleRetiredHook)
	mux.HandleFunc("GET /api/v1/sandboxes/{id}/sessions/{sid}/messages", s.sandboxAuth(s.sharedWith(rightView, s.handleListMessages)))
	mux.HandleFunc("POST /api/v1/sandboxes/{id}/sessions/{sid}/messages", s.sandboxAuth(s.sharedWith(rightUse, s.touchedBy(activityAPI, s.handleSendMessage))))
	mux.HandleFunc("POST /api/v1/sandboxes/{id}/sessions/{sid}/messages/now", s.sandboxAuth(s.sharedWith(rightUse, s.touchedBy(activityAPI, s.handleSendWaitingNow))))
	mux.HandleFunc("DELETE /api/v1/sandboxes/{id}/sessions/{sid}/messages/{mid}", s.sandboxAuth(s.sharedWith(rightUse, s.handleCancelMessage)))
	mux.HandleFunc("POST /api/v1/sandboxes/{id}/sessions/{sid}/messages/{mid}/resend", s.sandboxAuth(s.sharedWith(rightUse, s.handleResendMessage)))
	mux.HandleFunc("POST /api/v1/sandboxes/{id}/sessions/{sid}/messages/{mid}/now", s.sandboxAuth(s.sharedWith(rightUse, s.touchedBy(activityAPI, s.handleSendMessageNow))))
	mux.HandleFunc("POST /api/v1/sandboxes/{id}/sessions/{sid}/input", s.sandboxAuth(s.sharedWith(rightUse, s.touchedBy(activityAPI, s.handleSessionInput))))
	mux.HandleFunc("POST /api/v1/sandboxes/{id}/sessions/{sid}/interrupt", s.sandboxAuth(s.sharedWith(rightUse, s.handleInterruptSession)))
	mux.HandleFunc("POST /api/v1/sandboxes/{id}/sessions/{sid}/stop", s.sandboxAuth(s.sharedWith(rightUse, s.handleStopSession)))
	mux.HandleFunc("POST /api/v1/meta/hooks", s.meta(s.handleMetaHook))
	mux.HandleFunc("POST /api/v1/meta/routines/schedule", s.meta(s.handleMetaSchedule))
	mux.HandleFunc("POST /api/v1/meta/routines/suggest", s.meta(s.handleMetaSuggest))
	mux.HandleFunc("GET /api/v1/meta/routines", s.meta(s.handleMetaListRoutines))
	mux.HandleFunc("POST /api/v1/meta/routines/{id}/cancel", s.meta(s.handleMetaCancelRoutine))
	mux.HandleFunc("POST /api/v1/meta/runs/report", s.meta(s.handleMetaReportRun))
}

func allFired(triggers []store.TriggerRecord) bool {
	for _, t := range triggers {
		if t.Kind != api.TriggerOnce || t.NextFireAt != nil {
			return false
		}
	}
	return len(triggers) > 0
}

func (s *Server) handleListRoutines(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p := principalFrom(ctx)
	userID := p.user.ID
	if p.admin() && r.URL.Query().Get("all") == "1" {
		userID = ""
	}
	recs, err := s.store.UserRoutines(ctx, userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	reachable := make([]store.RoutineRecord, 0, len(recs))
	for _, rec := range recs {
		if s.routineInReach(ctx, p, rec) {
			reachable = append(reachable, rec)
		}
	}
	writeJSON(w, http.StatusOK, s.routineViews(ctx, userID, reachable))
}

func (s *Server) handleGetRoutine(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupRoutine(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.routineView(r.Context(), rec, nil))
}

func (s *Server) handleCreateRoutine(w http.ResponseWriter, r *http.Request) {
	var in api.RoutineInput
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	p := principalFrom(ctx)
	if p.scoped() {
		writeError(w, http.StatusForbidden, "sandbox tokens can't create routines")
		return
	}
	base := store.RoutineRecord{ID: newRoutineID(), UserID: p.user.ID, Status: api.RoutineActive, CreatedBy: "user"}
	draft, err := s.applyRoutineInput(ctx, p, base, nil, in, true)
	if err != nil {
		writeFailure(w, err)
		return
	}
	if err := s.store.CreateRoutine(ctx, draft.routine, draft.triggers); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.clockPoke()
	s.publishRoutine(ctx, draft.routine.ID)
	saved, _ := s.store.Routine(ctx, draft.routine.ID)
	writeJSON(w, http.StatusCreated, s.routineView(ctx, saved, draft.tokens))
}

func (s *Server) handleUpdateRoutine(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupRoutine(w, r)
	if !ok {
		return
	}
	var in api.RoutineInput
	if err := readJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	if principalFrom(ctx).scoped() {
		writeError(w, http.StatusForbidden, "sandbox tokens can't change routines")
		return
	}
	existing, _ := s.store.RoutineTriggers(ctx, rec.ID)
	wasPaused := rec.Status == api.RoutinePaused || rec.Status == api.RoutineSuggested
	if in.Status != nil && *in.Status == api.RoutineActive && rec.Status == api.RoutineSuggested {
		rec.CreatedBy = "claude"
	}
	draft, err := s.applyRoutineInput(ctx, principalFrom(ctx), rec, existing, in, false)
	if err != nil {
		writeFailure(w, err)
		return
	}
	if err := s.store.UpdateRoutine(ctx, draft.routine, draft.triggers); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if draft.routine.Status == api.RoutinePaused && !wasPaused {
		s.skipQueuedRuns(ctx, rec.ID, "the routine is paused")
	}
	s.clockPoke()
	s.publishRoutine(ctx, rec.ID)
	saved, _ := s.store.Routine(ctx, rec.ID)
	writeJSON(w, http.StatusOK, s.routineView(ctx, saved, draft.tokens))
}

func (s *Server) skipQueuedRuns(ctx context.Context, routineID, reason string) {
	runs, _ := s.store.RoutineRuns(ctx, routineID, 50)
	for _, run := range runs {
		if run.Status == api.RunQueued {
			s.store.LeaveActive(ctx, run.ID, store.RunExit{Status: api.RunSkipped, Reason: reason, Now: time.Now().UTC()})
			s.publishRun(ctx, run.ID)
		}
	}
}

func (s *Server) handleDeleteRoutine(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupRoutine(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	if principalFrom(ctx).scoped() {
		writeError(w, http.StatusForbidden, "sandbox tokens can't delete routines")
		return
	}
	s.deleteRoutine(ctx, rec)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteRoutine(ctx context.Context, rec store.RoutineRecord) {
	runs, _ := s.store.RoutineRuns(ctx, rec.ID, routineRunHistory)
	for _, run := range runs {
		if run.Active() || run.Status == api.RunQueued {
			s.finishRun(ctx, run.ID, store.RunExit{Status: api.RunCancelled, Reason: "the routine was deleted"})
		}
	}
	s.store.DeleteRoutine(ctx, rec.ID)
	s.events.Publish(api.Event{Type: "routine.deleted", Deleted: rec.ID, UserID: rec.UserID})
}

func (s *Server) handleRunRoutine(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupRoutine(w, r)
	if !ok {
		return
	}
	run, err := s.manualRun(r.Context(), rec, s.lastPayload(r.Context(), rec))
	if err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, run)
}

func (s *Server) handleListRuns(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupRoutine(w, r)
	if !ok {
		return
	}
	limit := 50
	fmt.Sscan(r.URL.Query().Get("limit"), &limit)
	limit = min(max(limit, 1), routineRunHistory)
	runs, err := s.store.RoutineRuns(r.Context(), rec.ID, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]api.Run, 0, len(runs))
	for _, run := range runs {
		out = append(out, s.runView(r.Context(), run))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleRotateTrigger(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupRoutine(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	t, err := s.store.Trigger(ctx, r.PathValue("tid"))
	if err != nil || t.RoutineID != rec.ID || t.Kind != api.TriggerWebhook {
		writeError(w, http.StatusNotFound, "no such webhook trigger")
		return
	}
	token := newWebhookToken()
	if err := s.store.SetTriggerSecret(ctx, t.ID, hashToken(token)); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, api.RoutineTrigger{ID: t.ID, Kind: t.Kind, URL: s.webhookURL(token), Describe: "On webhook", Enabled: t.Enabled})
}

func (s *Server) handleSetWebhookSigning(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupRoutine(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	t, err := s.store.Trigger(ctx, r.PathValue("tid"))
	if err != nil || t.RoutineID != rec.ID || t.Kind != api.TriggerWebhook {
		writeError(w, http.StatusNotFound, "no such webhook trigger")
		return
	}
	secret := ""
	if r.Method == http.MethodPut {
		var req api.WebhookSigningRequest
		if r.ContentLength != 0 {
			if err := readJSON(r, &req); err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
		}
		if req.Secret == "" {
			req.Secret = api.GenerateWebhookSecret
		}
		if secret, err = webhookSigningSecret(req.Secret); err != nil {
			writeFailure(w, err)
			return
		}
	}
	if err := s.store.SetTriggerSigning(ctx, t.ID, secret); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.publishRoutine(ctx, rec.ID)
	writeJSON(w, http.StatusOK, api.RoutineTrigger{ID: t.ID, Kind: t.Kind, Signed: secret != "", Secret: secret, Describe: "On webhook", Enabled: t.Enabled})
}

func (s *Server) runForCaller(w http.ResponseWriter, r *http.Request) (store.RunRecord, bool) {
	ctx := r.Context()
	run, err := s.store.Run(ctx, r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "run not found")
		return run, false
	}
	if p, ok := s.authenticate(r); ok && (p.admin() || p.user.ID == run.UserID && s.runInReach(ctx, p, run)) {
		return run, true
	}
	token := r.URL.Query().Get("token")
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer whr_") {
		token = strings.TrimPrefix(h, "Bearer ")
	}
	if token != "" {
		if t, err := s.store.TriggerBySecret(ctx, hashToken(token)); err == nil && t.ID == run.TriggerID {
			return run, true
		}
	}
	writeError(w, http.StatusNotFound, "run not found")
	return run, false
}

func (s *Server) runInReach(ctx context.Context, p principal, run store.RunRecord) bool {
	if !p.restricted() {
		return true
	}
	if !p.scoped() {
		rec, err := s.store.Routine(ctx, run.RoutineID)
		return err == nil && s.routineInReach(ctx, p, rec)
	}
	if s.inLineage(ctx, p, run.SandboxID) {
		return true
	}
	rec, err := s.store.Routine(ctx, run.RoutineID)
	return err == nil && s.inLineage(ctx, p, rec.CreatedSandbox)
}

func (s *Server) handleGetRun(w http.ResponseWriter, r *http.Request) {
	run, ok := s.runForCaller(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.runView(r.Context(), run))
}

func (s *Server) ownRun(w http.ResponseWriter, r *http.Request) (store.RunRecord, bool) {
	ctx := r.Context()
	run, err := s.store.Run(ctx, r.PathValue("id"))
	p := principalFrom(ctx)
	if err != nil || !(p.admin() || p.user.ID == run.UserID) {
		writeError(w, http.StatusNotFound, "run not found")
		return run, false
	}
	return run, true
}

func (s *Server) handleCancelRun(w http.ResponseWriter, r *http.Request) {
	run, ok := s.ownRun(w, r)
	if !ok {
		return
	}
	if run.Final() {
		writeError(w, http.StatusConflict, "this run is already "+string(run.Status))
		return
	}
	s.stopRun(r.Context(), run, api.RunCancelled, "cancelled by you")
	saved, _ := s.store.Run(r.Context(), run.ID)
	writeJSON(w, http.StatusOK, s.runView(r.Context(), saved))
}

func (s *Server) handleRetryRun(w http.ResponseWriter, r *http.Request) {
	run, ok := s.ownRun(w, r)
	if !ok {
		return
	}
	rec, err := s.store.Routine(r.Context(), run.RoutineID)
	if err != nil {
		writeError(w, http.StatusNotFound, "routine not found")
		return
	}
	if run.RetryPending() {
		next, err := s.retryRun(r.Context(), run, true)
		if err != nil {
			writeFailure(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, s.runView(r.Context(), next))
		return
	}
	again, err := s.manualRun(r.Context(), rec, run.Event)
	if err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, again)
}

func (s *Server) handlePauseAutomation(w http.ResponseWriter, r *http.Request) {
	s.setAutomationPaused(w, r, true)
}

func (s *Server) handleResumeAutomation(w http.ResponseWriter, r *http.Request) {
	s.setAutomationPaused(w, r, false)
}

func (s *Server) setAutomationPaused(w http.ResponseWriter, r *http.Request, paused bool) {
	ctx := r.Context()
	userID := principalFrom(ctx).user.ID
	if err := s.store.SetAutomationPaused(ctx, userID, paused); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if paused {
		recs, _ := s.store.UserRoutines(ctx, userID)
		for _, rec := range recs {
			s.skipQueuedRuns(ctx, rec.ID, "automation is paused")
		}
	}
	s.handleRoutinesHealth(w, r)
}

func (s *Server) handleStopAutomation(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := principalFrom(ctx).user.ID
	if err := s.store.SetAutomationPaused(ctx, userID, true); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	runs, _ := s.store.OpenRuns(ctx)
	for _, run := range runs {
		if run.UserID == userID {
			s.stopRun(ctx, run, api.RunCancelled, "stopped by you")
		}
	}
	retries, _ := s.store.PendingRetries(ctx)
	for _, run := range retries {
		if run.UserID == userID {
			s.store.DropRetry(ctx, run.ID)
			s.publishRun(ctx, run.ID)
			s.publishRoutine(ctx, run.RoutineID)
		}
	}
	s.handleRoutinesHealth(w, r)
}

func (s *Server) handleRoutinesHealth(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := principalFrom(ctx).user.ID
	now := time.Now().UTC()
	h := api.RoutinesHealth{}
	s.clock.mu.Lock()
	if !s.clock.lastTick.IsZero() {
		t := s.clock.lastTick
		h.LastTick = &t
		h.Running = now.Sub(t) < 2*clockMaxSleep
	}
	h.Stuck = append(h.Stuck, s.clock.stuck...)
	s.clock.mu.Unlock()
	if next, err := s.store.NextTriggerAt(ctx); err == nil && next != nil && next.Before(now) {
		h.LagSeconds = now.Sub(*next).Seconds()
	}
	if st, err := s.store.JobStats(ctx, now); err == nil {
		h.JobsReady = st.Ready
		if st.OldestReady != nil {
			h.OldestJobAge = now.Sub(*st.OldestReady).Seconds()
		}
	}
	h.AutomationPaused, _ = s.store.AutomationPaused(ctx, userID)
	h.RunsToday, _ = s.store.RunsStartedSince(ctx, userID, now.Add(-24*time.Hour))
	writeJSON(w, http.StatusOK, h)
}

func (s *Server) pauseRoutinesIn(ctx context.Context, sandbox store.SandboxRecord) {
	active, err := s.store.Routines(ctx, `WHERE r.status = ?`, string(api.RoutineActive))
	if err != nil {
		s.log.Warn("routines of a deleted sandbox", "sandbox", sandbox.Name, "err", err)
		return
	}
	for _, rec := range active {
		if !s.routineLivesIn(ctx, rec, sandbox.ID) {
			continue
		}
		reason := "since its sandbox " + sandbox.Name + " was deleted. Choose another sandbox under Where, then turn it back on."
		if rec.Action == api.ActionMessage {
			reason = "since the sandbox of the session it messages, " + sandbox.Name + ", was deleted. Choose another session under Where, then turn it back on."
		}
		if err := s.store.SetRoutineStatus(ctx, rec.ID, api.RoutinePaused, reason); err != nil {
			s.log.Warn("pause routine of a deleted sandbox", "routine", rec.Name, "err", err)
			continue
		}
		s.publishRoutine(ctx, rec.ID)
	}
}

func (s *Server) routineLivesIn(ctx context.Context, rec store.RoutineRecord, sandboxID string) bool {
	if rec.Action == api.ActionMessage {
		session, err := s.store.Session(ctx, rec.SessionID)
		return err == nil && session.SandboxID == sandboxID
	}
	return (rec.Place.Kind == "sandbox" || rec.Place.Kind == "fork") && rec.Place.Sandbox == sandboxID
}
