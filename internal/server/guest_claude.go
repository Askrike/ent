package server

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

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

func (s *Server) claudeOwnerLogins(ctx context.Context, sessions []api.ClaudeSession, records map[string]store.SessionRecord) {
	logins := map[string]string{}
	for i := range sessions {
		rec, ok := records[sessions[i].ID]
		if !ok || rec.ClaudeUserID == "" {
			continue
		}
		login, seen := logins[rec.ClaudeUserID]
		if !seen {
			if u, err := s.store.User(ctx, rec.ClaudeUserID); err == nil {
				login = cmpOr(u.Login, u.Name)
			}
			logins[rec.ClaudeUserID] = login
		}
		sessions[i].ClaudeOf = login
	}
}
