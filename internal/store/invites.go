package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const invitesSchema = `
CREATE TABLE IF NOT EXISTS invites (
	user_id TEXT PRIMARY KEY,
	code_hash TEXT NOT NULL UNIQUE,
	created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL
);
`

func (s *Store) PutInvite(ctx context.Context, userID, codeHash string, expires time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO invites (user_id, code_hash, created_at, expires_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET code_hash = excluded.code_hash, created_at = excluded.created_at, expires_at = excluded.expires_at`,
		userID, codeHash, unix(time.Now()), unix(expires))
	return err
}

func (s *Store) InviteUser(ctx context.Context, codeHash string) (string, error) {
	var userID string
	err := s.db.QueryRowContext(ctx, `SELECT user_id FROM invites WHERE code_hash = ? AND expires_at > ?`, codeHash, time.Now().Unix()).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return userID, err
}

func (s *Store) ConsumeInvite(ctx context.Context, codeHash string) (string, error) {
	userID, err := s.InviteUser(ctx, codeHash)
	if err != nil {
		return "", err
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM invites WHERE code_hash = ?`, codeHash)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrNotFound
	}
	return userID, nil
}

func (s *Store) DeleteInvite(ctx context.Context, userID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM invites WHERE user_id = ?`, userID)
	return err
}
