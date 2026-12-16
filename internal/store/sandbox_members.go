package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type SandboxMember struct {
	SandboxID string
	UserID    string
	Role      string
	AddedBy   string
	CreatedAt time.Time
	Login     string
	Name      string
	AvatarURL string
}

func (s *Store) PutSandboxMember(ctx context.Context, m SandboxMember) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO sandbox_members (sandbox_id, user_id, role, added_by, created_at) VALUES (?, ?, ?, ?, ?)
ON CONFLICT(sandbox_id, user_id) DO UPDATE SET role = excluded.role`,
		m.SandboxID, m.UserID, m.Role, m.AddedBy, unix(m.CreatedAt))
	return err
}

func (s *Store) DeleteSandboxMember(ctx context.Context, sandboxID, userID string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM sandbox_members WHERE sandbox_id = ? AND user_id = ?`, sandboxID, userID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Store) SandboxMemberRole(ctx context.Context, sandboxID, userID string) (string, error) {
	var role string
	err := s.db.QueryRowContext(ctx, `SELECT role FROM sandbox_members WHERE sandbox_id = ? AND user_id = ?`, sandboxID, userID).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return role, err
}

func (s *Store) SandboxMembers(ctx context.Context, sandboxID string) ([]SandboxMember, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT m.sandbox_id, m.user_id, m.role, m.added_by, m.created_at, COALESCE(u.login, ''), COALESCE(u.name, ''), COALESCE(u.avatar_url, '')
FROM sandbox_members m LEFT JOIN users u ON u.id = m.user_id
WHERE m.sandbox_id = ? ORDER BY m.created_at, m.user_id`, sandboxID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SandboxMember
	for rows.Next() {
		var m SandboxMember
		var created int64
		if err := rows.Scan(&m.SandboxID, &m.UserID, &m.Role, &m.AddedBy, &created, &m.Login, &m.Name, &m.AvatarURL); err != nil {
			return nil, err
		}
		m.CreatedAt = time.Unix(created, 0).UTC()
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) SandboxRolesOf(ctx context.Context, userID string) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT sandbox_id, role FROM sandbox_members WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, role string
		if err := rows.Scan(&id, &role); err != nil {
			return nil, err
		}
		out[id] = role
	}
	return out, rows.Err()
}
