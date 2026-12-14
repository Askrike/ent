package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"

	"github.com/Askrike/ent/internal/api"
)

const usageSchema = `
CREATE TABLE usage_open (
	sandbox_id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL,
	node_id TEXT NOT NULL,
	size TEXT NOT NULL,
	cpus INTEGER NOT NULL,
	memory_mb INTEGER NOT NULL,
	disk_gb INTEGER NOT NULL,
	started_at INTEGER NOT NULL
);
CREATE TABLE usage_segments (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id TEXT NOT NULL,
	sandbox_id TEXT NOT NULL,
	size TEXT NOT NULL,
	cpus INTEGER NOT NULL,
	memory_mb INTEGER NOT NULL,
	disk_gb INTEGER NOT NULL,
	started_at INTEGER NOT NULL,
	ended_at INTEGER NOT NULL
);
`

type UsageSegment struct {
	ID        int64     `json:"id"`
	UserID    string    `json:"user_id"`
	SandboxID string    `json:"sandbox_id"`
	Size      string    `json:"size"`
	CPUs      int       `json:"cpus"`
	MemoryMB  int       `json:"memory_mb"`
	DiskGB    int       `json:"disk_gb"`
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
}

type OpenUsage struct {
	SandboxID string
	UserID    string
	NodeID    string
	Start     time.Time
}

func (s *Store) RecordUsage(on bool) {
	s.usage.Store(on)
}

func (s *Store) recordingUsage() bool {
	return s.usage.Load()
}

type usageTx interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (s *Store) syncUsage(ctx context.Context, id string) error {
	if !s.recordingUsage() {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := syncUsageTx(ctx, tx, id, time.Now()); err != nil {
		return err
	}
	return tx.Commit()
}

func syncUsageTx(ctx context.Context, tx usageTx, id string, now time.Time) error {
	var state, userID, nodeID, size string
	var cpus, memoryMB, diskGB int
	err := tx.QueryRowContext(ctx, `SELECT state, user_id, node_id, size, cpus, memory_mb, disk_gb FROM sandboxes WHERE id = ?`, id).Scan(&state, &userID, &nodeID, &size, &cpus, &memoryMB, &diskGB)
	if errors.Is(err, sql.ErrNoRows) {
		return closeUsageTx(ctx, tx, id, now)
	}
	if err != nil {
		return err
	}
	if api.SandboxState(state) != api.SandboxRunning {
		return closeUsageTx(ctx, tx, id, now)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO usage_open (sandbox_id, user_id, node_id, size, cpus, memory_mb, disk_gb, started_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(sandbox_id) DO NOTHING`,
		id, userID, nodeID, size, cpus, memoryMB, diskGB, now.Unix())
	return err
}

func closeUsageTx(ctx context.Context, tx usageTx, id string, now time.Time) error {
	var userID, size string
	var cpus, memoryMB, diskGB int
	var start int64
	err := tx.QueryRowContext(ctx, `DELETE FROM usage_open WHERE sandbox_id = ? RETURNING user_id, size, cpus, memory_mb, disk_gb, started_at`, id).Scan(&userID, &size, &cpus, &memoryMB, &diskGB, &start)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	end := now.Unix()
	if end <= start {
		return nil
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO usage_segments (user_id, sandbox_id, size, cpus, memory_mb, disk_gb, started_at, ended_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		userID, id, size, cpus, memoryMB, diskGB, start, end)
	return err
}

func (s *Store) OpenUsage(ctx context.Context) ([]OpenUsage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT sandbox_id, user_id, node_id, started_at FROM usage_open ORDER BY started_at, sandbox_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OpenUsage{}
	for rows.Next() {
		var o OpenUsage
		var start int64
		if err := rows.Scan(&o.SandboxID, &o.UserID, &o.NodeID, &start); err != nil {
			return nil, err
		}
		o.Start = time.Unix(start, 0).UTC()
		out = append(out, o)
	}
	return out, rows.Err()
}

func (s *Store) CheckpointUsage(ctx context.Context, now time.Time, billable func(SandboxRecord) bool) error {
	recs, err := s.ListSandboxes(ctx, "")
	if err != nil {
		return err
	}
	open, err := s.OpenUsage(ctx)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	live := map[string]bool{}
	for _, rec := range recs {
		if rec.State == api.SandboxRunning && billable(rec) {
			live[rec.ID] = true
		}
	}
	for _, o := range open {
		if err := closeUsageTx(ctx, tx, o.SandboxID, now); err != nil {
			return err
		}
	}
	for id := range live {
		if err := syncUsageTx(ctx, tx, id, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) CloseNodeUsage(ctx context.Context, nodeID string, now time.Time) error {
	open, err := s.OpenUsage(ctx)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, o := range open {
		if o.NodeID != nodeID {
			continue
		}
		if err := closeUsageTx(ctx, tx, o.SandboxID, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const BillingUsageFloorKey = "billing_usage_floor"

func (s *Store) SetBillingUsageFloor(ctx context.Context, billing bool) error {
	if !billing {
		return s.DeleteSetting(ctx, BillingUsageFloorKey)
	}
	if floor, err := s.Setting(ctx, BillingUsageFloorKey); err != nil || floor != "" {
		return err
	}
	var top int64
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM usage_segments`).Scan(&top); err != nil {
		return err
	}
	return s.SetSetting(ctx, BillingUsageFloorKey, strconv.FormatInt(top, 10))
}

func (s *Store) billingUsageFloor(ctx context.Context) int64 {
	raw, _ := s.Setting(ctx, BillingUsageFloorKey)
	floor, _ := strconv.ParseInt(raw, 10, 64)
	return floor
}

func (s *Store) PruneUsage(ctx context.Context, before time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM usage_segments WHERE ended_at < ?`, before.Unix())
	return err
}

func (s *Store) UsageSegments(ctx context.Context, after int64, limit int) ([]UsageSegment, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, user_id, sandbox_id, size, cpus, memory_mb, disk_gb, started_at, ended_at FROM usage_segments WHERE id > ? ORDER BY id LIMIT ?`, max(after, s.billingUsageFloor(ctx)), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UsageSegment{}
	for rows.Next() {
		var seg UsageSegment
		var start, end int64
		if err := rows.Scan(&seg.ID, &seg.UserID, &seg.SandboxID, &seg.Size, &seg.CPUs, &seg.MemoryMB, &seg.DiskGB, &start, &end); err != nil {
			return nil, err
		}
		seg.Start = time.Unix(start, 0).UTC()
		seg.End = time.Unix(end, 0).UTC()
		out = append(out, seg)
	}
	return out, rows.Err()
}
