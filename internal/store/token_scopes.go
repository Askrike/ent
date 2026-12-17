package store

import (
	"context"
	"strings"

	"github.com/Askrike/ent/internal/api"
)

var tokenScopesSchema = []string{
	`ALTER TABLE api_tokens ADD COLUMN read_only INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE api_tokens ADD COLUMN limited INTEGER NOT NULL DEFAULT 0`,
	`CREATE TABLE token_sandboxes (
	token_id TEXT NOT NULL,
	sandbox_id TEXT NOT NULL,
	created INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (token_id, sandbox_id)
)`,
	`CREATE INDEX token_sandboxes_sandbox ON token_sandboxes (sandbox_id)`,
}

var tokenPermissionsSchema = []string{
	`ALTER TABLE api_tokens ADD COLUMN permissions TEXT NOT NULL DEFAULT ''`,
	`UPDATE api_tokens SET permissions = 'sandboxes:read,sessions:read,templates:read,routines:read' WHERE read_only = 1`,
}

func splitPermissions(raw string) []string {
	if raw == "" {
		return nil
	}
	return strings.Split(raw, ",")
}

func addTokenSandbox(ctx context.Context, db execer, tokenID, sandboxID string, created bool) error {
	_, err := db.ExecContext(ctx, `INSERT INTO token_sandboxes (token_id, sandbox_id, created) VALUES (?, ?, ?) ON CONFLICT (token_id, sandbox_id) DO NOTHING`, tokenID, sandboxID, flag(created))
	return err
}

func pruneTokenSandboxes(ctx context.Context, db execer) error {
	_, err := db.ExecContext(ctx, `DELETE FROM token_sandboxes WHERE token_id NOT IN (SELECT id FROM api_tokens)`)
	return err
}

func (s *Store) TokenReaches(ctx context.Context, tokenID, sandboxID string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM token_sandboxes WHERE token_id = ? AND sandbox_id = ?`, tokenID, sandboxID).Scan(&n)
	return n > 0, err
}

func (s *Store) attachTokenSandboxes(ctx context.Context, userID string, tokens []api.APIToken) error {
	rows, err := s.db.QueryContext(ctx, `SELECT ts.token_id, sb.id, sb.name, ts.created FROM token_sandboxes ts JOIN api_tokens t ON t.id = ts.token_id JOIN sandboxes sb ON sb.id = ts.sandbox_id WHERE t.user_id = ? AND t.sandbox_id = '' ORDER BY ts.created, sb.name`, userID)
	if err != nil {
		return err
	}
	defer rows.Close()
	byToken := map[string][]api.TokenSandbox{}
	for rows.Next() {
		var tokenID string
		var sb api.TokenSandbox
		var created int
		if err := rows.Scan(&tokenID, &sb.ID, &sb.Name, &created); err != nil {
			return err
		}
		sb.Created = created == 1
		byToken[tokenID] = append(byToken[tokenID], sb)
	}
	for i := range tokens {
		tokens[i].Sandboxes = byToken[tokens[i].ID]
	}
	return rows.Err()
}
