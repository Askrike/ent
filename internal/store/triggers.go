package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
)

const triggersSchema = `
CREATE TABLE IF NOT EXISTS triggers (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL,
	name TEXT NOT NULL,
	source TEXT NOT NULL,
	token_hash TEXT NOT NULL UNIQUE,
	target TEXT NOT NULL,
	sandbox_id TEXT NOT NULL,
	prompt TEXT NOT NULL,
	cwd TEXT NOT NULL DEFAULT '',
	model TEXT NOT NULL DEFAULT '',
	cleanup TEXT NOT NULL,
	concurrency TEXT NOT NULL,
	enabled INTEGER NOT NULL DEFAULT 1,
	created_at INTEGER NOT NULL,
	last_run_at INTEGER,
	UNIQUE (user_id, name)
);
CREATE TABLE IF NOT EXISTS trigger_runs (
	id TEXT PRIMARY KEY,
	trigger_id TEXT NOT NULL,
	sandbox_id TEXT NOT NULL DEFAULT '',
	sandbox_name TEXT NOT NULL DEFAULT '',
	session_id TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL,
	outcome TEXT NOT NULL DEFAULT 'unknown',
	summary TEXT NOT NULL DEFAULT '',
	error TEXT NOT NULL DEFAULT '',
	event TEXT NOT NULL DEFAULT '',
	payload TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	finished_at INTEGER
);
CREATE INDEX IF NOT EXISTS trigger_runs_by_trigger ON trigger_runs (trigger_id, created_at);
`

const TriggerPayloadLimit = 64 << 10

const triggerCols = `t.id, t.user_id, COALESCE(u.login, ''), t.name, t.source, t.target, t.sandbox_id, COALESCE(s.name, ''), t.template_id, COALESCE(tp.name, ''), t.prompt, t.cwd, t.model, t.cleanup, t.concurrency, t.max_runs_per_day, t.enabled, t.created_at, t.last_run_at`

const triggerFrom = ` FROM triggers t LEFT JOIN users u ON u.id = t.user_id LEFT JOIN sandboxes s ON s.id = t.sandbox_id LEFT JOIN templates tp ON tp.id = t.template_id`

func scanTrigger(row interface{ Scan(...any) error }) (api.Trigger, error) {
	var t api.Trigger
	var enabled int
	var created int64
	var last sql.NullInt64
	err := row.Scan(&t.ID, &t.UserID, &t.Owner, &t.Name, &t.Source, &t.Target, &t.SandboxID, &t.SandboxName, &t.TemplateID, &t.TemplateName, &t.Prompt, &t.Cwd, &t.Model, &t.Cleanup, &t.Concurrency, &t.MaxRunsPerDay, &enabled, &created, &last)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	t.Enabled = enabled == 1
	t.CreatedAt = time.Unix(created, 0).UTC()
	t.LastRunAt = fromUnix(last)
	return t, err
}

func flag(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *Store) CreateTrigger(ctx context.Context, t api.Trigger, tokenHash string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO triggers (id, user_id, name, source, token_hash, target, sandbox_id, template_id, prompt, cwd, model, cleanup, concurrency, max_runs_per_day, enabled, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.UserID, t.Name, t.Source, tokenHash, t.Target, t.SandboxID, t.TemplateID, t.Prompt, t.Cwd, t.Model, t.Cleanup, t.Concurrency, t.MaxRunsPerDay, flag(t.Enabled), unix(t.CreatedAt))
	return err
}

func (s *Store) Trigger(ctx context.Context, id string) (api.Trigger, error) {
	return scanTrigger(s.db.QueryRowContext(ctx, `SELECT `+triggerCols+triggerFrom+` WHERE t.id = ?`, id))
}

func (s *Store) TriggerByName(ctx context.Context, userID, name string) (api.Trigger, error) {
	return scanTrigger(s.db.QueryRowContext(ctx, `SELECT `+triggerCols+triggerFrom+` WHERE t.user_id = ? AND t.name = ?`, userID, name))
}

func (s *Store) TriggerByTokenHash(ctx context.Context, hash string) (api.Trigger, error) {
	return scanTrigger(s.db.QueryRowContext(ctx, `SELECT `+triggerCols+triggerFrom+` WHERE t.token_hash = ?`, hash))
}

func (s *Store) TriggerNameTaken(ctx context.Context, userID, name, exceptID string) (bool, error) {
	var c int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM triggers WHERE user_id = ? AND name = ? AND id != ?`, userID, name, exceptID).Scan(&c)
	return c > 0, err
}

func (s *Store) ListTriggers(ctx context.Context, userID string) ([]api.Trigger, error) {
	q := `SELECT ` + triggerCols + triggerFrom
	args := []any{}
	if userID != "" {
		q += ` WHERE t.user_id = ?`
		args = append(args, userID)
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY t.name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.Trigger{}
	for rows.Next() {
		t, err := scanTrigger(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) UpdateTrigger(ctx context.Context, t api.Trigger) error {
	res, err := s.db.ExecContext(ctx, `UPDATE triggers SET name = ?, prompt = ?, cwd = ?, model = ?, cleanup = ?, concurrency = ?, max_runs_per_day = ?, enabled = ? WHERE id = ?`,
		t.Name, t.Prompt, t.Cwd, t.Model, t.Cleanup, t.Concurrency, t.MaxRunsPerDay, flag(t.Enabled), t.ID)
	return affected(res, err)
}

func (s *Store) SetTriggerToken(ctx context.Context, id, tokenHash string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE triggers SET token_hash = ? WHERE id = ?`, tokenHash, id)
	return affected(res, err)
}

func (s *Store) DeleteTrigger(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM trigger_runs WHERE trigger_id = ?`, id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM triggers WHERE id = ?`, id)
	if err := affected(res, err); err != nil {
		return err
	}
	return tx.Commit()
}

func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

type TriggerRunRecord struct {
	api.TriggerRun
	UserID  string
	Payload string
}

const runCols = `r.id, r.trigger_id, COALESCE(t.name, ''), COALESCE(t.user_id, ''), r.sandbox_id, r.sandbox_name, r.template_version, r.session_id, r.status, r.outcome, r.summary, r.error, r.event, r.payload, r.created_at, r.finished_at`

const runFrom = ` FROM trigger_runs r LEFT JOIN triggers t ON t.id = r.trigger_id`

func scanRun(row interface{ Scan(...any) error }) (TriggerRunRecord, error) {
	var r TriggerRunRecord
	var status, outcome string
	var created int64
	var finished sql.NullInt64
	err := row.Scan(&r.ID, &r.TriggerID, &r.TriggerName, &r.UserID, &r.SandboxID, &r.SandboxName, &r.TemplateVersion, &r.SessionID, &status, &outcome, &r.Summary, &r.Error, &r.Event, &r.Payload, &created, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	r.Status = api.TriggerRunStatus(status)
	r.Outcome = api.TriggerOutcome(outcome)
	r.CreatedAt = time.Unix(created, 0).UTC()
	r.FinishedAt = fromUnix(finished)
	return r, err
}

func (s *Store) CreateTriggerRun(ctx context.Context, r TriggerRunRecord) error {
	if len(r.Payload) > TriggerPayloadLimit {
		r.Payload = strings.ToValidUTF8(r.Payload[:TriggerPayloadLimit], "")
	}
	if r.Outcome == "" {
		r.Outcome = api.TriggerOutcomeUnknown
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO trigger_runs (id, trigger_id, sandbox_id, sandbox_name, session_id, status, outcome, summary, error, event, payload, created_at, finished_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.TriggerID, r.SandboxID, r.SandboxName, r.SessionID, string(r.Status), string(r.Outcome), r.Summary, r.Error, r.Event, r.Payload, unix(r.CreatedAt), nullableTime(r.FinishedAt)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE triggers SET last_run_at = ? WHERE id = ?`, unix(r.CreatedAt), r.TriggerID); err != nil {
		return err
	}
	return tx.Commit()
}

func nullableTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return unix(*t)
}

func (s *Store) PruneTriggerRuns(ctx context.Context, triggerID string, keep int) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM trigger_runs WHERE trigger_id = ? AND finished_at IS NOT NULL AND id NOT IN (SELECT id FROM trigger_runs WHERE trigger_id = ? ORDER BY created_at DESC LIMIT ?)`, triggerID, triggerID, keep)
	return err
}

func (s *Store) UpdateTriggerRun(ctx context.Context, r api.TriggerRun) error {
	res, err := s.db.ExecContext(ctx, `UPDATE trigger_runs SET sandbox_id = ?, sandbox_name = ?, template_version = ?, session_id = ?, status = ?, error = ?, finished_at = ? WHERE id = ?`,
		r.SandboxID, r.SandboxName, r.TemplateVersion, r.SessionID, string(r.Status), r.Error, nullableTime(r.FinishedAt), r.ID)
	return affected(res, err)
}

func (s *Store) SetTriggerRunOutcome(ctx context.Context, id string, outcome api.TriggerOutcome, summary string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE trigger_runs SET outcome = ?, summary = ? WHERE id = ?`, string(outcome), summary, id)
	return affected(res, err)
}

func (s *Store) TriggerRun(ctx context.Context, id string) (TriggerRunRecord, error) {
	return scanRun(s.db.QueryRowContext(ctx, `SELECT `+runCols+runFrom+` WHERE r.id = ?`, id))
}

func (s *Store) queryRuns(ctx context.Context, where string, args ...any) ([]TriggerRunRecord, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+runCols+runFrom+` WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TriggerRunRecord{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) TriggerRuns(ctx context.Context, triggerID string, limit int) ([]TriggerRunRecord, error) {
	return s.queryRuns(ctx, `r.trigger_id = ? ORDER BY r.created_at DESC, r.rowid DESC LIMIT ?`, triggerID, limit)
}

func (s *Store) ActiveTriggerRuns(ctx context.Context) ([]TriggerRunRecord, error) {
	return s.queryRuns(ctx, `r.status IN ('queued', 'starting', 'running') ORDER BY r.created_at`)
}

func (s *Store) CountActiveTriggerRuns(ctx context.Context, triggerID string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM trigger_runs WHERE trigger_id = ? AND status IN ('queued', 'starting', 'running')`, triggerID).Scan(&n)
	return n, err
}

func (s *Store) TriggerRunTimesSince(ctx context.Context, triggerID string, since time.Time) ([]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT created_at FROM trigger_runs WHERE trigger_id = ? AND status != 'skipped' AND created_at >= ? ORDER BY created_at`, triggerID, unix(since))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []time.Time{}
	for rows.Next() {
		var created int64
		if err := rows.Scan(&created); err != nil {
			return nil, err
		}
		out = append(out, time.Unix(created, 0).UTC())
	}
	return out, rows.Err()
}
