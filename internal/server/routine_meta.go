package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/schedule"
	"github.com/Askrike/ent/internal/store"
)

const (
	claudeOneShotsPerSandbox = 10
	claudeRoutinesPerUser    = 20
	routineTurnSchedules     = 5
	webhookBodyLimit         = 1 << 20
)

func (s *Server) callerSession(ctx context.Context, rec store.SandboxRecord, c api.ToolCaller) (store.SessionRecord, error) {
	if c.PID > 0 {
		if sess, err := s.store.SessionByPID(ctx, rec.ID, c.PID); err == nil && (c.ClaudeID == "" || sess.ClaudeID == c.ClaudeID) {
			return sess, nil
		}
	}
	if c.ClaudeID != "" && sessionIDPattern.MatchString(c.ClaudeID) {
		if sess, err := s.store.SessionByClaude(ctx, rec.ID, c.ClaudeID); err == nil {
			return sess, nil
		}
		return s.ensureSession(ctx, rec, c.ClaudeID)
	}
	return store.SessionRecord{}, failWith(http.StatusBadRequest, "ent could not tell which Claude session this is; try again after your next message")
}

func automatedTurn(sess store.SessionRecord) string {
	switch sess.TurnKind {
	case string(api.KindRoutine):
		return "a routine run"
	case string(api.KindAPI):
		return "an API call"
	case string(api.KindSlack):
		return "a Slack message"
	}
	return ""
}

func (s *Server) turnFromReminder(ctx context.Context, sess store.SessionRecord) bool {
	if sess.TurnMessageID == "" {
		return false
	}
	m, err := s.store.Message(ctx, sess.TurnMessageID)
	return err == nil && s.fromReminder(ctx, m)
}

func (s *Server) checkClaudeMayCreate(ctx context.Context, sess store.SessionRecord, scheduling bool) error {
	if from := automatedTurn(sess); from != "" {
		if from == "a routine run" && s.turnFromReminder(ctx, sess) {
			from = "a reminder"
		}
		switch {
		case scheduling && from == "a routine run":
			if err := s.checkRoutineTurnSchedules(ctx, sess); err != nil {
				return err
			}
		case scheduling:
			return failWith(http.StatusForbidden, "This turn was started by "+from+", not by the user or a routine run, so it can't schedule messages; trying again won't help. Do what you can now, and end your reply with what you would have scheduled, so the user can set it up.")
		default:
			return failWith(http.StatusForbidden, "This turn was started by "+from+", not by the user, so it can't create routines; trying again won't help. Do what you can now, and end your reply (and report_run's summary, in a routine run) with the routine you would have created, so the user can set it up.")
		}
	}
	n, err := s.store.CountRoutines(ctx, `WHERE r.user_id = ? AND r.created_by = 'claude' AND r.status IN ('active','paused','suggested')`, sess.UserID)
	if err != nil {
		return err
	}
	if n >= claudeRoutinesPerUser {
		return failWith(http.StatusTooManyRequests, fmt.Sprintf("The user already has %d routines made by Claude. Ask them to remove some in ent's Routines page first.", n))
	}
	return nil
}

func (s *Server) checkRoutineTurnSchedules(ctx context.Context, sess store.SessionRecord) error {
	for _, run := range s.openRunsOf(ctx, sess.ID) {
		if rec, err := s.store.Routine(ctx, run.RoutineID); err == nil && run.CreatedSandbox && rec.Place.Cleanup == "delete" {
			return failWith(http.StatusForbidden, "This routine run's sandbox is deleted after the run, so a message scheduled back to this session would never arrive. Say in report_run's summary what you would have scheduled instead.")
		}
	}
	n, err := s.store.CountRoutines(ctx, `WHERE r.status = 'active' AND r.created_by = 'claude' AND r.action = 'message' AND r.session_id = ?`, sess.ID)
	if err != nil {
		return err
	}
	if n >= routineTurnSchedules {
		return failWith(http.StatusTooManyRequests, fmt.Sprintf("This session already has %d scheduled messages from Claude waiting, and a routine run can only schedule while fewer than %d are. Cancel one with cancel_routine, or say in report_run's summary what you would have scheduled.", n, routineTurnSchedules))
	}
	return nil
}

func toolText(text string) map[string]string { return map[string]string{"text": text} }

func (s *Server) handleMetaSchedule(w http.ResponseWriter, r *http.Request) {
	var req api.ScheduleRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	rec := metaSandbox(r)
	sess, err := s.callerSession(ctx, rec, req.Caller)
	if err == nil {
		err = s.checkClaudeMayCreate(ctx, sess, true)
	}
	if err != nil {
		writeFailure(w, err)
		return
	}
	pending, _ := s.store.CountRoutines(ctx, `WHERE r.status = 'active' AND r.created_by = 'claude' AND r.action = 'message' AND r.session_id IN (SELECT id FROM claude_sessions WHERE sandbox_id = ?)`, rec.ID)
	if pending >= claudeOneShotsPerSandbox {
		writeError(w, http.StatusTooManyRequests, "This sandbox already has 10 scheduled messages from Claude waiting. Cancel one with cancel_routine first.")
		return
	}
	owner, err := s.store.User(ctx, rec.UserID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	routine, err := s.scheduleMessage(ctx, scheduleSpec{sandbox: rec, session: sess, user: owner, text: req.Prompt, at: req.At, tz: req.Timezone, createdBy: "claude", createdIn: sess.ID, deliverWithin: req.DeliverWithin, consult: req.Consult, name: req.Name})
	if err != nil {
		writeFailure(w, err)
		return
	}
	loc := routineLocation(routine.Timezone)
	at := *routine.Triggers[0].At
	zoneKnown := req.Timezone != "" || s.userZoneKnown(ctx, owner.ID)
	zone := "the user's time zone " + loc.String()
	switch {
	case req.Timezone != "":
		zone = "the time zone " + loc.String()
	case !zoneKnown:
		zone = "UTC"
	}
	text := fmt.Sprintf("Scheduled reminder (routine %s) for %s, %s, in %s. At that time ent will send the prompt to this session as a new message, starting the sandbox and resuming the session if needed. It shows as a reminder card in this session with Change time and Cancel buttons, so point the user there rather than to the Routines page. The user can change or cancel it without telling you, so check list_routines before you mention it again.", routine.ID, schedule.Echo(at, loc), untilWords(time.Until(at)), zone)
	if !zoneKnown {
		text += unknownZoneNote
	}
	writeJSON(w, http.StatusCreated, api.RoutineToolResult{Routine: routine, Text: text})
}

func untilWords(d time.Duration) string {
	minutes := int64(d.Round(time.Minute) / time.Minute)
	if minutes < 1 {
		minutes = 1
	}
	days, hours, mins := minutes/(24*60), minutes/60%24, minutes%60
	var parts []string
	if days > 0 {
		parts = append(parts, plural(days, "day"))
	}
	if hours > 0 {
		parts = append(parts, plural(hours, "hour"))
	}
	if mins > 0 && days == 0 {
		parts = append(parts, plural(mins, "minute"))
	}
	return strings.Join(parts, " ") + " from now"
}

func plural(n int64, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return strconv.FormatInt(n, 10) + " " + unit + "s"
}

const unknownZoneNote = " The user's time zone is not known to ent yet, so this time is in UTC. If they meant a local time, ask which time zone they are in, cancel this one and call again with timezone set."

var confirmationWords = []string{"yes", "y", "yep", "yeah", "yup", "ok", "okay", "sure", "confirm", "confirmed", "do it", "go ahead", "create it", "please do", "sounds good", "absolutely", "ja", "japp", "gör det", "kör"}

const confirmationLimit = 200

func humanTurnText(m store.MessageRecord) string {
	if m.Kind == api.KindPerson {
		return m.Text
	}
	return ""
}

func wordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }

func plainConfirmation(text string) bool {
	if utf8.RuneCountInString(text) > confirmationLimit {
		return false
	}
	trimmed := strings.ToLower(strings.TrimFunc(text, func(r rune) bool { return !wordRune(r) }))
	for _, word := range confirmationWords {
		rest, ok := strings.CutPrefix(trimmed, word)
		if !ok {
			continue
		}
		if next, _ := utf8.DecodeRuneInString(rest); rest == "" || !wordRune(next) {
			return true
		}
	}
	return false
}

func confirmedByUser(sess store.SessionRecord) bool {
	return humanTurn(sess) && plainConfirmation(sess.TurnText)
}

func routineTitle(name string) string {
	title := strings.TrimSpace(name)
	if runes := []rune(title); len(runes) > routineTitleLimit {
		title = strings.TrimSpace(string(runes[:routineTitleLimit]))
	}
	if title == slugName(title) {
		return ""
	}
	return title
}

func sameSlugBase(name, base string) bool {
	if name == base {
		return true
	}
	suffix, ok := strings.CutPrefix(name, base+"-")
	if !ok {
		return false
	}
	_, err := strconv.Atoi(suffix)
	return err == nil
}

func (s *Server) matchingSuggestion(ctx context.Context, sessionID, slug, prompt string) (store.RoutineRecord, bool) {
	return s.matchingRoutine(ctx, sessionID, slug, prompt, api.RoutineSuggested)
}

func (s *Server) matchingRoutine(ctx context.Context, sessionID, slug, prompt string, status api.RoutineStatus) (store.RoutineRecord, bool) {
	candidates, _ := s.store.Routines(ctx, `WHERE r.created_in = ? AND r.status = ? ORDER BY r.created_at DESC`, sessionID, string(status))
	for _, candidate := range candidates {
		if sameSlugBase(candidate.Name, slug) || candidate.Prompt == prompt {
			return candidate, true
		}
	}
	return store.RoutineRecord{}, false
}

func routineLabel(r store.RoutineRecord) string {
	if r.Title != "" {
		return r.Title
	}
	return humanRoutineName(r.Name)
}

func humanRoutineName(name string) string {
	words := strings.TrimSpace(strings.Join(strings.FieldsFunc(name, func(r rune) bool { return r == '-' || r == '_' }), " "))
	if words == "" {
		return name
	}
	first, size := utf8.DecodeRuneInString(words)
	return string(unicode.ToUpper(first)) + words[size:]
}

func (s *Server) notifyRoutineCreated(ctx context.Context, view api.Routine, userID string) {
	subs, err := s.store.PushSubscriptions(ctx)
	if err != nil {
		return
	}
	label := view.Title
	if label == "" {
		label = humanRoutineName(view.Name)
	}
	body := view.Describe + " · " + strings.TrimPrefix(view.Target, "→ ")
	msg := pushMessage{Title: "Claude created routine " + label, Body: clip(body, pushBodyLimit), URL: "/routines/" + view.Name, Tag: "routine/" + view.ID}
	for _, sub := range subs {
		if sub.UserID == userID {
			s.deliver(ctx, sub, msg)
		}
	}
}

func (s *Server) handleMetaSuggest(w http.ResponseWriter, r *http.Request) {
	var req api.SuggestRoutineRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	rec := metaSandbox(r)
	sess, err := s.callerSession(ctx, rec, req.Caller)
	if err == nil {
		err = s.checkClaudeMayCreate(ctx, sess, false)
	}
	if err != nil {
		writeFailure(w, err)
		return
	}
	schedules := 0
	for _, given := range []bool{req.Cron != "", req.Every != "", req.Webhook, req.GitHub != nil} {
		if given {
			schedules++
		}
	}
	if schedules != 1 {
		writeError(w, http.StatusBadRequest, "give exactly one of cron, every, webhook or github")
		return
	}
	now := time.Now().UTC()
	tz := req.Timezone
	if tz == "" {
		tz = s.userLocation(ctx, rec.UserID).String()
	}
	if !validTimezone(tz) {
		writeError(w, http.StatusBadRequest, unknownTimezone(tz))
		return
	}
	loc := routineLocation(tz)
	trigger := api.RoutineTriggerInput{Kind: api.TriggerCron, Cron: req.Cron}
	if req.Every != "" {
		trigger = api.RoutineTriggerInput{Kind: api.TriggerInterval, Every: req.Every}
	}
	if req.Webhook {
		trigger = api.RoutineTriggerInput{Kind: api.TriggerWebhook}
	}
	if req.GitHub != nil {
		trigger = api.RoutineTriggerInput{Kind: api.TriggerGitHub, Repo: req.GitHub.Repo, Events: req.GitHub.Events, Branch: req.GitHub.Branch}
	}
	built, err := s.buildTriggers([]api.RoutineTriggerInput{trigger}, nil, loc, now, minClaudeRoutinePeriod)
	if err == nil {
		err = s.checkGitHubTriggers(ctx, rec.UserID, built.triggers, nil)
	}
	if err != nil {
		writeFailure(w, err)
		return
	}
	prompt := strings.TrimSpace(req.Prompt)
	title := routineTitle(req.Name)
	slug := slugName(strings.TrimSpace(req.Name))
	if strings.TrimSpace(req.Name) == "" || slug == "routine" {
		slug = slugName(prompt)
	}
	routine := store.RoutineRecord{
		ID: newRoutineID(), UserID: rec.UserID, Title: title, Prompt: prompt,
		Status: api.RoutineSuggested, Consult: req.Consult, Timezone: tz, CreatedBy: "claude", CreatedIn: sess.ID,
	}
	if routine.Prompt == "" || len(routine.Prompt) > routinePromptLimit {
		writeError(w, http.StatusBadRequest, "the prompt must be between 1 byte and 100 KB")
		return
	}
	switch req.Place {
	case "this_session":
		routine.Action, routine.SessionID = api.ActionMessage, sess.ID
	case "new_session", "fork":
		routine.Action = api.ActionStart
		routine.Place = api.Place{Kind: "sandbox", Sandbox: rec.ID}
		if req.Place == "fork" {
			routine.Place = api.Place{Kind: "fork", Sandbox: rec.ID, Cleanup: "delete"}
		}
		routine.SessionOpts = api.SessionOpts{Cwd: sess.Cwd}
	default:
		writeError(w, http.StatusBadRequest, "place must be this_session, new_session or fork")
		return
	}
	routine.Policy = defaultPolicy(routine.Action, nil)
	if req.Expires != "" {
		at, err := schedule.ParseAt(req.Expires, now, loc)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		routine.ExpiresAt = &at
	}
	if existing, ok := s.matchingRoutine(ctx, sess.ID, slug, prompt, api.RoutineActive); ok {
		view := s.routineView(ctx, existing, nil)
		text := fmt.Sprintf("Already active: routine %s (%s), %s, %s. The user created it, for example with Create routine on the card, so nothing new was made. Tell them it is set up. To change it, cancel it with cancel_routine and create the new version, or point them to its page under Routines.", view.ID, routineLabel(existing), view.Describe, strings.TrimPrefix(view.Target, "→ "))
		writeJSON(w, http.StatusOK, api.RoutineToolResult{Routine: view, Text: text})
		return
	}
	honored := req.Confirmed && confirmedByUser(sess)
	if honored {
		routine.Status = api.RoutineActive
	}
	match, matched := store.RoutineRecord{}, false
	if honored {
		match, matched = s.matchingSuggestion(ctx, sess.ID, slug, prompt)
	}
	if matched {
		routine.ID, routine.Name, routine.CreatedAt = match.ID, match.Name, match.CreatedAt
		err = s.store.UpdateRoutine(ctx, routine, built.triggers)
	} else {
		routine.Name = s.uniqueRoutineName(ctx, rec.UserID, slug)
		err = s.store.CreateRoutine(ctx, routine, built.triggers)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if honored {
		s.clockPoke()
	}
	s.publishRoutine(ctx, routine.ID)
	saved, _ := s.store.Routine(ctx, routine.ID)
	view := s.routineView(ctx, saved, nil)
	where := strings.TrimPrefix(view.Target, "→ ")
	if saved.Place.Kind == "fork" && saved.Place.Cleanup == "delete" {
		where += ", which is deleted once each run has ended and the copy has sat idle for 10 minutes"
	}
	label := routineLabel(saved)
	var text string
	switch {
	case honored:
		s.notifyRoutineCreated(ctx, view, rec.UserID)
		text = fmt.Sprintf("Created routine %s (%s): %s, %s. It is active now. The user can undo it from the line in this session or on ent's Routines page.", view.ID, label, view.Describe, where)
		for _, token := range built.tokens {
			text += fmt.Sprintf(" Its link, shown only now: %s . Give it to the user in full on its own line and say where to add it, such as the repo's Settings → Webhooks; anyone with the link can start a run. Make a new link on the routine's page replaces it.", s.webhookURL(token))
		}
	case req.Confirmed:
		text = fmt.Sprintf("Suggested routine %s (%s): %s, %s. Not active yet: the user's latest message was not a plain confirmation. Ask them to reply yes, or to click Create routine on the card in ent.", view.ID, label, view.Describe, where)
	default:
		text = fmt.Sprintf("Suggested routine %s (%s): %s, %s. Nothing runs yet: it shows as a proposal card in this session and on ent's Routines page. The card has Create routine, Change… and Dismiss buttons, so ask the user to press one or reply yes; when they reply yes, call create_routine again with confirmed: true. The buttons do not tell you, so check list_routines before you mention the routine again.", view.ID, label, view.Describe, where)
	}
	if req.Webhook && !honored {
		text += " If the user clicks Create routine on the card instead of replying, its link is made with Make a new link on the routine's page."
	}
	if req.Timezone == "" && req.Cron != "" && !s.userZoneKnown(ctx, rec.UserID) {
		text += unknownZoneNote
	}
	writeJSON(w, http.StatusCreated, api.RoutineToolResult{Routine: view, Text: text})
}

func (s *Server) sandboxRoutines(ctx context.Context, rec store.SandboxRecord) []store.RoutineRecord {
	all, _ := s.store.UserRoutines(ctx, rec.UserID)
	var out []store.RoutineRecord
	for _, r := range all {
		if r.Place.Sandbox == rec.ID {
			out = append(out, r)
			continue
		}
		if r.SessionID != "" {
			if sess, err := s.store.Session(ctx, r.SessionID); err == nil && sess.SandboxID == rec.ID {
				out = append(out, r)
			}
		}
	}
	return out
}

func (s *Server) handleMetaListRoutines(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rec := metaSandbox(r)
	pid, _ := strconv.Atoi(r.URL.Query().Get("pid"))
	sess, _ := s.callerSession(ctx, rec, api.ToolCaller{ClaudeID: r.URL.Query().Get("claudeId"), PID: pid})
	routines := s.sandboxRoutines(ctx, rec)
	if len(routines) == 0 {
		writeJSON(w, http.StatusOK, toolText("No routines or scheduled messages target this sandbox."))
		return
	}
	var b strings.Builder
	for _, rt := range routines {
		view := s.routineView(ctx, rt, nil)
		mark := ""
		if sess.ID != "" && rt.SessionID == sess.ID {
			mark = " [this session]"
		}
		next := ""
		if view.NextFireAt != nil {
			next = ", next " + schedule.Echo(*view.NextFireAt, routineLocation(rt.Timezone))
		}
		fmt.Fprintf(&b, "- %s %s (%s, made by %s): %s %s%s%s\n  %s\n", rt.ID, rt.Name, rt.Status, rt.CreatedBy, view.Describe, view.Target, next, mark, clip(displayText(rt.Prompt), 200))
	}
	writeJSON(w, http.StatusOK, toolText(b.String()))
}

func (s *Server) handleMetaCancelRoutine(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rec := metaSandbox(r)
	routine, err := s.store.Routine(ctx, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		routine, err = s.store.RoutineByName(ctx, rec.UserID, r.PathValue("id"))
	}
	if err != nil || routine.UserID != rec.UserID {
		writeError(w, http.StatusNotFound, "no such routine")
		return
	}
	inSandbox := false
	for _, rt := range s.sandboxRoutines(ctx, rec) {
		inSandbox = inSandbox || rt.ID == routine.ID
	}
	if !inSandbox || routine.CreatedBy != "claude" {
		writeError(w, http.StatusForbidden, "Claude can only cancel routines it created in this sandbox. Ask the user to change this one in ent's Routines page.")
		return
	}
	s.deleteRoutine(ctx, routine)
	writeJSON(w, http.StatusOK, toolText("Cancelled routine "+routine.ID+" ("+routine.Name+")."))
}

func (s *Server) handleMetaReportRun(w http.ResponseWriter, r *http.Request) {
	var req api.RunReport
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	rec := metaSandbox(r)
	sess, err := s.callerSession(ctx, rec, api.ToolCaller{ClaudeID: req.ClaudeID, PID: req.PID})
	if err != nil {
		writeFailure(w, err)
		return
	}
	outcome := "pass"
	if req.Outcome == "fail" {
		outcome = "fail"
	}
	summary := clip(strings.TrimSpace(req.Summary), runSummaryLimit)
	runs := s.openRunsOf(ctx, sess.ID)
	if len(runs) == 0 {
		if revised, ok := s.reviseConsultRun(ctx, sess, outcome, summary); ok {
			writeJSON(w, http.StatusOK, toolText("Recorded "+outcome+" for run "+revised.ID+" of routine "+revised.RoutineName+", replacing the verdict from before the user answered."))
			return
		}
		writeJSON(w, http.StatusOK, toolText("This turn isn't part of a routine run, so there is nothing to report."))
		return
	}
	run := runs[len(runs)-1]
	if sess.TurnMessageID != "" {
		for _, candidate := range runs {
			if candidate.MessageID == sess.TurnMessageID {
				run = candidate
			}
		}
	}
	s.store.SetRunVerdict(ctx, run.ID, outcome, summary)
	s.publishRun(ctx, run.ID)
	writeJSON(w, http.StatusOK, toolText("Recorded "+outcome+" for run "+run.ID+" of routine "+run.RoutineName+"."))
}

func (s *Server) handleRoutineWebhookOpened(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, err := s.store.TriggerBySecret(ctx, hashToken(r.PathValue("token")))
	if err != nil || t.Kind != api.TriggerWebhook {
		writeError(w, http.StatusNotFound, "unknown webhook")
		return
	}
	rec, err := s.store.Routine(ctx, t.RoutineID)
	if err != nil {
		writeError(w, http.StatusNotFound, "unknown webhook")
		return
	}
	w.Header().Set("Allow", http.MethodPost)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusMethodNotAllowed)
	fmt.Fprintf(w, "This link runs the routine %q each time something sends a POST request to it. Opening it in a browser does not run it.\n\nTry it with:\n  curl -X POST '%s%s'\n", routineLabel(rec), s.cfg.BaseURL, r.URL.Path)
}

func (s *Server) handleRetiredHook(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusGone, "ent triggers were replaced by routines. Create a routine with a webhook trigger at "+s.cfg.BaseURL+"/routines and use its new URL.")
}

func (s *Server) handleRoutineWebhook(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, err := s.store.TriggerBySecret(ctx, hashToken(r.PathValue("token")))
	if err != nil || t.Kind != api.TriggerWebhook {
		writeError(w, http.StatusNotFound, "unknown webhook")
		return
	}
	if ok, wait := s.gates.webhooks.allow(t.ID, time.Now()); !ok {
		tooManyRequests(w, wait)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, webhookBodyLimit+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(body) > webhookBodyLimit {
		writeError(w, http.StatusRequestEntityTooLarge, "the payload is larger than 1 MB")
		return
	}
	if t.Signing != "" && !validWebhookSignature(t.Signing, body, r.Header.Get(signatureHeader)) {
		writeError(w, http.StatusUnauthorized, "this webhook needs an "+signatureHeader+" header: sha256= and the HMAC-SHA256 of the body with the routine's webhook secret")
		return
	}
	rec, err := s.store.Routine(ctx, t.RoutineID)
	if err != nil {
		writeError(w, http.StatusNotFound, "unknown webhook")
		return
	}
	if err := s.refuseSuspended(ctx, rec.UserID); err != nil {
		writeFailure(w, err)
		return
	}
	sum := sha256.Sum256(body)
	bodyHash := hex.EncodeToString(sum[:])
	now := time.Now().UTC()
	dedup := "hook:" + newRunID()
	if key := strings.TrimSpace(r.Header.Get("Idempotency-Key")); key != "" {
		if len(key) > 200 {
			writeError(w, http.StatusBadRequest, "Idempotency-Key is longer than 200 characters")
			return
		}
		dedup = "idem:" + key
	} else if delivery := strings.TrimSpace(r.Header.Get("X-GitHub-Delivery")); delivery != "" {
		dedup = "idem:" + clip(delivery, 200)
	}
	run, created, err := s.admitTriggerEvent(ctx, rec, t, dedup, body, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !created && run.BodyHash != bodyHash {
		writeError(w, http.StatusUnprocessableEntity, "this Idempotency-Key was already used with a different body")
		return
	}
	status := http.StatusAccepted
	if !created {
		status = http.StatusOK
	}
	writeJSON(w, status, api.HookWebhookResponse{Runs: []api.Run{s.runView(ctx, run)}})
}
