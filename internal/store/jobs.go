package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const jobsSchema = `CREATE TABLE jobs (
	id INTEGER PRIMARY KEY,
	kind TEXT NOT NULL,
	key TEXT NOT NULL UNIQUE,
	payload TEXT NOT NULL DEFAULT '{}',
	run_at INTEGER NOT NULL,
	attempts INTEGER NOT NULL DEFAULT 0,
	waits INTEGER NOT NULL DEFAULT 0,
	lease_until INTEGER,
	last_error TEXT NOT NULL DEFAULT ''
)`

type Job struct {
	ID         int64
	Kind       string
	Key        string
	Payload    string
	RunAt      time.Time
	Attempts   int
	Waits      int
	LeaseUntil time.Time
	LastError  string
}

type JobStats struct {
	Ready        int
	Total        int
	OldestReady  *time.Time
	MostAttempts int
}

func (s *Store) EnqueueJob(ctx context.Context, kind, key, payload string, at time.Time) (bool, error) {
	return enqueueJob(ctx, s.db, kind, key, payload, at)
}

type execer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func enqueueJob(ctx context.Context, db execer, kind, key, payload string, at time.Time) (bool, error) {
	if payload == "" {
		payload = "{}"
	}
	res, err := db.ExecContext(ctx, `INSERT INTO jobs (kind, key, payload, run_at) VALUES (?, ?, ?, ?) ON CONFLICT(key) DO NOTHING`, kind, key, payload, at.UnixMilli())
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (s *Store) PokeJob(ctx context.Context, key string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE jobs SET run_at = ? WHERE key = ? AND run_at > ? AND (lease_until IS NULL OR lease_until < ?)`, at.UnixMilli(), key, at.UnixMilli(), at.UnixMilli())
	return err
}

func (s *Store) ClaimJobs(ctx context.Context, now time.Time, lease time.Duration, limit int, skipKinds []string) ([]Job, error) {
	query := `UPDATE jobs SET attempts = attempts + (CASE WHEN lease_until IS NULL THEN 0 ELSE 1 END), lease_until = ?
WHERE id IN (SELECT id FROM jobs WHERE run_at <= ? AND (lease_until IS NULL OR lease_until < ?)`
	args := []any{now.Add(lease).UnixMilli(), now.UnixMilli(), now.UnixMilli()}
	for _, k := range skipKinds {
		query += ` AND kind <> ?`
		args = append(args, k)
	}
	query += ` ORDER BY run_at LIMIT ?`
	if s.db.Dialect() == Postgres {
		query += ` FOR UPDATE SKIP LOCKED`
	}
	query += `) RETURNING id, kind, key, payload, run_at, attempts, waits, lease_until, last_error`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Job
	for rows.Next() {
		var j Job
		var runAt, lease int64
		if err := rows.Scan(&j.ID, &j.Kind, &j.Key, &j.Payload, &runAt, &j.Attempts, &j.Waits, &lease, &j.LastError); err != nil {
			return nil, err
		}
		j.RunAt = time.UnixMilli(runAt).UTC()
		j.LeaseUntil = time.UnixMilli(lease).UTC()
		out = append(out, j)
	}
	return out, rows.Err()
}

var ErrLeaseLost = errors.New("job lease lost")

func leaseChanged(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrLeaseLost
	}
	return nil
}

func (s *Store) ExtendJobLease(ctx context.Context, j *Job, until time.Time) error {
	err := leaseChanged(s.db.ExecContext(ctx, `UPDATE jobs SET lease_until = ? WHERE id = ? AND lease_until = ?`, until.UnixMilli(), j.ID, j.LeaseUntil.UnixMilli()))
	if err == nil {
		j.LeaseUntil = until
	}
	return err
}

func (s *Store) CompleteJob(ctx context.Context, j Job) error {
	return leaseChanged(s.db.ExecContext(ctx, `DELETE FROM jobs WHERE id = ? AND lease_until = ?`, j.ID, j.LeaseUntil.UnixMilli()))
}

func (s *Store) FailJob(ctx context.Context, j Job, retryAt time.Time, msg string) error {
	return leaseChanged(s.db.ExecContext(ctx, `UPDATE jobs SET lease_until = NULL, attempts = attempts + 1, run_at = ?, last_error = ? WHERE id = ? AND lease_until = ?`, retryAt.UnixMilli(), msg, j.ID, j.LeaseUntil.UnixMilli()))
}

func (s *Store) WaitJob(ctx context.Context, j Job, retryAt time.Time, reason string) error {
	return leaseChanged(s.db.ExecContext(ctx, `UPDATE jobs SET lease_until = NULL, waits = waits + 1, run_at = ?, last_error = ? WHERE id = ? AND lease_until = ?`, retryAt.UnixMilli(), reason, j.ID, j.LeaseUntil.UnixMilli()))
}

func (s *Store) JobRunAt(ctx context.Context, key string) (time.Time, error) {
	var at int64
	err := s.db.QueryRowContext(ctx, `SELECT run_at FROM jobs WHERE key = ?`, key).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, ErrNotFound
	}
	return time.UnixMilli(at).UTC(), err
}

func (s *Store) DeleteJob(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM jobs WHERE key = ?`, key)
	return err
}

func (s *Store) JobStats(ctx context.Context, now time.Time) (JobStats, error) {
	var st JobStats
	var oldest sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(CASE WHEN run_at <= ? THEN 1 ELSE 0 END), 0), MIN(CASE WHEN run_at <= ? THEN run_at END), COALESCE(MAX(attempts), 0) FROM jobs`, now.UnixMilli(), now.UnixMilli()).Scan(&st.Total, &st.Ready, &oldest, &st.MostAttempts)
	if oldest.Valid {
		t := time.UnixMilli(oldest.Int64).UTC()
		st.OldestReady = &t
	}
	return st, err
}
