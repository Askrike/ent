package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Askrike/ent/internal/api"
)

const (
	activityKept      = 35 * 24 * time.Hour
	flagsKept         = 90 * 24 * time.Hour
	FlagDismissQuiet  = 24 * time.Hour
	FlagsListedAtMost = 200
)

type ActivitySample struct {
	SandboxID     string
	UserID        string
	At            time.Time
	SentBytes     int64
	ReceivedBytes int64
	CPUSeconds    float64
}

func (s *Store) AddActivity(ctx context.Context, samples []ActivitySample) error {
	if len(samples) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, a := range samples {
		_, err := tx.ExecContext(ctx, `INSERT INTO sandbox_activity (sandbox_id, user_id, hour, sent_bytes, received_bytes, cpu_seconds) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (sandbox_id, hour) DO UPDATE SET sent_bytes = sandbox_activity.sent_bytes + excluded.sent_bytes, received_bytes = sandbox_activity.received_bytes + excluded.received_bytes, cpu_seconds = sandbox_activity.cpu_seconds + excluded.cpu_seconds`,
			a.SandboxID, a.UserID, a.At.Unix()/3600, a.SentBytes, a.ReceivedBytes, a.CPUSeconds)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) SentBytesSince(ctx context.Context, userID string, since time.Time) (map[string]int64, error) {
	q := `SELECT sandbox_id, SUM(sent_bytes) FROM sandbox_activity WHERE hour >= ?`
	args := []any{since.Unix() / 3600}
	if userID != "" {
		q += ` AND user_id = ?`
		args = append(args, userID)
	}
	rows, err := s.db.QueryContext(ctx, q+` GROUP BY sandbox_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var id string
		var n int64
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

func (s *Store) PruneActivity(ctx context.Context, now time.Time) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sandbox_activity WHERE hour < ?`, now.Add(-activityKept).Unix()/3600); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM abuse_flags WHERE last_at < ?`, now.Add(-flagsKept).Unix())
	return err
}

func (s *Store) RaiseFlag(ctx context.Context, f api.AbuseFlag, at time.Time) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var id int64
	var dismissed sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT id, dismissed_at FROM abuse_flags WHERE sandbox_id = ? AND kind = ? ORDER BY id DESC LIMIT 1`, f.SandboxID, f.Kind).Scan(&id, &dismissed)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return false, err
	case !dismissed.Valid:
		_, err := tx.ExecContext(ctx, `UPDATE abuse_flags SET reason = ?, last_at = ?, sandbox_name = ? WHERE id = ?`, f.Reason, at.Unix(), f.SandboxName, id)
		if err != nil {
			return false, err
		}
		return false, tx.Commit()
	case at.Sub(time.Unix(dismissed.Int64, 0)) < FlagDismissQuiet:
		return false, nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO abuse_flags (sandbox_id, sandbox_name, user_id, kind, reason, first_at, last_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		f.SandboxID, f.SandboxName, f.UserID, f.Kind, f.Reason, at.Unix(), at.Unix()); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func (s *Store) DismissFlag(ctx context.Context, id int64, at time.Time) (api.AbuseFlag, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE abuse_flags SET dismissed_at = ? WHERE id = ? AND dismissed_at IS NULL`, at.Unix(), id)
	if err := affected(res, err); err != nil {
		return api.AbuseFlag{}, err
	}
	flags, err := s.flags(ctx, ` WHERE f.id = ?`, id)
	if err != nil || len(flags) == 0 {
		return api.AbuseFlag{}, ErrNotFound
	}
	return flags[0], nil
}

func (s *Store) OpenFlags(ctx context.Context, limit int) ([]api.AbuseFlag, error) {
	return s.flags(ctx, ` WHERE f.dismissed_at IS NULL ORDER BY f.last_at DESC LIMIT ?`, min(max(limit, 1), FlagsListedAtMost))
}

func (s *Store) UserFlags(ctx context.Context, userID string) ([]api.AbuseFlag, error) {
	return s.flags(ctx, ` WHERE f.user_id = ? ORDER BY f.dismissed_at IS NOT NULL, f.last_at DESC LIMIT ?`, userID, FlagsListedAtMost)
}

func (s *Store) flags(ctx context.Context, tail string, args ...any) ([]api.AbuseFlag, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT f.id, f.sandbox_id, COALESCE(sb.name, f.sandbox_name), sb.id IS NULL, COALESCE(sb.state, ''), f.user_id, COALESCE(u.login, ''), CASE WHEN u.suspended_at IS NOT NULL THEN 1 ELSE 0 END, f.kind, f.reason, f.first_at, f.last_at, f.dismissed_at
FROM abuse_flags f LEFT JOIN sandboxes sb ON sb.id = f.sandbox_id LEFT JOIN users u ON u.id = f.user_id`+tail, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.AbuseFlag{}
	for rows.Next() {
		var f api.AbuseFlag
		var first, last int64
		var dismissed sql.NullInt64
		if err := rows.Scan(&f.ID, &f.SandboxID, &f.SandboxName, &f.SandboxGone, &f.State, &f.UserID, &f.Login, &f.Suspended, &f.Kind, &f.Reason, &first, &last, &dismissed); err != nil {
			return nil, err
		}
		f.FirstAt = time.Unix(first, 0).UTC()
		f.LastAt = time.Unix(last, 0).UTC()
		f.DismissedAt = fromUnix(dismissed)
		out = append(out, f)
	}
	return out, rows.Err()
}
