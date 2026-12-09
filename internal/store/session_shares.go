package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type SessionShare struct {
	ID        string
	SandboxID string
	SessionID string
	UserID    string
	Access    string
	CreatedAt time.Time
}

const sessionShareColumns = `id, sandbox_id, session_id, user_id, access, created_at`

func scanSessionShare(row *sql.Row) (SessionShare, error) {
	var share SessionShare
	var created int64
	err := row.Scan(&share.ID, &share.SandboxID, &share.SessionID, &share.UserID, &share.Access, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return share, ErrNotFound
	}
	share.CreatedAt = time.Unix(created, 0).UTC()
	return share, err
}

func (s *Store) SessionShare(ctx context.Context, key SessionKey) (SessionShare, error) {
	return scanSessionShare(s.db.QueryRowContext(ctx, `SELECT `+sessionShareColumns+` FROM session_shares WHERE sandbox_id = ? AND session_id = ?`, key.SandboxID, key.SessionID))
}

func (s *Store) SessionShareByID(ctx context.Context, id string) (SessionShare, error) {
	return scanSessionShare(s.db.QueryRowContext(ctx, `SELECT `+sessionShareColumns+` FROM session_shares WHERE id = ?`, id))
}

func (s *Store) PutSessionShare(ctx context.Context, share SessionShare) (SessionShare, error) {
	_, err := s.db.ExecContext(ctx, `INSERT INTO session_shares (`+sessionShareColumns+`) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(sandbox_id, session_id) DO UPDATE SET access = excluded.access`,
		share.ID, share.SandboxID, share.SessionID, share.UserID, share.Access, unix(share.CreatedAt))
	if err != nil {
		return share, err
	}
	return s.SessionShare(ctx, SessionKey{SandboxID: share.SandboxID, SessionID: share.SessionID})
}

func (s *Store) DeleteSessionShare(ctx context.Context, key SessionKey) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM session_shares WHERE sandbox_id = ? AND session_id = ?`, key.SandboxID, key.SessionID)
	return err
}
