package server

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const archivedSessionsDir = ".local/state/ent/archived-sessions"

func stopSessionScript(sid string) string {
	return acpStopScript(sid, false) + fmt.Sprintf(`for p in "$HOME"/.claude/sessions/*.json; do
  [ -f "$p" ] || continue
  pid=$(basename "$p" .json)
  [ -d "/proc/$pid" ] || continue
  grep -q '"sessionId":"%[1]s"' -- "$p" || continue
  kill -TERM "$pid" 2>/dev/null
  for attempt in $(seq 1 50); do
    [ -d "/proc/$pid" ] || break
    sleep 0.1
  done
  kill -KILL "$pid" 2>/dev/null
done
starting="$HOME/.cache/ent/sessions/%[1]s.starting"
if grep -q '"waiting":true' -- "$starting" 2>/dev/null; then
  pane=$(grep -o '"tmux":"%%[0-9]*"' -- "$starting" | cut -d'"' -f4)
  if [ -n "$pane" ] && [ "$(tmux display-message -p -t "$pane" '#{session_name}' 2>/dev/null)" = "ent-%[2]s" ]; then
    tmux kill-session -t "=ent-%[2]s" 2>/dev/null
    rm -f -- "$starting"
  fi
fi
true
`, sid, sid[:min(len(sid), 8)])
}

func archiveSessionScript(sid string) string {
	return stopSessionScript(sid) + fmt.Sprintf(`mkdir -p "$HOME/%[2]s" && touch "$HOME/%[2]s/%[1]s"`, sid, archivedSessionsDir)
}

func restoreSessionScript(sid string) string {
	return fmt.Sprintf(`rm -f "$HOME/%[2]s/%[1]s"`, sid, archivedSessionsDir)
}

func deleteSessionScript(sid string) string {
	return stopSessionScript(sid) + fmt.Sprintf(`starting="$HOME/.cache/ent/sessions/%[1]s.starting"
was_starting=
[ -e "$starting" ] && was_starting=1
rm -f -- "$starting"
found=$(ls -- "$HOME"/.claude/projects/*/%[1]s.jsonl 2>/dev/null)
[ -n "$found" ] || [ -n "$was_starting" ] || exit %[3]d
for f in $found; do
  rm -f -- "$f"
  rm -rf -- "${f%%.jsonl}"
done
rm -rf -- "$HOME/.claude/session-env/%[1]s" "$HOME/.claude/file-history/%[1]s" "$HOME/%[2]s/%[1]s"
rm -f -- "$HOME"/.claude/todos/%[1]s-*.json
true`, sid, archivedSessionsDir, exitSessionMissing)
}

func (s *Server) runSessionScript(w http.ResponseWriter, r *http.Request, script func(string) string, done func(sandboxID, sid string)) {
	rec, sid, ok := s.sessionTarget(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), sessionStartTimeout)
	defer cancel()
	code, err := s.runInSandbox(ctx, rec.ID, script(sid), io.Discard)
	switch {
	case code == exitSessionMissing:
		writeError(w, http.StatusNotFound, "session transcript not found")
	case err != nil:
		writeError(w, http.StatusBadGateway, err.Error())
	default:
		if done != nil {
			done(rec.ID, sid)
		}
		s.sessionsChanged(rec.ID)
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) handleArchiveSession(w http.ResponseWriter, r *http.Request) {
	s.runSessionScript(w, r, archiveSessionScript, func(sandboxID, sid string) {
		s.cancelWaitingMessages(r.Context(), sandboxID, sid, "the session was archived")
	})
}

func (s *Server) cancelWaitingMessages(ctx context.Context, sandboxID, claudeID, reason string) {
	sess, err := s.store.SessionByClaude(ctx, sandboxID, claudeID)
	if err != nil {
		return
	}
	messages, err := s.store.SessionMessages(ctx, sess.ID, 0)
	if err != nil {
		s.log.Warn("list messages to cancel", "err", err)
		return
	}
	for _, m := range messages {
		if m.Status != api.MessagePending {
			continue
		}
		if _, err := s.cancelMessage(ctx, m, reason); err != nil {
			s.log.Warn("cancel message", "id", m.ID, "err", err)
		}
	}
}

func (s *Server) handleRestoreSession(w http.ResponseWriter, r *http.Request) {
	s.runSessionScript(w, r, restoreSessionScript, nil)
}

func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	s.runSessionScript(w, r, deleteSessionScript, func(sandboxID, sid string) {
		if err := s.store.DeleteSessionReads(r.Context(), sandboxID, sid); err != nil {
			s.log.Warn("delete session reads", "err", err)
		}
		if err := s.store.DeleteSessionParent(r.Context(), store.SessionKey{SandboxID: sandboxID, SessionID: sid}); err != nil {
			s.log.Warn("delete session parent", "err", err)
		}
		if err := s.store.DeleteSessionShare(r.Context(), store.SessionKey{SandboxID: sandboxID, SessionID: sid}); err != nil {
			s.log.Warn("delete session share", "err", err)
		}
		s.publishSessionDeleted(sandboxID, sid)
	})
}
