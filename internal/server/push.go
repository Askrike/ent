package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const (
	pushWatchInterval = 10 * time.Second
	pushBodyLimit     = 180
)

var pushHTTP = &http.Client{Timeout: 15 * time.Second}

const liveSessionsScript = `for p in "$HOME"/.claude/sessions/*.json; do
  [ -f "$p" ] || continue
  pid=$(basename "$p" .json)
  [ -d "/proc/$pid" ] || continue
  line=$(ent-agent session status "$p" 2>/dev/null) || line=$(tr -d '\n' < "$p")
  printf '%s' "$line"
  target=$(grep -o '"tmux":"[^"]*"' -- "$p" | cut -d'"' -f4)
  if [ -n "$target" ] && tmux list-clients -t "${target%%:*}" 2>/dev/null | grep -q .; then printf ' attached'; fi
  echo
done
` + startupQuestionsScript + `
true`

type pushWatch struct {
	mu     sync.Mutex
	vapid  sync.Mutex
	status map[string]string
}

type pushMessage struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url"`
	Tag   string `json:"tag"`
}

type liveStatus struct {
	liveSession
	attached bool
	startup  bool
}

func parseLiveStatuses(out string) []liveStatus {
	var found []liveStatus
	for _, line := range strings.Split(out, "\n") {
		line, attached := strings.CutSuffix(strings.TrimSpace(line), " attached")
		var ls liveSession
		if json.Unmarshal([]byte(line), &ls) == nil && sessionIDPattern.MatchString(ls.SessionID) {
			found = append(found, liveStatus{liveSession: ls, attached: attached})
			continue
		}
		var question api.ClaudeSession
		if json.Unmarshal([]byte(line), &question) == nil && sessionIDPattern.MatchString(question.ID) && startupPane(question) != "" {
			found = append(found, liveStatus{liveSession: liveSession{SessionID: question.ID, Cwd: question.Cwd, Status: "waiting", WaitingFor: question.WaitingFor, Tmux: question.Tmux}, startup: true})
		}
	}
	return found
}

type liveReads struct {
	mu   sync.Mutex
	byID map[string]liveRead
}

type liveRead struct {
	at       time.Time
	statuses []liveStatus
}

const liveReadTTL = 5 * time.Second

func (s *Server) liveStatuses(ctx context.Context, sandboxID string) ([]liveStatus, error) {
	s.live.mu.Lock()
	cached, ok := s.live.byID[sandboxID]
	s.live.mu.Unlock()
	if ok && time.Since(cached.at) < liveReadTTL {
		return cached.statuses, nil
	}
	out, err := s.sandboxOutput(ctx, sandboxID, liveSessionsScript, 1<<20)
	if err != nil {
		return nil, err
	}
	found := parseLiveStatuses(out)
	s.live.mu.Lock()
	if s.live.byID == nil {
		s.live.byID = map[string]liveRead{}
	}
	for id, read := range s.live.byID {
		if time.Since(read.at) >= liveReadTTL {
			delete(s.live.byID, id)
		}
	}
	s.live.byID[sandboxID] = liveRead{at: time.Now(), statuses: found}
	s.live.mu.Unlock()
	return found, nil
}

func pushTransition(before, now string) (string, bool) {
	if before != "busy" {
		return "", false
	}
	switch now {
	case "waiting":
		return "needs you", true
	case "idle":
		return "finished", true
	}
	return "", false
}

func (s *Server) handlePushKey(w http.ResponseWriter, r *http.Request) {
	keys, err := s.vapid(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"publicKey": keys.Public})
}

func (s *Server) handleSavePushSubscription(w http.ResponseWriter, r *http.Request) {
	var req api.PushSubscription
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !knownPushService(req.Endpoint) {
		writeError(w, http.StatusBadRequest, "endpoint must be an https URL of a browser push service")
		return
	}
	if _, err := encryptPush(pushTarget{Endpoint: req.Endpoint, P256dh: req.Keys.P256dh, Auth: req.Keys.Auth}, []byte("{}")); err != nil {
		writeError(w, http.StatusBadRequest, "invalid subscription keys: "+err.Error())
		return
	}
	sub := store.PushSubscription{Endpoint: req.Endpoint, UserID: principalFrom(r.Context()).user.ID, P256dh: req.Keys.P256dh, Auth: req.Keys.Auth}
	if err := s.store.SavePushSubscription(r.Context(), sub); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func knownPushService(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Port() != "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, suffix := range []string{"fcm.googleapis.com", "android.googleapis.com", "push.services.mozilla.com", "push.apple.com", "notify.windows.com"} {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return true
		}
	}
	return false
}

func (s *Server) handleDeletePushSubscription(w http.ResponseWriter, r *http.Request) {
	var req api.PushSubscription
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.DeletePushSubscription(r.Context(), req.Endpoint, principalFrom(r.Context()).user.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTestPush(w http.ResponseWriter, r *http.Request) {
	var req api.PushSubscription
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	userID := principalFrom(r.Context()).user.ID
	subs, err := s.store.PushSubscriptions(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, sub := range subs {
		if sub.UserID != userID || sub.Endpoint != req.Endpoint {
			continue
		}
		msg := pushMessage{Title: "ent notifications are on", Body: "You will hear from Claude here when a session needs you or finishes.", URL: "/sessions", Tag: "ent-test"}
		if err := s.deliver(r.Context(), sub, msg); err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeError(w, http.StatusNotFound, "this device is not subscribed")
}

func (s *Server) deliver(ctx context.Context, sub store.PushSubscription, msg pushMessage) error {
	payload, _ := json.Marshal(msg)
	err := s.sendPush(ctx, pushTarget{Endpoint: sub.Endpoint, P256dh: sub.P256dh, Auth: sub.Auth}, payload)
	if errors.Is(err, errSubscriptionGone) {
		s.store.DeletePushSubscription(ctx, sub.Endpoint, "")
	}
	return err
}

func (s *Server) watchSessionsLoop(ctx context.Context) {
	t := time.NewTicker(pushWatchInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.notifySessionChanges(ctx)
		}
	}
}

func (s *Server) notifySessionChanges(ctx context.Context) {
	subs, err := s.store.PushSubscriptions(ctx)
	if err != nil || len(subs) == 0 {
		s.push.mu.Lock()
		s.push.status = nil
		s.push.mu.Unlock()
		return
	}
	byUser := map[string][]store.PushSubscription{}
	for _, sub := range subs {
		byUser[sub.UserID] = append(byUser[sub.UserID], sub)
	}
	recs, err := s.store.ListSandboxes(ctx, "")
	if err != nil {
		return
	}
	s.push.mu.Lock()
	watching := s.push.status != nil
	s.push.mu.Unlock()
	var mu sync.Mutex
	var wg sync.WaitGroup
	statuses := map[string]string{}
	for _, rec := range recs {
		if rec.State != api.SandboxRunning || byUser[rec.UserID] == nil {
			continue
		}
		wg.Add(1)
		go func(sb api.Sandbox, subs []store.PushSubscription) {
			defer wg.Done()
			sctx, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			found, err := s.liveStatuses(sctx, sb.ID)
			if err != nil {
				return
			}
			for _, live := range found {
				key := sb.ID + "/" + live.SessionID
				s.push.mu.Lock()
				before, known := s.push.status[key]
				s.push.mu.Unlock()
				if live.startup && !known && watching {
					before, known = "busy", true
				}
				status := live.Status
				if what, ok := pushTransition(before, status); ok && known && !live.attached {
					dialog := s.openDialog(sctx, sb, live.liveSession, what)
					if dialog.ClosesIn > 0 {
						status = before
					} else if what != "finished" || !s.runPushCovers(sctx, sb.ID, live.SessionID) {
						s.notifySession(ctx, sb, live.liveSession, what, dialog, subs)
					}
				}
				mu.Lock()
				statuses[key] = status
				mu.Unlock()
			}
		}(rec.Sandbox, byUser[rec.UserID])
	}
	wg.Wait()
	s.push.mu.Lock()
	s.push.status = statuses
	s.push.mu.Unlock()
}

func (s *Server) runPushCovers(ctx context.Context, sandboxID, claudeID string) bool {
	sess, err := s.store.SessionByClaude(ctx, sandboxID, claudeID)
	if err != nil || sess.TurnKind != string(api.KindRoutine) || sess.TurnMessageID == "" {
		return false
	}
	m, err := s.store.Message(ctx, sess.TurnMessageID)
	if err != nil || m.RunID == "" {
		return false
	}
	run, err := s.store.Run(ctx, m.RunID)
	return err == nil && (run.Status == api.RunFailed || run.Status == api.RunExpired)
}

func (s *Server) sessionSummary(ctx context.Context, sb api.Sandbox, sessionID string) (api.ClaudeSession, bool) {
	script := `cd "$HOME/.claude/projects" 2>/dev/null || exit 0
for f in */` + sessionID + `.jsonl; do
  [ -f "$f" ] || continue
` + sessionFileRecord + `done
true`
	out, err := s.sandboxOutput(ctx, sb.ID, script, 4<<20)
	if err != nil {
		return api.ClaudeSession{}, false
	}
	for _, session := range parseSessionListing(out, sb) {
		if session.ID == sessionID {
			return session, true
		}
	}
	return api.ClaudeSession{}, false
}

func (s *Server) notifySession(ctx context.Context, sb api.Sandbox, live liveSession, what string, dialog api.SessionPrompt, subs []store.PushSubscription) {
	title := "Claude in " + sb.Name
	body := ""
	if summary, ok := s.sessionSummary(ctx, sb, live.SessionID); ok {
		if summary.Title != "" {
			title = summary.Title
		}
		if what == "finished" {
			body = preview(summary.LastMessage)
		}
	}
	if what == "needs you" {
		body = cmp.Or(promptSummary(dialog), live.WaitingFor)
	}
	msg := pushMessage{
		Title: title,
		Body:  pushBody(what, sb.Name, body),
		URL:   fmt.Sprintf("/sandboxes/%s/sessions/%s", sb.Name, live.SessionID),
		Tag:   sb.ID + "/" + live.SessionID,
	}
	for _, sub := range subs {
		if err := s.deliver(ctx, sub, msg); err != nil {
			s.log.Warn("push notification failed", "sandbox", sb.Name, "session", live.SessionID, "err", err)
			continue
		}
		s.log.Info("push notification sent", "sandbox", sb.Name, "session", live.SessionID, "what", what)
	}
}

func (s *Server) openDialog(ctx context.Context, sb api.Sandbox, live liveSession, what string) api.SessionPrompt {
	pane := tmuxPane(live.Tmux)
	if what != "needs you" || pane == "" {
		return api.SessionPrompt{}
	}
	screen, err := s.paneScreen(ctx, sb.ID, pane)
	if err != nil {
		return api.SessionPrompt{}
	}
	return parsePrompt(screen)
}

func promptSummary(p api.SessionPrompt) string {
	title := p.Title
	if strings.HasPrefix(title, "Ask · ") && strings.TrimSpace(p.Question) != "" {
		title = ""
	}
	for _, text := range []string{title, p.Question} {
		if text = strings.TrimSpace(text); text != "" {
			return text
		}
	}
	return strings.Join(p.Body, " ")
}

func pushBody(what, sandbox, detail string) string {
	lead := "Claude " + what + " · " + sandbox
	detail = strings.Join(strings.Fields(detail), " ")
	if detail == "" {
		return lead
	}
	if r := []rune(detail); len(r) > pushBodyLimit {
		detail = string(r[:pushBodyLimit-1]) + "…"
	}
	return lead + "\n" + detail
}
