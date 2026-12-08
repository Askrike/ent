package store

import (
	"context"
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

func (s *Store) MarkSessionRead(ctx context.Context, userID string, key SessionKey, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO session_reads (user_id, sandbox_id, session_id, read_at_ms) VALUES (?, ?, ?, ?)
ON CONFLICT(user_id, sandbox_id, session_id) DO UPDATE SET read_at_ms = MAX(read_at_ms, excluded.read_at_ms)`, userID, key.SandboxID, key.SessionID, at.UnixMilli())
	return err
}

func (s *Store) DeleteSessionReads(ctx context.Context, sandboxID, sessionID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM session_reads WHERE sandbox_id = ? AND session_id = ?`, sandboxID, sessionID)
	return err
}
