package server

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const guestNeedsTerminal = "a session on a guest's own Claude account runs in the terminal engine: leave the engine unset, or run it on the owner's account"

type guestClaude struct {
	userID string
	token  string
}

func stageClaudeAccount(sid, token string) string {
	if token == "" {
		return fmt.Sprintf(`rm -f "$state/%s.claude"`, sid)
	}
	return fmt.Sprintf(`(umask 077 && printf %%s '%s' | base64 -d > "$state/%s.claude") || exit 1`, base64.StdEncoding.EncodeToString([]byte(token)), sid)
}

func loadClaudeAccount(sid string) string {
	return fmt.Sprintf(`if [ -s "$state/%[1]s.claude" ]; then
  CLAUDE_CODE_OAUTH_TOKEN=$(cat "$state/%[1]s.claude")
  export CLAUDE_CODE_OAUTH_TOKEN
  unset ANTHROPIC_API_KEY
fi
rm -f "$state/%[1]s.claude"`, sid)
}

func (s *Server) chooseSessionClaude(ctx context.Context, rec store.SandboxRecord, choice string) (guestClaude, error) {
	if choice != "" && choice != api.ClaudeMine && choice != api.ClaudeOwner {
		return guestClaude{}, failWith(http.StatusBadRequest, "claude must be mine or owner")
	}
	p := principalFrom(ctx)
	if choice == api.ClaudeOwner || p.user.ID == "" || p.user.ID == rec.UserID || memberRight(ctx) < rightUse {
		return guestClaude{}, nil
	}
	active, ok := s.activeClaude(ctx, p.user.ID)
	if !ok || active.Token == "" {
		if choice == api.ClaudeMine {
			return guestClaude{}, failWith(http.StatusConflict, "you have no Claude account connected: add one in Settings → Claude Code, or run this session on the owner's account")
		}
		return guestClaude{}, nil
	}
	return guestClaude{userID: p.user.ID, token: active.Token}, nil
}

func (s *Server) guestStillUses(ctx context.Context, sandboxID, userID string) bool {
	rec, err := s.store.Sandbox(ctx, sandboxID)
	if err != nil || rec.UserID == userID {
		return false
	}
	role, err := s.store.SandboxMemberRole(ctx, sandboxID, userID)
	if err != nil || rightOf(api.SandboxRole(role)) < rightUse {
		return false
	}
	u, err := s.store.User(ctx, userID)
	return err == nil && !u.Suspended()
}

func (s *Server) resumeClaudeToken(ctx context.Context, sandboxID, claudeID string) string {
	sess, err := s.store.SessionByClaude(ctx, sandboxID, claudeID)
	if err != nil || sess.ClaudeUserID == "" {
		return ""
	}
	if s.guestStillUses(ctx, sandboxID, sess.ClaudeUserID) {
		if active, ok := s.activeClaude(ctx, sess.ClaudeUserID); ok && active.Token != "" {
			return active.Token
		}
	}
	s.store.SetSessionClaudeUser(ctx, sess.ID, "")
	return ""
}

func (s *Server) stopGuestClaudeSessions(sandboxID, userID string) {
	ctx, cancel := context.WithTimeout(context.Background(), sessionStartTimeout)
	defer cancel()
	sessions, err := s.store.SessionsOnClaudeOf(ctx, sandboxID, userID)
	if err != nil || len(sessions) == 0 {
		return
	}
	for _, sess := range sessions {
		s.store.SetSessionClaudeUser(ctx, sess.ID, "")
		if _, err := s.runInSandbox(ctx, sandboxID, stopSessionScript(sess.ClaudeID), io.Discard); err != nil {
			s.log.Warn("guest Claude: stop session", "sandbox", sandboxID, "session", sess.ClaudeID, "err", err)
		}
	}
	s.sessionsChanged(sandboxID)
}

func (s *Server) loginOf(ctx context.Context, userID string, logins map[string]string) string {
	if login, ok := logins[userID]; ok {
		return login
	}
	login := "someone"
	if u, err := s.store.User(ctx, userID); err == nil {
		login = cmpOr(u.Login, u.Name, login)
	}
	logins[userID] = login
	return login
}

func (s *Server) guestRun(ctx context.Context, rec store.SessionRecord, logins map[string]string) (api.GuestRun, bool) {
	startedByGuest := rec.StartedBy != "" && rec.StartedBy != rec.UserID
	claudeUser := rec.ClaudeUserID
	if claudeUser == "" && startedByGuest {
		claudeUser = rec.UserID
	}
	if claudeUser == "" {
		return api.GuestRun{}, false
	}
	viewer := principalFrom(ctx).user.ID
	claude := s.loginOf(ctx, claudeUser, logins) + "'s Claude"
	if claudeUser == viewer {
		claude = "your Claude"
	}
	title := "Runs on " + claude + " account"
	if !startedByGuest || rec.StartedBy == viewer || rec.StartedBy == claudeUser {
		if startedByGuest && rec.StartedBy != viewer {
			title = "Started by " + s.loginOf(ctx, rec.StartedBy, logins) + " · " + title
		}
		return api.GuestRun{Label: capitalized(claude), Title: title}, true
	}
	starter := s.loginOf(ctx, rec.StartedBy, logins)
	return api.GuestRun{Label: starter + " · " + claude, Title: "Started by " + starter + " · " + title}, true
}

func capitalized(text string) string {
	if strings.HasPrefix(text, "your ") {
		return "Your " + strings.TrimPrefix(text, "your ")
	}
	return text
}

func (s *Server) annotateGuestRuns(ctx context.Context, sessions []api.ClaudeSession, records map[string]store.SessionRecord) {
	logins := map[string]string{}
	for i := range sessions {
		rec, ok := records[sessions[i].SandboxID+"/"+sessions[i].ID]
		if !ok {
			continue
		}
		if run, ok := s.guestRun(ctx, rec, logins); ok {
			sessions[i].Guest = &run
		}
	}
}

func (s *Server) guestSessionsElsewhere(ctx context.Context, scope sandboxScope) ([]api.ClaudeSession, error) {
	p := principalFrom(ctx)
	if scope == scopeOthers || p.admin() {
		return nil, nil
	}
	shared, rights, err := s.sharedSandboxes(ctx, p)
	if err != nil {
		return nil, err
	}
	var out []api.ClaudeSession
	for _, rec := range shared {
		if rights[rec.ID] < rightUse || rec.State != api.SandboxRunning {
			continue
		}
		mine := map[string]bool{}
		records, err := s.store.SandboxSessions(ctx, rec.ID)
		if err != nil {
			return nil, err
		}
		for _, r := range records {
			if r.StartedBy == p.user.ID || r.ClaudeUserID == p.user.ID {
				mine[r.ClaudeID] = true
			}
		}
		if len(mine) == 0 {
			continue
		}
		sessions, err := s.cachedSandboxSessions(ctx, rec.Sandbox)
		if err != nil {
			s.log.Debug("list guest sessions", "sandbox", rec.Name, "err", err)
			continue
		}
		for _, session := range sessions {
			if mine[session.ID] {
				out = append(out, session)
			}
		}
	}
	return out, nil
}
