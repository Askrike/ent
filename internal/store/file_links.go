package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type FileLink struct {
	ID        string
	SandboxID string
	Path      string
	CreatedAt time.Time
	ExpiresAt time.Time
}

func (s *Store) PutFileLink(ctx context.Context, link FileLink) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM file_links WHERE expires_at < ?`, unix(link.CreatedAt)); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO file_links (id, sandbox_id, path, created_at, expires_at) VALUES (?, ?, ?, ?, ?)`,
		link.ID, link.SandboxID, link.Path, unix(link.CreatedAt), unix(link.ExpiresAt))
	return err
}

func (s *Store) FileLink(ctx context.Context, id string) (FileLink, error) {
	var link FileLink
	var created, expires int64
	err := s.db.QueryRowContext(ctx, `SELECT id, sandbox_id, path, created_at, expires_at FROM file_links WHERE id = ?`, id).
		Scan(&link.ID, &link.SandboxID, &link.Path, &created, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return link, ErrNotFound
	}
	link.CreatedAt = time.Unix(created, 0).UTC()
	link.ExpiresAt = time.Unix(expires, 0).UTC()
	return link, err
}
