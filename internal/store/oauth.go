package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/Askrike/ent/internal/api"
)

var oauthSchema = []string{
	`CREATE TABLE oauth_clients (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	redirect_uris TEXT NOT NULL,
	created_at INTEGER NOT NULL
)`,
	`CREATE TABLE oauth_codes (
	code_hash TEXT PRIMARY KEY,
	client_id TEXT NOT NULL,
	user_id TEXT NOT NULL,
	redirect_uri TEXT NOT NULL,
	challenge TEXT NOT NULL,
	resource TEXT NOT NULL,
	expires_at INTEGER NOT NULL
)`,
	`CREATE TABLE oauth_grants (
	id TEXT PRIMARY KEY,
	client_id TEXT NOT NULL,
	user_id TEXT NOT NULL,
	refresh_hash TEXT NOT NULL UNIQUE,
	prev_refresh_hash TEXT NOT NULL DEFAULT '',
	rotated_at INTEGER NOT NULL,
	token_id TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL
)`,
	`CREATE INDEX oauth_grants_prev ON oauth_grants (prev_refresh_hash)`,
	`CREATE INDEX oauth_grants_user ON oauth_grants (user_id)`,
	`ALTER TABLE api_tokens ADD COLUMN grant_id TEXT NOT NULL DEFAULT ''`,
}

const MaxOAuthClients = 20000

var ErrTooManyOAuthClients = errors.New("too many OAuth clients are registered")

var ErrRefreshReused = errors.New("refresh token reused")

type OAuthClient struct {
	ID           string
	Name         string
	RedirectURIs []string
	CreatedAt    time.Time
}

type OAuthCode struct {
	ClientID    string
	UserID      string
	RedirectURI string
	Challenge   string
	Resource    string
}

type OAuthGrant struct {
	ID       string
	ClientID string
	UserID   string
	TokenID  string
}

func (s *Store) CreateOAuthClient(ctx context.Context, c OAuthClient) error {
	uris, _ := json.Marshal(c.RedirectURIs)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM oauth_clients WHERE created_at < ? AND id NOT IN (SELECT client_id FROM oauth_grants)`, unix(time.Now().Add(-24*time.Hour))); err != nil {
		return err
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM oauth_clients`).Scan(&n); err != nil {
		return err
	}
	if n >= MaxOAuthClients {
		return ErrTooManyOAuthClients
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO oauth_clients (id, name, redirect_uris, created_at) VALUES (?, ?, ?, ?)`, c.ID, c.Name, string(uris), unix(c.CreatedAt)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) OAuthClient(ctx context.Context, id string) (OAuthClient, error) {
	var c OAuthClient
	var uris string
	var created int64
	err := s.db.QueryRowContext(ctx, `SELECT id, name, redirect_uris, created_at FROM oauth_clients WHERE id = ?`, id).Scan(&c.ID, &c.Name, &uris, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	json.Unmarshal([]byte(uris), &c.RedirectURIs)
	c.CreatedAt = time.Unix(created, 0).UTC()
	return c, nil
}

func (s *Store) CreateOAuthCode(ctx context.Context, codeHash string, c OAuthCode, ttl time.Duration) error {
	now := time.Now()
	if _, err := s.db.ExecContext(ctx, `DELETE FROM oauth_codes WHERE expires_at < ?`, now.Unix()); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO oauth_codes (code_hash, client_id, user_id, redirect_uri, challenge, resource, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		codeHash, c.ClientID, c.UserID, c.RedirectURI, c.Challenge, c.Resource, now.Add(ttl).Unix())
	return err
}

func (s *Store) ConsumeOAuthCode(ctx context.Context, codeHash string) (OAuthCode, error) {
	var c OAuthCode
	err := s.db.QueryRowContext(ctx, `DELETE FROM oauth_codes WHERE code_hash = ? AND expires_at >= ? RETURNING client_id, user_id, redirect_uri, challenge, resource`, codeHash, time.Now().Unix()).
		Scan(&c.ClientID, &c.UserID, &c.RedirectURI, &c.Challenge, &c.Resource)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

func (s *Store) CreateOAuthGrant(ctx context.Context, g OAuthGrant, refreshHash string, lifetime time.Duration, token api.APIToken, tokenHash string) error {
	now := time.Now()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM oauth_grants WHERE expires_at < ?`, now.Unix()); err != nil {
		return err
	}
	if err := insertGrantToken(ctx, tx, token, tokenHash, g.UserID, g.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO oauth_grants (id, client_id, user_id, refresh_hash, rotated_at, token_id, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		g.ID, g.ClientID, g.UserID, refreshHash, now.Unix(), token.ID, now.Unix(), now.Add(lifetime).Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) RotateOAuthGrant(ctx context.Context, refreshHash, clientID, newRefreshHash string, lifetime, grace time.Duration, token api.APIToken, tokenHash string) (OAuthGrant, error) {
	now := time.Now()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return OAuthGrant{}, err
	}
	defer tx.Rollback()
	var g OAuthGrant
	var expires int64
	err = tx.QueryRowContext(ctx, `SELECT id, client_id, user_id, token_id, expires_at FROM oauth_grants WHERE refresh_hash = ?`, refreshHash).Scan(&g.ID, &g.ClientID, &g.UserID, &g.TokenID, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		var id string
		var rotated int64
		err := tx.QueryRowContext(ctx, `SELECT id, rotated_at FROM oauth_grants WHERE prev_refresh_hash = ? AND client_id = ?`, refreshHash, clientID).Scan(&id, &rotated)
		if errors.Is(err, sql.ErrNoRows) {
			return g, ErrNotFound
		}
		if err != nil {
			return g, err
		}
		if now.Sub(time.Unix(rotated, 0)) < grace {
			return g, ErrNotFound
		}
		if err := deleteGrant(ctx, tx, id); err != nil {
			return g, err
		}
		if err := tx.Commit(); err != nil {
			return g, err
		}
		return g, ErrRefreshReused
	}
	if err != nil {
		return g, err
	}
	if g.ClientID != clientID {
		return g, ErrNotFound
	}
	var owned int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM api_tokens WHERE id = ? AND grant_id = ?`, g.TokenID, g.ID).Scan(&owned); err != nil {
		return g, err
	}
	if expires < now.Unix() || owned == 0 {
		if err := deleteGrant(ctx, tx, g.ID); err != nil {
			return g, err
		}
		if err := tx.Commit(); err != nil {
			return g, err
		}
		return g, ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM api_tokens WHERE grant_id = ?`, g.ID); err != nil {
		return g, err
	}
	token.ID = g.TokenID
	if err := insertGrantToken(ctx, tx, token, tokenHash, g.UserID, g.ID); err != nil {
		return g, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE api_tokens SET last_used_at = ? WHERE id = ?`, now.Unix(), token.ID); err != nil {
		return g, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE oauth_grants SET refresh_hash = ?, prev_refresh_hash = ?, rotated_at = ?, token_id = ?, expires_at = ? WHERE id = ?`,
		newRefreshHash, refreshHash, now.Unix(), token.ID, now.Add(lifetime).Unix(), g.ID); err != nil {
		return g, err
	}
	g.TokenID = token.ID
	return g, tx.Commit()
}

func (s *Store) RevokeOAuthRefresh(ctx context.Context, refreshHash, clientID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id string
	err = tx.QueryRowContext(ctx, `SELECT id FROM oauth_grants WHERE refresh_hash = ? AND client_id = ?`, refreshHash, clientID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := deleteGrant(ctx, tx, id); err != nil {
		return err
	}
	return tx.Commit()
}

func insertGrantToken(ctx context.Context, tx *sql.Tx, t api.APIToken, hash, userID, grantID string) error {
	var expires any
	if t.ExpiresAt != nil {
		expires = unix(*t.ExpiresAt)
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO api_tokens (id, name, prefix, hash, created_at, user_id, expires_at, grant_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.Name, t.Prefix, hash, unix(t.CreatedAt), userID, expires, grantID)
	return err
}

func deleteGrant(ctx context.Context, tx *sql.Tx, id string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM api_tokens WHERE grant_id = ?`, id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM oauth_grants WHERE id = ?`, id)
	return err
}
