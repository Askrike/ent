package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/Askrike/ent/internal/api"
)

var LegacyUserSettings = []string{"claude", "claude_accounts", "git", "github_pat", "browser", "desktop", "sessionModel", "sandbox_access"}

func UserSettingKey(userID, key string) string {
	return "user/" + userID + "/" + key
}

const userCols = `id, COALESCE(github_id, 0), login, name, avatar_url, admin, quota_cpus, quota_memory_mb, quota_disk_gb, created_at, last_login_at, timezone, last_seen_at, suspended_at, suspend_reason, github_created_at`

func scanUser(row interface{ Scan(...any) error }) (api.User, error) {
	var u api.User
	var admin int
	var created int64
	var last, seen, suspended, githubCreated sql.NullInt64
	err := row.Scan(&u.ID, &u.GitHubID, &u.Login, &u.Name, &u.AvatarURL, &admin, &u.Quota.CPUs, &u.Quota.MemoryMB, &u.Quota.DiskGB, &created, &last, &u.Timezone, &seen, &suspended, &u.SuspendReason, &githubCreated)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	u.Admin = admin == 1
	u.CreatedAt = time.Unix(created, 0).UTC()
	u.LastLoginAt = fromUnix(last)
	u.LastSeenAt = fromUnix(seen)
	u.SuspendedAt = fromUnix(suspended)
	u.GitHubCreatedAt = fromUnix(githubCreated)
	return u, err
}

func nullableGitHubID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

func (s *Store) CreateUser(ctx context.Context, u api.User) error {
	admin := 0
	if u.Admin {
		admin = 1
	}
	var githubCreated any
	if u.GitHubCreatedAt != nil {
		githubCreated = u.GitHubCreatedAt.Unix()
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO users (id, github_id, login, name, avatar_url, admin, quota_cpus, quota_memory_mb, quota_disk_gb, created_at, github_created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		u.ID, nullableGitHubID(u.GitHubID), u.Login, u.Name, u.AvatarURL, admin, u.Quota.CPUs, u.Quota.MemoryMB, u.Quota.DiskGB, unix(u.CreatedAt), githubCreated)
	return err
}

func (s *Store) User(ctx context.Context, id string) (api.User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = ?`, id))
}

func (s *Store) UserByGitHubID(ctx context.Context, githubID int64) (api.User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE github_id = ?`, githubID))
}

func (s *Store) UserByLogin(ctx context.Context, login string) (api.User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE lower(login) = lower(?) AND login != ''`, login))
}

func (s *Store) AdminUser(ctx context.Context) (api.User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE admin = 1
		ORDER BY CASE WHEN login != '' AND lower(login) = lower((SELECT value FROM settings WHERE key = 'admin_pin_applied')) THEN 0 ELSE 1 END, created_at LIMIT 1`))
}

func (s *Store) Users(ctx context.Context) ([]api.User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+userCols+` FROM users ORDER BY admin DESC, created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

func (s *Store) RecordLogin(ctx context.Context, id string, githubID int64, login, name, avatarURL string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET github_id = ?, login = ?, name = ?, avatar_url = ?, last_login_at = ? WHERE id = ?`, githubID, login, name, avatarURL, time.Now().Unix(), id)
	return err
}

func (s *Store) TouchLogin(ctx context.Context, id string) error {
	now := time.Now().Unix()
	_, err := s.db.ExecContext(ctx, `UPDATE users SET last_login_at = ?, last_seen_at = ? WHERE id = ?`, now, now, id)
	return err
}

func (s *Store) RebindUser(ctx context.Context, id, login string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET github_id = NULL, login = ? WHERE id = ?`, login, id)
	return err
}

func (s *Store) SetUserAdmin(ctx context.Context, id string, admin bool) error {
	flag := 0
	if admin {
		flag = 1
	}
	_, err := s.db.ExecContext(ctx, `UPDATE users SET admin = ? WHERE id = ?`, flag, id)
	return err
}

func (s *Store) SetUserQuota(ctx context.Context, id string, q api.Quota) error {
	res, err := s.db.ExecContext(ctx, `UPDATE users SET quota_cpus = ?, quota_memory_mb = ?, quota_disk_gb = ? WHERE id = ?`, q.CPUs, q.MemoryMB, q.DiskGB, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteUser(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`UPDATE messages SET status = 'cancelled', error = 'the user was deleted' WHERE status = 'pending' AND run_id IN (SELECT runs.id FROM runs JOIN routines ON routines.id = runs.routine_id WHERE routines.user_id = ?)`,
		`DELETE FROM sessions WHERE user_id = ?`,
		`DELETE FROM api_tokens WHERE user_id = ? AND sandbox_id = ''`,
		`DELETE FROM api_tokens WHERE sandbox_id IN (SELECT id FROM sandboxes WHERE user_id = ?)`,
		`DELETE FROM device_codes WHERE user_id = ?`,
		`DELETE FROM session_shares WHERE user_id = ?`,
		`DELETE FROM sandbox_members WHERE user_id = ?`,
		`DELETE FROM sandbox_members WHERE sandbox_id IN (SELECT id FROM sandboxes WHERE user_id = ?)`,
		`DELETE FROM sign_ins WHERE user_id = ?`,
		`DELETE FROM abuse_flags WHERE user_id = ?`,
		`DELETE FROM sandbox_creations WHERE user_id = ?`,
		`DELETE FROM user_env_vars WHERE user_id = ?`,
		`DELETE FROM session_reads WHERE user_id = ?`,
		`DELETE FROM push_subscriptions WHERE user_id = ?`,
		`DELETE FROM routines WHERE user_id = ?`,
		`DELETE FROM templates WHERE user_id = ?`,
		`DELETE FROM users WHERE id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM settings WHERE substr(key, 1, ?) = ?`, len(UserSettingKey(id, "")), UserSettingKey(id, "")); err != nil {
		return err
	}
	if err := pruneTokenSandboxes(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) AdoptUnownedData(ctx context.Context, userID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`UPDATE sandboxes SET user_id = ? WHERE user_id = ''`,
		`UPDATE api_tokens SET user_id = ? WHERE user_id = '' AND sandbox_id = ''`,
		`UPDATE sessions SET user_id = ? WHERE user_id = ''`,
		`INSERT OR IGNORE INTO user_env_vars (user_id, key, value, secret) SELECT ?, key, value, secret FROM env_vars`,
	} {
		if _, err := tx.ExecContext(ctx, q, userID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM env_vars`); err != nil {
		return err
	}
	for _, key := range LegacyUserSettings {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO settings (key, value) SELECT ?, value FROM settings WHERE key = ?`, UserSettingKey(userID, key), key); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, key); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) DeleteUserSessions(ctx context.Context, userID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID)
	return err
}

func (s *Store) ListUserSandboxes(ctx context.Context, userID string) ([]SandboxRecord, error) {
	all, err := s.ListSandboxes(ctx, "")
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, r := range all {
		if r.UserID == userID {
			out = append(out, r)
		}
	}
	return out, nil
}

var universalTimezones = []string{"UTC", "Etc/UTC", "UCT", "Etc/UCT", "GMT", "Etc/GMT", "GMT0", "Etc/GMT0", "GMT+0", "Etc/GMT+0", "GMT-0", "Etc/GMT-0", "Greenwich", "Etc/Greenwich", "Universal", "Etc/Universal", "Zulu", "Etc/Zulu"}

func UniversalTimezone(zone string) bool {
	return slices.Contains(universalTimezones, zone)
}

func (s *Store) SetUserTimezone(ctx context.Context, id, tz string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET timezone = ? WHERE id = ?`, tz, id)
	return err
}
