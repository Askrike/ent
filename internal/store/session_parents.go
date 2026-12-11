package store

import (
	"context"
	"strings"
	"time"
)

func (s *Store) SetSessionParent(ctx context.Context, child, parent SessionKey) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO session_parents (sandbox_id, session_id, parent_sandbox_id, parent_session_id, created_at) VALUES (?, ?, ?, ?, ?)
ON CONFLICT(sandbox_id, session_id) DO NOTHING`, child.SandboxID, child.SessionID, parent.SandboxID, parent.SessionID, time.Now().Unix())
	return err
}

func (s *Store) SessionParents(ctx context.Context, sandboxIDs []string) (map[SessionKey]SessionKey, error) {
	parents := map[SessionKey]SessionKey{}
	if len(sandboxIDs) == 0 {
		return parents, nil
	}
	args := make([]any, len(sandboxIDs))
	for i, id := range sandboxIDs {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, `SELECT sandbox_id, session_id, parent_sandbox_id, parent_session_id FROM session_parents WHERE sandbox_id IN (?`+strings.Repeat(", ?", len(sandboxIDs)-1)+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var child, parent SessionKey
		if err := rows.Scan(&child.SandboxID, &child.SessionID, &parent.SandboxID, &parent.SessionID); err != nil {
			return nil, err
		}
		parents[child] = parent
	}
	return parents, rows.Err()
}

func (s *Store) DeleteSessionParent(ctx context.Context, child SessionKey) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM session_parents WHERE sandbox_id = ? AND session_id = ?`, child.SandboxID, child.SessionID)
	return err
}
