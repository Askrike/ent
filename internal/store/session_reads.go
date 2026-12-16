package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type SessionKey struct {
	SandboxID string
	SessionID string
}

func (s *Store) SessionReads(ctx context.Context, userID string) (map[SessionKey]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT sandbox_id, session_id, read_at_ms FROM session_reads WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	reads := map[SessionKey]time.Time{}
	for rows.Next() {
		var key SessionKey
		var ms int64
		if err := rows.Scan(&key.SandboxID, &key.SessionID, &ms); err != nil {
			return nil, err
		}
		reads[key] = time.UnixMilli(ms).UTC()
	}
	return reads, rows.Err()
}

func (s *Store) SessionReadAt(ctx context.Context, userID string, key SessionKey) (time.Time, bool, error) {
	var ms int64
	err := s.db.QueryRowContext(ctx, `SELECT read_at_ms FROM session_reads WHERE user_id = ? AND sandbox_id = ? AND session_id = ?`, userID, key.SandboxID, key.SessionID).Scan(&ms)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return time.UnixMilli(ms).UTC(), true, nil
}

func (s *Store) MarkSessionRead(ctx context.Context, userID string, key SessionKey, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO session_reads (user_id, sandbox_id, session_id, read_at_ms) VALUES (?, ?, ?, ?)
ON CONFLICT(user_id, sandbox_id, session_id) DO UPDATE SET read_at_ms = CASE WHEN session_reads.read_at_ms > excluded.read_at_ms THEN session_reads.read_at_ms ELSE excluded.read_at_ms END`, userID, key.SandboxID, key.SessionID, at.UnixMilli())
	return err
}

func (s *Store) SessionOpens(ctx context.Context, userID string) (map[SessionKey]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT sandbox_id, session_id, opened_at_ms FROM session_reads WHERE user_id = ? AND opened_at_ms > 0`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	opens := map[SessionKey]time.Time{}
	for rows.Next() {
		var key SessionKey
		var ms int64
		if err := rows.Scan(&key.SandboxID, &key.SessionID, &ms); err != nil {
			return nil, err
		}
		opens[key] = time.UnixMilli(ms).UTC()
	}
	return opens, rows.Err()
}

func (s *Store) MarkSessionOpened(ctx context.Context, userID string, key SessionKey, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO session_reads (user_id, sandbox_id, session_id, read_at_ms, opened_at_ms) VALUES (?, ?, ?, ?, ?)
ON CONFLICT(user_id, sandbox_id, session_id) DO UPDATE SET opened_at_ms = CASE WHEN session_reads.opened_at_ms > excluded.opened_at_ms THEN session_reads.opened_at_ms ELSE excluded.opened_at_ms END`, userID, key.SandboxID, key.SessionID, at.UnixMilli(), at.UnixMilli())
	return err
}

func (s *Store) DeleteSessionReads(ctx context.Context, sandboxID, sessionID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM session_reads WHERE sandbox_id = ? AND session_id = ?`, sandboxID, sessionID)
	return err
}
