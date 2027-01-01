package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Askrike/ent/internal/api"
)

type SessionRecord struct {
	ID            string
	ClaudeID      string
	UserID        string
	SandboxID     string
	Title         string
	Cwd           string
	Origin        string
	OriginID      string
	OriginName    string
	SubagentModel string
	ClaudeUserID  string
	StartedBy     string
	PID           int
	TurnPromptID  string
	TurnKind      string
	TurnMessageID string
	TurnText      string
	Idle          bool
	Paused        bool
	LastTurnAt    *time.Time
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

const sessionCols = `id, claude_id, user_id, sandbox_id, title, cwd, origin, origin_id, origin_name, subagent_model, claude_user_id, started_by, pid, turn_prompt_id, turn_kind, turn_message_id, turn_text, idle, paused, last_turn_at, created_at, updated_at`

func scanSession(row interface{ Scan(...any) error }) (SessionRecord, error) {
	var r SessionRecord
	var idle, paused int
	var last sql.NullInt64
	var created, updated int64
	err := row.Scan(&r.ID, &r.ClaudeID, &r.UserID, &r.SandboxID, &r.Title, &r.Cwd, &r.Origin, &r.OriginID, &r.OriginName, &r.SubagentModel, &r.ClaudeUserID, &r.StartedBy, &r.PID, &r.TurnPromptID, &r.TurnKind, &r.TurnMessageID, &r.TurnText, &idle, &paused, &last, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	r.Idle = idle == 1
	r.Paused = paused == 1
	r.LastTurnAt = fromUnix(last)
	r.CreatedAt = time.Unix(created, 0).UTC()
	r.UpdatedAt = time.Unix(updated, 0).UTC()
	return r, err
}

func (s *Store) Session(ctx context.Context, id string) (SessionRecord, error) {
	return scanSession(s.db.QueryRowContext(ctx, `SELECT `+sessionCols+` FROM claude_sessions WHERE id = ?`, id))
}

func (s *Store) SessionByClaude(ctx context.Context, sandboxID, claudeID string) (SessionRecord, error) {
	r, err := scanSession(s.db.QueryRowContext(ctx, `SELECT `+sessionCols+` FROM claude_sessions WHERE sandbox_id = ? AND claude_id = ?`, sandboxID, claudeID))
	if !errors.Is(err, ErrNotFound) {
		return r, err
	}
	return scanSession(s.db.QueryRowContext(ctx, `SELECT `+sessionCols+` FROM claude_sessions WHERE id = (SELECT session_id FROM claude_session_ids WHERE sandbox_id = ? AND claude_id = ?)`, sandboxID, claudeID))
}

func (s *Store) SandboxSessions(ctx context.Context, sandboxID string) ([]SessionRecord, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+sessionCols+` FROM claude_sessions WHERE sandbox_id = ?`, sandboxID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SessionRecord
	for rows.Next() {
		r, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) EnsureSession(ctx context.Context, r SessionRecord) (SessionRecord, error) {
	if existing, err := s.SessionByClaude(ctx, r.SandboxID, r.ClaudeID); err == nil {
		return existing, nil
	}
	now := time.Now().UTC()
	if r.Origin == "" {
		r.Origin = "terminal"
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return r, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO claude_sessions (id, claude_id, user_id, sandbox_id, title, cwd, origin, origin_id, origin_name, subagent_model, claude_user_id, started_by, pid, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(sandbox_id, claude_id) DO NOTHING`,
		r.ID, r.ClaudeID, r.UserID, r.SandboxID, r.Title, r.Cwd, r.Origin, r.OriginID, r.OriginName, r.SubagentModel, r.ClaudeUserID, r.StartedBy, r.PID, now.Unix(), now.Unix())
	if err != nil {
		return r, err
	}
	if n, _ := res.RowsAffected(); n == 1 {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO claude_session_ids (session_id, sandbox_id, claude_id, started_at) VALUES (?, ?, ?, ?)`, r.ID, r.SandboxID, r.ClaudeID, now.Unix()); err != nil {
			return r, err
		}
	}
	if err := tx.Commit(); err != nil {
		return r, err
	}
	return s.SessionByClaude(ctx, r.SandboxID, r.ClaudeID)
}

func (s *Store) SetSessionClaudeUser(ctx context.Context, id, userID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE claude_sessions SET claude_user_id = ? WHERE id = ?`, userID, id)
	return err
}

func (s *Store) SessionsOnClaudeOf(ctx context.Context, sandboxID, userID string) ([]SessionRecord, error) {
	all, err := s.SandboxSessions(ctx, sandboxID)
	if err != nil {
		return nil, err
	}
	var out []SessionRecord
	for _, r := range all {
		if r.ClaudeUserID == userID {
			out = append(out, r)
		}
	}
	return out, nil
}

func (s *Store) RekeySession(ctx context.Context, id, newClaudeID, reason string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var sandboxID, old string
	if err := tx.QueryRowContext(ctx, `SELECT sandbox_id, claude_id FROM claude_sessions WHERE id = ?`, id).Scan(&sandboxID, &old); err != nil {
		return err
	}
	if old == newClaudeID {
		return nil
	}
	now := time.Now().Unix()
	if _, err := tx.ExecContext(ctx, `DELETE FROM claude_sessions WHERE sandbox_id = ? AND claude_id = ? AND id <> ?`, sandboxID, newClaudeID, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE claude_session_ids SET ended_at = ? WHERE session_id = ? AND claude_id = ?`, now, id, old); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO claude_session_ids (session_id, sandbox_id, claude_id, started_at, reason) VALUES (?, ?, ?, ?, ?) ON CONFLICT (sandbox_id, claude_id) DO UPDATE SET session_id = excluded.session_id, started_at = excluded.started_at, ended_at = NULL, reason = excluded.reason`, id, sandboxID, newClaudeID, now, reason); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE claude_sessions SET claude_id = ?, updated_at = ? WHERE id = ?`, newClaudeID, now, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) SessionByPID(ctx context.Context, sandboxID string, pid int) (SessionRecord, error) {
	return scanSession(s.db.QueryRowContext(ctx, `SELECT `+sessionCols+` FROM claude_sessions WHERE sandbox_id = ? AND pid = ? ORDER BY updated_at DESC LIMIT 1`, sandboxID, pid))
}

func (s *Store) SetSessionPID(ctx context.Context, id string, pid int) error {
	_, err := s.db.ExecContext(ctx, `UPDATE claude_sessions SET pid = ?, updated_at = ? WHERE id = ?`, pid, time.Now().Unix(), id)
	return err
}

const turnTextLimit = 2000

func (s *Store) SetSessionTurn(ctx context.Context, id, promptID, kind, messageID, text string) error {
	now := time.Now().Unix()
	if len(text) > turnTextLimit {
		text = text[:turnTextLimit]
	}
	_, err := s.db.ExecContext(ctx, `UPDATE claude_sessions SET turn_prompt_id = ?, turn_kind = ?, turn_message_id = ?, turn_text = ?, idle = 0, last_turn_at = ?, updated_at = ? WHERE id = ?`, promptID, kind, messageID, text, now, now, id)
	return err
}

func (s *Store) SetSessionIdle(ctx context.Context, id string, idle bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE claude_sessions SET idle = ?, updated_at = ? WHERE id = ?`, flag(idle), time.Now().Unix(), id)
	return err
}

func (s *Store) SetSessionPaused(ctx context.Context, id string, paused bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE claude_sessions SET paused = ? WHERE id = ?`, flag(paused), id)
	return err
}

func (s *Store) SetSessionTitles(ctx context.Context, sandboxID string, titles map[string]string) error {
	for claudeID, title := range titles {
		if _, err := s.db.ExecContext(ctx, `UPDATE claude_sessions SET title = ? WHERE sandbox_id = ? AND claude_id = ? AND title <> ?`, title, sandboxID, claudeID, title); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) SetSessionSubagentModel(ctx context.Context, id, model string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE claude_sessions SET subagent_model = ? WHERE id = ?`, model, id)
	return err
}

func (s *Store) SetSessionOrigin(ctx context.Context, id, origin, originID, originName string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE claude_sessions SET origin = ?, origin_id = ?, origin_name = ? WHERE id = ?`, origin, originID, originName, id)
	return err
}

func (s *Store) DeleteClaudeSession(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM claude_sessions WHERE id = ?`, id)
	return err
}

type MessageRecord struct {
	api.Message
	UserID        string
	InterruptTurn string
}

const messageCols = `m.id, m.session_id, cs.sandbox_id, m.claude_id, m.seq, m.priority, m.source, m.kind, m.author, m.text, m.mode, COALESCE(m.run_id, ''), COALESCE(r.routine_id, ''), COALESCE(NULLIF(rt.title, ''), rt.name, ''), COALESCE(m.idem_key, ''), m.status, m.route, m.state_detail, m.error, m.reply, m.prompt_id, m.expires_at, m.created_at, m.delivered_at, m.answered_at, cs.user_id, m.interrupt_turn`

const messageFrom = ` FROM messages m JOIN claude_sessions cs ON cs.id = m.session_id LEFT JOIN runs r ON r.id = m.run_id LEFT JOIN routines rt ON rt.id = r.routine_id`

func scanMessage(row interface{ Scan(...any) error }) (MessageRecord, error) {
	var m MessageRecord
	var kind, mode, status string
	var expires, delivered, answered sql.NullInt64
	var created int64
	err := row.Scan(&m.ID, &m.SessionKey, &m.SandboxID, &m.ClaudeID, &m.Seq, &m.Priority, &m.Source, &kind, &m.Author, &m.Text, &mode, &m.RunID, &m.RoutineID, &m.RoutineName, &m.IdemKey, &status, &m.Route, &m.StateDetail, &m.Error, &m.Reply, &m.PromptID, &expires, &created, &delivered, &answered, &m.UserID, &m.InterruptTurn)
	if errors.Is(err, sql.ErrNoRows) {
		return m, ErrNotFound
	}
	m.Kind, m.Mode, m.Status = api.MessageKind(kind), api.MessageMode(mode), api.MessageStatus(status)
	m.ExpiresAt, m.DeliveredAt, m.AnsweredAt = fromUnix(expires), fromUnix(delivered), fromUnix(answered)
	m.CreatedAt = time.Unix(created, 0).UTC()
	return m, err
}

func (s *Store) queryMessages(ctx context.Context, q queryer, where string, args ...any) ([]MessageRecord, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+messageCols+messageFrom+` `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MessageRecord
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) Message(ctx context.Context, id string) (MessageRecord, error) {
	return scanMessage(s.db.QueryRowContext(ctx, `SELECT `+messageCols+messageFrom+` WHERE m.id = ?`, id))
}

func (s *Store) SessionMessages(ctx context.Context, sessionID string, recent int) ([]MessageRecord, error) {
	open, err := s.queryMessages(ctx, s.db, `WHERE m.session_id = ? AND m.status IN ('pending','delivering') ORDER BY m.priority DESC, m.seq`, sessionID)
	if err != nil {
		return nil, err
	}
	done, err := s.queryMessages(ctx, s.db, `WHERE m.session_id = ? AND m.status NOT IN ('pending','delivering') ORDER BY m.seq DESC LIMIT ?`, sessionID, recent)
	return append(open, done...), err
}

func (s *Store) OpenMessageCount(ctx context.Context, sessionID string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE session_id = ? AND status IN ('pending','delivering')`, sessionID).Scan(&n)
	return n, err
}

func (s *Store) SandboxOpenMessages(ctx context.Context, sandboxID string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages m JOIN claude_sessions c ON c.id = m.session_id WHERE c.sandbox_id = ? AND m.status IN ('pending','delivering')`, sandboxID).Scan(&n)
	return n, err
}

func (s *Store) SessionsWithOpenMessages(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT session_id FROM messages WHERE status IN ('pending','delivering')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func insertMessage(ctx context.Context, tx queryer, m MessageRecord) (string, bool, error) {
	if m.IdemKey != "" {
		var existing string
		err := tx.QueryRowContext(ctx, `SELECT id FROM messages WHERE session_id = ? AND idem_key = ?`, m.SessionKey, m.IdemKey).Scan(&existing)
		if err == nil {
			return existing, false, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return "", false, err
		}
	}
	var seq int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) + 1 FROM messages WHERE session_id = ?`, m.SessionKey).Scan(&seq); err != nil {
		return "", false, err
	}
	status := m.Status
	if status == "" {
		status = api.MessagePending
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO messages (id, session_id, claude_id, seq, priority, source, kind, author, text, mode, run_id, idem_key, status, route, expires_at, created_at, delivered_at, interrupt_turn)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.SessionKey, m.ClaudeID, seq, m.Priority, m.Source, string(m.Kind), m.Author, m.Text, string(m.Mode), nullableString(m.RunID), nullableString(m.IdemKey), string(status), m.Route, nullableTime(m.ExpiresAt), m.CreatedAt.Unix(), nullableTime(m.DeliveredAt), m.InterruptTurn)
	return m.ID, err == nil, err
}

func (s *Store) InsertMessage(ctx context.Context, m MessageRecord) (string, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", false, err
	}
	defer tx.Rollback()
	id, created, err := insertMessage(ctx, tx, m)
	if err != nil {
		return "", false, err
	}
	return id, created, tx.Commit()
}

func (s *Store) MarkMessageDelivering(ctx context.Context, id string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE messages SET status = 'delivering' WHERE id = ? AND status IN ('pending','delivering')`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (s *Store) OpenMessages(ctx context.Context, sessionID string) ([]MessageRecord, error) {
	return s.queryMessages(ctx, s.db, `WHERE m.session_id = ? AND m.status IN ('pending','delivering') ORDER BY m.seq`, sessionID)
}

func (s *Store) HurryPersonMessages(ctx context.Context, sessionID, turn string) (int, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE messages SET mode = 'interrupt', priority = 1, interrupt_turn = ?, state_detail = '' WHERE session_id = ? AND status = 'pending' AND kind = 'person'`, turn, sessionID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func (s *Store) NoteMessageDetail(ctx context.Context, id, detail string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE messages SET state_detail = ? WHERE id = ? AND status IN ('pending','delivering')`, detail, id)
	return err
}

func (s *Store) MarkMessageDelivered(ctx context.Context, id, claudeID, route, promptID string, at time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE messages SET status = 'delivered', claude_id = ?, route = ?, prompt_id = ?, state_detail = '', delivered_at = ? WHERE id = ? AND status IN ('pending','delivering')`, claudeID, route, promptID, at.Unix(), id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (s *Store) SetMessagePrompt(ctx context.Context, id, promptID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE messages SET prompt_id = ? WHERE id = ? AND prompt_id = ''`, promptID, id)
	return err
}

func (s *Store) MarkMessageAnswered(ctx context.Context, id, reply string, at time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE messages SET status = 'answered', reply = ?, answered_at = ? WHERE id = ? AND status = 'delivered'`, reply, at.Unix(), id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (s *Store) FinishMessage(ctx context.Context, id string, status api.MessageStatus, errMsg string, from ...api.MessageStatus) (bool, error) {
	if len(from) == 0 {
		from = []api.MessageStatus{api.MessagePending}
	}
	query := `UPDATE messages SET status = ?, error = ?, state_detail = '' WHERE id = ? AND status IN (`
	args := []any{string(status), errMsg, id}
	for i, st := range from {
		if i > 0 {
			query += ","
		}
		query += "?"
		args = append(args, string(st))
	}
	res, err := s.db.ExecContext(ctx, query+`)`, args...)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (s *Store) MessageByPrompt(ctx context.Context, sessionID, promptID string) (MessageRecord, error) {
	return scanMessage(s.db.QueryRowContext(ctx, `SELECT `+messageCols+messageFrom+` WHERE m.session_id = ? AND m.prompt_id = ? LIMIT 1`, sessionID, promptID))
}

func (s *Store) MessagesByPrompt(ctx context.Context, sessionID, promptID string) ([]MessageRecord, error) {
	return s.queryMessages(ctx, s.db, `WHERE m.session_id = ? AND m.prompt_id = ? ORDER BY m.seq`, sessionID, promptID)
}

func (s *Store) MessageByText(ctx context.Context, sessionID, text string) (MessageRecord, error) {
	return scanMessage(s.db.QueryRowContext(ctx, `SELECT `+messageCols+messageFrom+` WHERE m.session_id = ? AND m.text = ? AND m.status IN ('delivering','delivered') AND m.prompt_id = '' ORDER BY m.seq LIMIT 1`, sessionID, text))
}

func (s *Store) DeliveredMessages(ctx context.Context, sessionID string) ([]MessageRecord, error) {
	return s.queryMessages(ctx, s.db, `WHERE m.session_id = ? AND m.status = 'delivered' ORDER BY m.seq`, sessionID)
}

func (s *Store) ExpiredMessages(ctx context.Context, now time.Time) ([]MessageRecord, error) {
	return s.queryMessages(ctx, s.db, `WHERE m.status = 'pending' AND m.expires_at IS NOT NULL AND m.expires_at <= ?`, now.Unix())
}
