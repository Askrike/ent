package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Askrike/ent/internal/api"
)

var ErrNotFound = errors.New("not found")

var ErrNameTaken = errors.New("name taken")

type Store struct {
	db       *DB
	dir      string
	switchMu sync.Mutex
	secrets  *Secrets
	usage    atomic.Bool
}

const schema = `
CREATE TABLE IF NOT EXISTS settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS sessions (
	id TEXT PRIMARY KEY,
	created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS api_tokens (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	prefix TEXT NOT NULL,
	hash TEXT NOT NULL UNIQUE,
	created_at INTEGER NOT NULL,
	last_used_at INTEGER
);
CREATE TABLE IF NOT EXISTS device_codes (
	code_hash TEXT PRIMARY KEY,
	user_code TEXT NOT NULL UNIQUE,
	name TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL,
	approved INTEGER NOT NULL DEFAULT 0,
	token TEXT
);
CREATE TABLE IF NOT EXISTS join_tokens (
	id TEXT PRIMARY KEY,
	hash TEXT NOT NULL UNIQUE,
	created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL,
	used_at INTEGER,
	node_id TEXT
);
CREATE TABLE IF NOT EXISTS nodes (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL UNIQUE,
	token_hash TEXT NOT NULL UNIQUE,
	state TEXT NOT NULL,
	info TEXT NOT NULL DEFAULT '{}',
	stats TEXT NOT NULL DEFAULT '{}',
	image TEXT NOT NULL DEFAULT '{}',
	address TEXT NOT NULL DEFAULT '',
	last_seen_at INTEGER,
	created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS sandboxes (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL UNIQUE,
	node_id TEXT NOT NULL,
	state TEXT NOT NULL,
	size TEXT NOT NULL,
	cpus INTEGER NOT NULL,
	memory_mb INTEGER NOT NULL,
	disk_gb INTEGER NOT NULL,
	ip TEXT NOT NULL DEFAULT '',
	repos TEXT NOT NULL DEFAULT '[]',
	env TEXT NOT NULL DEFAULT '{}',
	error TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL,
	started_at INTEGER,
	provisioned INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS ports (
	sandbox_id TEXT NOT NULL,
	port INTEGER NOT NULL,
	public INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (sandbox_id, port)
);
CREATE TABLE IF NOT EXISTS env_vars (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL,
	secret INTEGER NOT NULL DEFAULT 1
);
CREATE TABLE IF NOT EXISTS users (
	id TEXT PRIMARY KEY,
	github_id INTEGER UNIQUE,
	login TEXT NOT NULL DEFAULT '',
	name TEXT NOT NULL DEFAULT '',
	avatar_url TEXT NOT NULL DEFAULT '',
	admin INTEGER NOT NULL DEFAULT 0,
	quota_cpus INTEGER NOT NULL DEFAULT 0,
	quota_memory_mb INTEGER NOT NULL DEFAULT 0,
	quota_disk_gb INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	last_login_at INTEGER
);
CREATE TABLE IF NOT EXISTS session_reads (
	user_id TEXT NOT NULL,
	sandbox_id TEXT NOT NULL,
	session_id TEXT NOT NULL,
	read_at_ms INTEGER NOT NULL,
	PRIMARY KEY (user_id, sandbox_id, session_id)
);
CREATE TABLE IF NOT EXISTS push_subscriptions (
	endpoint TEXT PRIMARY KEY,
	user_id TEXT NOT NULL,
	p256dh TEXT NOT NULL,
	auth TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS session_shares (
	id TEXT PRIMARY KEY,
	sandbox_id TEXT NOT NULL,
	session_id TEXT NOT NULL,
	user_id TEXT NOT NULL,
	access TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	UNIQUE (sandbox_id, session_id)
);
CREATE TABLE IF NOT EXISTS file_links (
	id TEXT PRIMARY KEY,
	sandbox_id TEXT NOT NULL,
	path TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS file_links_sandbox ON file_links (sandbox_id);
CREATE TABLE IF NOT EXISTS sandbox_members (
	sandbox_id TEXT NOT NULL,
	user_id TEXT NOT NULL,
	role TEXT NOT NULL,
	added_by TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	PRIMARY KEY (sandbox_id, user_id)
);
CREATE INDEX IF NOT EXISTS sandbox_members_user ON sandbox_members (user_id);
CREATE TABLE IF NOT EXISTS user_env_vars (
	user_id TEXT NOT NULL,
	key TEXT NOT NULL,
	value TEXT NOT NULL,
	secret INTEGER NOT NULL DEFAULT 1,
	PRIMARY KEY (user_id, key)
);
`

var addedColumns = []string{
	`ALTER TABLE api_tokens ADD COLUMN sandbox_id TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE sandboxes ADD COLUMN parent_id TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE sandboxes ADD COLUMN admin INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE sandboxes ADD COLUMN user_id TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE api_tokens ADD COLUMN user_id TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE sessions ADD COLUMN user_id TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE ports ADD COLUMN secret TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE sandboxes ADD COLUMN template_id TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE sandboxes ADD COLUMN from_template_id TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE sandboxes ADD COLUMN from_template_version INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE sandboxes ADD COLUMN setup TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE sandboxes ADD COLUMN setup_state TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE sandboxes ADD COLUMN setup_log TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE sandboxes ADD COLUMN disabled_tools TEXT NOT NULL DEFAULT '[]'`,
	`ALTER TABLE nodes ADD COLUMN worker_group TEXT NOT NULL DEFAULT 'default'`,
	`ALTER TABLE nodes ADD COLUMN reserved_memory_mb INTEGER NOT NULL DEFAULT 0`,
}

func Open(dir string) (*Store, error) {
	return OpenWithSecretKey(dir, "")
}

func OpenWithSecretKey(dir, secretKeyFile string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	url, err := ConfiguredDatabaseURL(dir)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	db, err := openDatabase(ctx, dir, url)
	if err != nil {
		return nil, err
	}
	if err := prepareSchema(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	secrets, err := loadSecrets(ctx, db, dir, secretKeyFile)
	if err != nil {
		db.Close()
		return nil, err
	}
	s := &Store{db: db, dir: dir, secrets: secrets}
	if err := s.encryptStoredSecrets(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func unix(t time.Time) int64 {
	return t.Unix()
}

func fromUnix(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.Unix(v.Int64, 0).UTC()
	return &t
}

func (s *Store) Setting(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	v, err = s.secrets.OpenString(v)
	if err != nil {
		return "", fmt.Errorf("setting %s: %w", SettingName(key), err)
	}
	return v, nil
}

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	stored, err := s.sealSetting(key, value)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, stored)
	return err
}

func (s *Store) DeleteSetting(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, key)
	return err
}

func (s *Store) SettingJSON(ctx context.Context, key string, v any) (bool, error) {
	raw, err := s.Setting(ctx, key)
	if err != nil || raw == "" {
		return false, err
	}
	return true, json.Unmarshal([]byte(raw), v)
}

func (s *Store) SetSettingJSON(ctx context.Context, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.SetSetting(ctx, key, string(b))
}

func (s *Store) CreateSession(ctx context.Context, idHash, userID string, ttl time.Duration) error {
	now := time.Now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO sessions (id, user_id, created_at, expires_at) VALUES (?, ?, ?, ?)`, idHash, userID, unix(now), unix(now.Add(ttl)))
	return err
}

func (s *Store) SessionUser(ctx context.Context, idHash string) (string, error) {
	var exp int64
	var userID string
	err := s.db.QueryRowContext(ctx, `SELECT user_id, expires_at FROM sessions WHERE id = ?`, idHash).Scan(&userID, &exp)
	if errors.Is(err, sql.ErrNoRows) || err == nil && (time.Now().Unix() >= exp || userID == "") {
		return "", ErrNotFound
	}
	return userID, err
}

func (s *Store) DeleteSession(ctx context.Context, idHash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, idHash)
	return err
}

func (s *Store) CreateAPIToken(ctx context.Context, t api.APIToken, hash, userID string) error {
	var expires any
	if t.ExpiresAt != nil {
		expires = unix(*t.ExpiresAt)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO api_tokens (id, name, prefix, hash, created_at, user_id, expires_at, permissions, limited) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, t.ID, t.Name, t.Prefix, hash, unix(t.CreatedAt), userID, expires, strings.Join(t.Permissions, ","), flag(t.Limited)); err != nil {
		return err
	}
	for _, sb := range t.Sandboxes {
		if err := addTokenSandbox(ctx, tx, t.ID, sb.ID, false); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) SignOutEverywhere(ctx context.Context, userID, keepSessionHash, keepTokenID string) (int, int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	sessions, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND id != ?`, userID, keepSessionHash)
	if err != nil {
		return 0, 0, err
	}
	tokens, err := tx.ExecContext(ctx, `DELETE FROM api_tokens WHERE user_id = ? AND sandbox_id = '' AND id != ?`, userID, keepTokenID)
	if err != nil {
		return 0, 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM oauth_grants WHERE user_id = ? AND token_id != ?`, userID, keepTokenID); err != nil {
		return 0, 0, err
	}
	for _, q := range []string{
		`DELETE FROM oauth_codes WHERE user_id = ?`,
		`DELETE FROM device_codes WHERE user_id = ?`,
		`DELETE FROM push_subscriptions WHERE user_id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, userID); err != nil {
			return 0, 0, err
		}
	}
	if err := pruneTokenSandboxes(ctx, tx); err != nil {
		return 0, 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	endedSessions, _ := sessions.RowsAffected()
	revokedTokens, _ := tokens.RowsAffected()
	return int(endedSessions), int(revokedTokens), nil
}

type TokenOwner struct {
	TokenID      string
	UserID       string
	SandboxID    string
	SandboxAdmin bool
	GrantID      string
	Permissions  []string
	Limited      bool
}

func (s *Store) APITokenByHash(ctx context.Context, hash string) (TokenOwner, error) {
	var o TokenOwner
	var adminFlag, limited int
	var permissions string
	err := s.db.QueryRowContext(ctx, `SELECT t.id, CASE WHEN t.sandbox_id != '' THEN COALESCE(s.user_id, '') ELSE t.user_id END, t.sandbox_id, COALESCE(s.admin, 0), t.grant_id, t.permissions, t.limited FROM api_tokens t LEFT JOIN sandboxes s ON s.id = t.sandbox_id WHERE t.hash = ? AND (t.expires_at IS NULL OR t.expires_at > ?)`, hash, time.Now().Unix()).Scan(&o.TokenID, &o.UserID, &o.SandboxID, &adminFlag, &o.GrantID, &permissions, &limited)
	if errors.Is(err, sql.ErrNoRows) {
		return o, ErrNotFound
	}
	if err != nil {
		return o, err
	}
	if o.UserID == "" {
		return o, ErrNotFound
	}
	o.SandboxAdmin = adminFlag == 1
	o.Permissions = splitPermissions(permissions)
	o.Limited = limited == 1
	s.db.ExecContext(ctx, `UPDATE api_tokens SET last_used_at = ? WHERE id = ?`, time.Now().Unix(), o.TokenID)
	return o, nil
}

func toolsJSON(disabled []string) string {
	if disabled == nil {
		disabled = []string{}
	}
	out, _ := json.Marshal(disabled)
	return string(out)
}

func (s *Store) SetSandboxTools(ctx context.Context, sandboxID string, disabled []string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sandboxes SET disabled_tools = ?, updated_at = ? WHERE id = ?`, toolsJSON(disabled), time.Now().Unix(), sandboxID)
	return err
}

func (s *Store) SetSandboxAdmin(ctx context.Context, sandboxID string, admin bool) error {
	flag := 0
	if admin {
		flag = 1
	}
	_, err := s.db.ExecContext(ctx, `UPDATE sandboxes SET admin = ? WHERE id = ?`, flag, sandboxID)
	return err
}

func (s *Store) CreateSandboxToken(ctx context.Context, t api.APIToken, hash, sandboxID string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO api_tokens (id, name, prefix, hash, created_at, sandbox_id) VALUES (?, ?, ?, ?, ?, ?)`, t.ID, t.Name, t.Prefix, hash, unix(t.CreatedAt), sandboxID)
	return err
}

func (s *Store) SandboxTokenID(ctx context.Context, sandboxID string) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM api_tokens WHERE sandbox_id = ? ORDER BY created_at LIMIT 1`, sandboxID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return id, err
}

func (s *Store) SetSandboxTokenHash(ctx context.Context, tokenID, prefix, hash string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE api_tokens SET prefix = ?, hash = ? WHERE id = ? AND sandbox_id != '' AND hash != ?`, prefix, hash, tokenID, hash)
	return err
}

func (s *Store) DeleteUserSandboxTokens(ctx context.Context, userID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM api_tokens WHERE sandbox_id IN (SELECT id FROM sandboxes WHERE user_id = ? AND admin = 0)`, userID)
	return err
}

func (s *Store) DeleteSandboxTokens(ctx context.Context, sandboxID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM api_tokens WHERE sandbox_id = ?`, sandboxID)
	return err
}

func (s *Store) ListAPITokens(ctx context.Context, userID string) ([]api.APIToken, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT t.id, t.name, t.prefix, COALESCE(g.created_at, t.created_at), t.last_used_at, t.expires_at, t.grant_id != '', t.permissions, t.limited FROM api_tokens t LEFT JOIN oauth_grants g ON g.id = t.grant_id WHERE t.sandbox_id = '' AND t.user_id = ? ORDER BY 4 DESC, t.rowid DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.APIToken{}
	for rows.Next() {
		var t api.APIToken
		var created int64
		var last, expires sql.NullInt64
		var limited int
		var permissions string
		if err := rows.Scan(&t.ID, &t.Name, &t.Prefix, &created, &last, &expires, &t.Connector, &permissions, &limited); err != nil {
			return nil, err
		}
		t.Permissions, t.Limited = splitPermissions(permissions), limited == 1
		t.CreatedAt = time.Unix(created, 0).UTC()
		t.LastUsedAt = fromUnix(last)
		if !t.Connector {
			t.ExpiresAt = fromUnix(expires)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	return out, s.attachTokenSandboxes(ctx, userID, out)
}

func (s *Store) DeleteAPIToken(ctx context.Context, id, userID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var grantID string
	err = tx.QueryRowContext(ctx, `DELETE FROM api_tokens WHERE id = ? AND user_id = ? AND sandbox_id = '' RETURNING grant_id`, id, userID).Scan(&grantID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM token_sandboxes WHERE token_id = ?`, id); err != nil {
		return err
	}
	if grantID != "" {
		if err := deleteGrant(ctx, tx, grantID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const MaxPendingDeviceCodes = 1000

var ErrTooManyDeviceCodes = errors.New("too many sign-ins are waiting for approval")

func (s *Store) CreateDeviceCode(ctx context.Context, codeHash, userCode, name string, ttl time.Duration) error {
	now := time.Now()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM device_codes WHERE expires_at <= ?`, unix(now)); err != nil {
		return err
	}
	var pending int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM device_codes`).Scan(&pending); err != nil {
		return err
	}
	if pending >= MaxPendingDeviceCodes {
		return ErrTooManyDeviceCodes
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO device_codes (code_hash, user_code, name, created_at, expires_at) VALUES (?, ?, ?, ?, ?)`, codeHash, userCode, name, unix(now), unix(now.Add(ttl))); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) DeviceCodeName(ctx context.Context, userCode string) (string, error) {
	var name string
	err := s.db.QueryRowContext(ctx, `SELECT name FROM device_codes WHERE user_code = ? AND approved = 0 AND expires_at > ?`, userCode, time.Now().Unix()).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return name, err
}

func (s *Store) ApproveDeviceCode(ctx context.Context, userCode, userID string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE device_codes SET approved = 1, user_id = ? WHERE user_code = ? AND approved = 0 AND expires_at > ?`, userID, userCode, time.Now().Unix())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

type DeviceApproval struct {
	Status string
	UserID string
	Name   string
}

func (s *Store) PollDeviceCode(ctx context.Context, codeHash string) (DeviceApproval, error) {
	var out DeviceApproval
	var exp int64
	err := s.db.QueryRowContext(ctx, `DELETE FROM device_codes WHERE code_hash = ? AND approved = 1 AND user_id != '' AND expires_at > ? RETURNING user_id, name`, codeHash, time.Now().Unix()).Scan(&out.UserID, &out.Name)
	if err == nil {
		out.Status = "approved"
		return out, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	err = s.db.QueryRowContext(ctx, `SELECT expires_at FROM device_codes WHERE code_hash = ?`, codeHash).Scan(&exp)
	if errors.Is(err, sql.ErrNoRows) || err == nil && time.Now().Unix() >= exp {
		out.Status = "expired"
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.Status = "pending"
	return out, nil
}

func (s *Store) CreateJoinToken(ctx context.Context, t api.JoinToken, hash string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO join_tokens (id, hash, created_at, expires_at) VALUES (?, ?, ?, ?)`, t.ID, hash, unix(t.CreatedAt), unix(t.ExpiresAt))
	return err
}

func (s *Store) ListJoinTokens(ctx context.Context) ([]api.JoinToken, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, created_at, expires_at, used_at, node_id FROM join_tokens ORDER BY created_at DESC LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.JoinToken{}
	for rows.Next() {
		var t api.JoinToken
		var created, exp int64
		var used sql.NullInt64
		var node sql.NullString
		if err := rows.Scan(&t.ID, &created, &exp, &used, &node); err != nil {
			return nil, err
		}
		t.CreatedAt = time.Unix(created, 0).UTC()
		t.ExpiresAt = time.Unix(exp, 0).UTC()
		t.UsedAt = fromUnix(used)
		t.NodeID = node.String
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) DeleteJoinToken(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM join_tokens WHERE id = ?`, id)
	return err
}

func (s *Store) ConsumeJoinToken(ctx context.Context, hash, nodeID string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE join_tokens SET used_at = ?, node_id = ? WHERE hash = ? AND used_at IS NULL AND expires_at > ?`, time.Now().Unix(), nodeID, hash, time.Now().Unix())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

const nodeCols = `id, name, worker_group, state, info, stats, image, address, last_seen_at, created_at, reserved_memory_mb`

func scanNode(row interface{ Scan(...any) error }) (api.Node, error) {
	var n api.Node
	var info, stats, image string
	var last sql.NullInt64
	var created int64
	var state string
	if err := row.Scan(&n.ID, &n.Name, &n.Group, &state, &info, &stats, &image, &n.Address, &last, &created, &n.ReservedMemOverrideMB); err != nil {
		return n, err
	}
	n.State = api.NodeState(state)
	json.Unmarshal([]byte(info), &n.Info)
	json.Unmarshal([]byte(stats), &n.Stats)
	json.Unmarshal([]byte(image), &n.Image)
	n.LastSeenAt = fromUnix(last)
	n.CreatedAt = time.Unix(created, 0).UTC()
	return n, nil
}

func (s *Store) CreateNode(ctx context.Context, n api.Node, tokenHash string) error {
	info, _ := json.Marshal(n.Info)
	_, err := s.db.ExecContext(ctx, `INSERT INTO nodes (id, name, worker_group, token_hash, state, info, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`, n.ID, n.Name, api.GroupOrDefault(n.Group), tokenHash, string(n.State), string(info), unix(n.CreatedAt))
	return err
}

func (s *Store) NodeNameTaken(ctx context.Context, name string) (bool, error) {
	var c int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM nodes WHERE name = ?`, name).Scan(&c)
	return c > 0, err
}

func (s *Store) NodeByTokenHash(ctx context.Context, hash string) (api.Node, error) {
	n, err := scanNode(s.db.QueryRowContext(ctx, `SELECT `+nodeCols+` FROM nodes WHERE token_hash = ?`, hash))
	if errors.Is(err, sql.ErrNoRows) {
		return n, ErrNotFound
	}
	return n, err
}

func (s *Store) Node(ctx context.Context, idOrName string) (api.Node, error) {
	n, err := scanNode(s.db.QueryRowContext(ctx, `SELECT `+nodeCols+` FROM nodes WHERE id = ? OR name = ?`, idOrName, idOrName))
	if errors.Is(err, sql.ErrNoRows) {
		return n, ErrNotFound
	}
	return n, err
}

func (s *Store) ListNodes(ctx context.Context) ([]api.Node, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+nodeCols+` FROM nodes ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.Node{}
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (s *Store) UpdateNodeRuntime(ctx context.Context, id string, info *api.NodeInfo, stats *api.NodeStats, image *api.ImageStatus, address string) error {
	now := time.Now().Unix()
	if info != nil {
		b, _ := json.Marshal(info)
		if _, err := s.db.ExecContext(ctx, `UPDATE nodes SET info = ? WHERE id = ?`, string(b), id); err != nil {
			return err
		}
	}
	if stats != nil {
		b, _ := json.Marshal(stats)
		if _, err := s.db.ExecContext(ctx, `UPDATE nodes SET stats = ? WHERE id = ?`, string(b), id); err != nil {
			return err
		}
	}
	if image != nil {
		b, _ := json.Marshal(image)
		if _, err := s.db.ExecContext(ctx, `UPDATE nodes SET image = ? WHERE id = ?`, string(b), id); err != nil {
			return err
		}
	}
	if address != "" {
		if _, err := s.db.ExecContext(ctx, `UPDATE nodes SET address = ? WHERE id = ?`, address, id); err != nil {
			return err
		}
	}
	_, err := s.db.ExecContext(ctx, `UPDATE nodes SET last_seen_at = ? WHERE id = ?`, now, id)
	return err
}

func (s *Store) UpdateNode(ctx context.Context, id string, req api.UpdateNodeRequest) error {
	updates := []struct {
		column string
		value  *string
	}{{"name", req.Name}, {"worker_group", req.Group}, {"state", (*string)(req.State)}}
	for _, u := range updates {
		if u.value == nil {
			continue
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE nodes SET `+u.column+` = ? WHERE id = ?`, *u.value, id); err != nil {
			return err
		}
	}
	if req.ReservedMemoryMB != nil {
		if _, err := s.db.ExecContext(ctx, `UPDATE nodes SET reserved_memory_mb = ? WHERE id = ?`, *req.ReservedMemoryMB, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) DeleteNode(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM nodes WHERE id = ?`, id)
	return err
}

type SandboxRecord struct {
	api.Sandbox
	Env            map[string]string
	Provisioned    bool
	BackingFor     string
	DisabledTools  []string
	AutoStop       *time.Duration
	ActiveAt       *time.Time
	CreatedByToken string
}

func (r SandboxRecord) ToolEnabled(id string) bool {
	return !slices.Contains(r.DisabledTools, id)
}

func (r SandboxRecord) TemplateCopy() bool {
	return r.BackingFor != ""
}

const sandboxCols = `s.id, s.name, s.node_id, COALESCE(n.name, ''), COALESCE(n.worker_group, ''), s.state, s.size, s.cpus, s.memory_mb, s.disk_gb, s.ip, s.repos, s.env, s.error, s.created_at, s.updated_at, s.started_at, s.provisioned, s.parent_id, s.admin, s.user_id, COALESCE(u.login, ''), s.template_id, s.from_template_id, COALESCE(tp.name, ''), s.from_template_version, s.setup, s.setup_state, s.setup_log, s.disabled_tools, s.forked_from_id, COALESCE(fp.name, s.forked_from_name), fp.id IS NULL, s.auto_stop, s.stopped_at, s.stop_reason, s.active_at, s.clean`

const sandboxFrom = ` FROM sandboxes s LEFT JOIN nodes n ON n.id = s.node_id LEFT JOIN users u ON u.id = s.user_id LEFT JOIN templates tp ON tp.id = s.from_template_id LEFT JOIN sandboxes fp ON fp.id = s.forked_from_id AND s.forked_from_id != ''`

func (s *Store) scanSandbox(row interface{ Scan(...any) error }) (SandboxRecord, error) {
	var r SandboxRecord
	var state, repos, env string
	var created, updated int64
	var started sql.NullInt64
	var prov, admin int
	var setup, setupState, setupLog, disabledTools string
	var forkedFromID, forkedFromName string
	var forkedFromGone bool
	var autoStop, stoppedAt, activeAt sql.NullInt64
	var clean int
	if err := row.Scan(&r.ID, &r.Name, &r.NodeID, &r.NodeName, &r.Group, &state, &r.Size, &r.CPUs, &r.MemoryMB, &r.DiskGB, &r.IP, &repos, &env, &r.Error, &created, &updated, &started, &prov, &r.ParentID, &admin, &r.UserID, &r.Owner, &r.BackingFor, &r.TemplateID, &r.Template, &r.TemplateVersion, &setup, &setupState, &setupLog, &disabledTools, &forkedFromID, &forkedFromName, &forkedFromGone, &autoStop, &stoppedAt, &r.StopReason, &activeAt, &clean); err != nil {
		return r, err
	}
	if forkedFromID != "" {
		r.ForkedFrom = &api.ForkOrigin{ID: forkedFromID, Name: forkedFromName, Deleted: forkedFromGone}
	}
	if setupState != "" {
		r.Setup = &api.SandboxSetup{Command: setup, State: api.SetupState(setupState), Log: setupLog}
	}
	r.State = api.SandboxState(state)
	r.Clean = clean == 1
	r.Repos = []string{}
	json.Unmarshal([]byte(repos), &r.Repos)
	env, err := s.secrets.OpenString(env)
	if err != nil {
		return r, fmt.Errorf("sandbox %s env: %w", r.Name, err)
	}
	json.Unmarshal([]byte(env), &r.Env)
	r.CreatedAt = time.Unix(created, 0).UTC()
	r.UpdatedAt = time.Unix(updated, 0).UTC()
	r.StartedAt = fromUnix(started)
	r.Provisioned = prov == 1
	r.Admin = admin == 1
	r.DisabledTools = []string{}
	json.Unmarshal([]byte(disabledTools), &r.DisabledTools)
	r.Tools = api.ToolStates(r.DisabledTools)
	r.Ports = []api.Port{}
	if autoStop.Valid {
		after := time.Duration(autoStop.Int64) * time.Second
		r.AutoStop = &after
	}
	r.StoppedAt = fromUnix(stoppedAt)
	r.ActiveAt = fromUnix(activeAt)
	return r, nil
}

func (s *Store) CreateSandbox(ctx context.Context, r SandboxRecord) error {
	repos, _ := json.Marshal(r.Repos)
	env := "{}"
	if len(r.Env) > 0 {
		raw, _ := json.Marshal(r.Env)
		env = s.secrets.SealString(string(raw))
	}
	disabledTools := toolsJSON(r.DisabledTools)
	var setup, setupState string
	if r.Setup != nil {
		setup, setupState = r.Setup.Command, string(r.Setup.State)
	}
	var forkedFromID, forkedFromName string
	if r.ForkedFrom != nil {
		forkedFromID, forkedFromName = r.ForkedFrom.ID, r.ForkedFrom.Name
	}
	var stoppedAt any
	if r.State == api.SandboxStopped {
		stoppedAt = unix(r.CreatedAt)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO sandboxes (id, name, node_id, state, size, cpus, memory_mb, disk_gb, repos, env, created_at, updated_at, parent_id, user_id, template_id, from_template_id, from_template_version, setup, setup_state, disabled_tools, forked_from_id, forked_from_name, auto_stop, stopped_at, clean) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.Name, r.NodeID, string(r.State), r.Size, r.CPUs, r.MemoryMB, r.DiskGB, string(repos), env, unix(r.CreatedAt), unix(r.CreatedAt), r.ParentID, r.UserID, r.BackingFor, r.TemplateID, r.TemplateVersion, setup, setupState, disabledTools, forkedFromID, forkedFromName, autoStopSeconds(r.AutoStop), stoppedAt, flag(r.Clean))
	if err != nil && isUniqueViolation(err, "sandboxes", "name") {
		return ErrNameTaken
	}
	if err != nil {
		return err
	}
	if r.CreatedByToken != "" {
		if err := addTokenSandbox(ctx, s.db, r.CreatedByToken, r.ID, true); err != nil {
			return err
		}
	}
	return s.syncUsage(ctx, r.ID)
}

func (s *Store) Sandbox(ctx context.Context, idOrName string) (SandboxRecord, error) {
	r, err := s.scanSandbox(s.db.QueryRowContext(ctx, `SELECT `+sandboxCols+sandboxFrom+` WHERE s.id = ? OR s.name = ?`, idOrName, idOrName))
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	r.Ports, err = s.Ports(ctx, r.ID)
	return r, err
}

func (s *Store) ListSandboxes(ctx context.Context, nodeID string) ([]SandboxRecord, error) {
	q := `SELECT ` + sandboxCols + sandboxFrom
	args := []any{}
	if nodeID != "" {
		q += ` WHERE s.node_id = ?`
		args = append(args, nodeID)
	}
	q += ` ORDER BY s.created_at DESC`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	out := []SandboxRecord{}
	for rows.Next() {
		r, err := s.scanSandbox(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	all, err := s.allPorts(ctx)
	if err != nil {
		return nil, err
	}
	for i := range out {
		if p, ok := all[out[i].ID]; ok {
			out[i].Ports = p
		}
	}
	return out, nil
}

func (s *Store) SandboxNameTaken(ctx context.Context, name string) (bool, error) {
	var c int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sandboxes WHERE name = ? OR id = ?`, name, name).Scan(&c)
	return c > 0, err
}

func autoStopSeconds(after *time.Duration) any {
	if after == nil {
		return nil
	}
	return int64(*after / time.Second)
}

const trackStopped = `, stopped_at = CASE WHEN ?1 = 'stopped' THEN COALESCE(CASE WHEN state = 'stopped' THEN stopped_at END, ?2) END, stop_reason = CASE WHEN ?1 IN ('stopping', 'stopped') THEN stop_reason ELSE '' END`

func (s *Store) SetSandboxAutoStop(ctx context.Context, id string, after *time.Duration) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sandboxes SET auto_stop = ? WHERE id = ?`, autoStopSeconds(after), id)
	return err
}

func (s *Store) SetSandboxActiveAt(ctx context.Context, id string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sandboxes SET active_at = ?1 WHERE id = ?2 AND (active_at IS NULL OR active_at < ?1)`, at.Unix(), id)
	return err
}

func (s *Store) SetSandboxStopReason(ctx context.Context, id, reason string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sandboxes SET stop_reason = ? WHERE id = ?`, reason, id)
	return err
}

func (s *Store) SetSandboxState(ctx context.Context, id string, state api.SandboxState, ip *string, errMsg string) error {
	now := time.Now().Unix()
	q := `UPDATE sandboxes SET state = ?1, error = ?3, updated_at = ?2` + trackStopped
	args := []any{string(state), now, errMsg}
	if state == api.SandboxRunning {
		q += `, started_at = COALESCE(CASE WHEN state = 'running' THEN started_at END, ?2)`
	}
	if ip != nil {
		q += `, ip = ?5`
		args = append(args, id, *ip)
	} else {
		args = append(args, id)
	}
	q += ` WHERE id = ?4`
	if _, err := s.db.ExecContext(ctx, q, args...); err != nil {
		return err
	}
	return s.syncUsage(ctx, id)
}

func (s *Store) SwapSandboxState(ctx context.Context, id string, from, to api.SandboxState) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE sandboxes SET state = ?, error = '', updated_at = ? WHERE id = ? AND state = ?`, string(to), time.Now().Unix(), id, string(from))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n != 1 {
		return false, err
	}
	return true, s.syncUsage(ctx, id)
}

func (s *Store) MoveSandbox(ctx context.Context, id, nodeID string) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE sandboxes SET node_id = ?, ip = '', state = ?, error = '', updated_at = ?3, stopped_at = COALESCE(stopped_at, ?3) WHERE id = ?`, nodeID, string(api.SandboxStopped), time.Now().Unix(), id); err != nil {
		return err
	}
	return s.syncUsage(ctx, id)
}

func (s *Store) SetSandboxProvisioned(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sandboxes SET provisioned = 1 WHERE id = ?`, id)
	return err
}

func (s *Store) RenameSandbox(ctx context.Context, id, name string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sandboxes SET name = ?, updated_at = ? WHERE id = ?`, name, time.Now().Unix(), id)
	return err
}

func (s *Store) DeleteSandbox(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM ports WHERE sandbox_id = ?`,
		`DELETE FROM api_tokens WHERE sandbox_id = ?`,
		`DELETE FROM session_reads WHERE sandbox_id = ?`,
		`DELETE FROM session_parents WHERE sandbox_id = ?`,
		`DELETE FROM session_shares WHERE sandbox_id = ?`,
		`DELETE FROM sandbox_members WHERE sandbox_id = ?`,
		`DELETE FROM file_links WHERE sandbox_id = ?`,
		`DELETE FROM token_sandboxes WHERE sandbox_id = ?`,
		`UPDATE sandboxes SET forked_from_name = (SELECT name FROM sandboxes WHERE id = ?1) WHERE forked_from_id = ?1`,
		`DELETE FROM sandboxes WHERE id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	if err := closeUsageTx(ctx, tx, id, time.Now()); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Ports(ctx context.Context, sandboxID string) ([]api.Port, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT port, public, tcp_port FROM ports WHERE sandbox_id = ? ORDER BY port`, sandboxID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.Port{}
	for rows.Next() {
		var p api.Port
		var pub int
		if err := rows.Scan(&p.Port, &pub, &p.TCPPort); err != nil {
			return nil, err
		}
		p.Public = pub == 1
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) allPorts(ctx context.Context) (map[string][]api.Port, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT sandbox_id, port, public, tcp_port FROM ports ORDER BY port`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]api.Port{}
	for rows.Next() {
		var id string
		var p api.Port
		var pub int
		if err := rows.Scan(&id, &p.Port, &pub, &p.TCPPort); err != nil {
			return nil, err
		}
		p.Public = pub == 1
		out[id] = append(out[id], p)
	}
	return out, rows.Err()
}

func (s *Store) SetPort(ctx context.Context, sandboxID string, port int, public bool, secret string) error {
	pub := 0
	if public {
		pub = 1
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO ports (sandbox_id, port, public, secret) VALUES (?, ?, ?, ?) ON CONFLICT(sandbox_id, port) DO UPDATE SET secret = CASE WHEN ports.public = excluded.public THEN ports.secret ELSE excluded.secret END, public = excluded.public`, sandboxID, port, pub, s.sealPortSecret(secret))
	return err
}

func (s *Store) AddPrivatePort(ctx context.Context, sandboxID string, port int, secret string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO ports (sandbox_id, port, public, secret) VALUES (?, ?, 0, ?) ON CONFLICT(sandbox_id, port) DO NOTHING`, sandboxID, port, s.sealPortSecret(secret))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Store) DeletePort(ctx context.Context, sandboxID string, port int) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM ports WHERE sandbox_id = ? AND port = ?`, sandboxID, port)
	return err
}

var ErrTCPPortsFull = errors.New("every public TCP port is in use")

func (s *Store) AssignTCPPort(ctx context.Context, sandboxID string, port int, choices []int) (int, error) {
	var current int
	err := s.db.QueryRowContext(ctx, `SELECT tcp_port FROM ports WHERE sandbox_id = ? AND port = ?`, sandboxID, port).Scan(&current)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	if current > 0 && slices.Contains(choices, current) {
		return current, nil
	}
	for _, candidate := range choices {
		res, err := s.db.ExecContext(ctx, `UPDATE ports SET tcp_port = ? WHERE sandbox_id = ? AND port = ? AND NOT EXISTS (SELECT 1 FROM ports AS taken WHERE taken.tcp_port = ?)`, candidate, sandboxID, port, candidate)
		if err != nil {
			if isUniqueViolation(err, "ports", "tcp_port") {
				continue
			}
			return 0, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			return candidate, nil
		}
	}
	return 0, ErrTCPPortsFull
}

func (s *Store) TCPTarget(ctx context.Context, tcpPort int) (sandboxID string, port int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT sandbox_id, port FROM ports WHERE tcp_port = ?`, tcpPort).Scan(&sandboxID, &port)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, ErrNotFound
	}
	return sandboxID, port, err
}

type PortAccess struct {
	Public bool
	Secret string
}

func (s *Store) PortAccess(ctx context.Context, sandboxID string, port int) (PortAccess, error) {
	var access PortAccess
	var pub int
	err := s.db.QueryRowContext(ctx, `SELECT public, secret FROM ports WHERE sandbox_id = ? AND port = ?`, sandboxID, port).Scan(&pub, &access.Secret)
	if errors.Is(err, sql.ErrNoRows) {
		return access, ErrNotFound
	}
	if err != nil {
		return access, err
	}
	access.Public = pub == 1
	access.Secret, err = s.secrets.OpenString(access.Secret)
	return access, err
}

func (s *Store) sealPortSecret(secret string) string {
	if secret == "" {
		return ""
	}
	return s.secrets.SealString(secret)
}

func (s *Store) EnvVars(ctx context.Context, userID string) ([]api.EnvVar, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, value, secret FROM user_env_vars WHERE user_id = ? ORDER BY key`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.EnvVar{}
	for rows.Next() {
		var v api.EnvVar
		var sec int
		if err := rows.Scan(&v.Key, &v.Value, &sec); err != nil {
			return nil, err
		}
		value, err := s.secrets.OpenString(v.Value)
		if err != nil {
			return nil, fmt.Errorf("env var %s: %w", v.Key, err)
		}
		v.Value = value
		v.Secret = sec == 1
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) SetEnvVar(ctx context.Context, userID, key, value string, secret bool) error {
	sec := 0
	if secret {
		sec = 1
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO user_env_vars (user_id, key, value, secret) VALUES (?, ?, ?, ?) ON CONFLICT(user_id, key) DO UPDATE SET value = excluded.value, secret = excluded.secret`, userID, key, s.secrets.SealString(value), sec)
	return err
}

func (s *Store) DeleteEnvVar(ctx context.Context, userID, key string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM user_env_vars WHERE user_id = ? AND key = ?`, userID, key)
	return err
}
