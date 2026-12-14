package store

import (
	"context"
	"time"
)

type StoredLoginRequest struct {
	ID        string
	SandboxID string
	UserID    string
	Data      []byte
	CreatedAt time.Time
}

const loginRequestsSchema = `CREATE TABLE login_requests (
	id TEXT PRIMARY KEY,
	sandbox_id TEXT NOT NULL,
	user_id TEXT NOT NULL,
	data BLOB NOT NULL,
	created_at INTEGER NOT NULL
)`

func (s *Store) PutLoginRequest(ctx context.Context, r StoredLoginRequest) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO login_requests (id, sandbox_id, user_id, data, created_at) VALUES (?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET data = excluded.data`, r.ID, r.SandboxID, r.UserID, r.Data, r.CreatedAt.UnixMilli())
	return err
}

func (s *Store) LoginRequestsSince(ctx context.Context, since time.Time) ([]StoredLoginRequest, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, sandbox_id, user_id, data, created_at FROM login_requests WHERE created_at >= ? ORDER BY created_at`, since.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredLoginRequest
	for rows.Next() {
		var r StoredLoginRequest
		var created int64
		if err := rows.Scan(&r.ID, &r.SandboxID, &r.UserID, &r.Data, &created); err != nil {
			return nil, err
		}
		r.CreatedAt = time.UnixMilli(created).UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) DeleteLoginRequestsBefore(ctx context.Context, before time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM login_requests WHERE created_at < ?`, before.UnixMilli())
	return err
}
