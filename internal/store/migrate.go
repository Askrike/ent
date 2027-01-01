package store

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
)

const schemaVersionKey = "schema_version"

type migration func(context.Context, *Tx) error

func execAll(statements ...string) migration {
	return func(ctx context.Context, tx *Tx) error {
		for _, script := range statements {
			for _, stmt := range tx.db.ddl(script) {
				if _, err := tx.ExecContext(ctx, stmt); err != nil {
					return err
				}
			}
		}
		return nil
	}
}

var migrations = []migration{
	execAll(
		`ALTER TABLE users ADD COLUMN timezone TEXT NOT NULL DEFAULT ''`,
		jobsSchema,
		`CREATE INDEX jobs_ready ON jobs(run_at)`,
	),
	execAll(
		`CREATE TABLE session_parents (
	sandbox_id TEXT NOT NULL,
	session_id TEXT NOT NULL,
	parent_sandbox_id TEXT NOT NULL,
	parent_session_id TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	PRIMARY KEY (sandbox_id, session_id)
)`,
	),
	execAll(`ALTER TABLE session_reads ADD COLUMN opened_at_ms INTEGER NOT NULL DEFAULT 0`),
	execAll(append([]string{
		`DROP TABLE IF EXISTS trigger_runs`,
		`DROP TABLE IF EXISTS triggers`,
		`ALTER TABLE users ADD COLUMN automation_paused INTEGER NOT NULL DEFAULT 0`,
	}, routinesSchema...)...),
	execAll(
		`ALTER TABLE runs ADD COLUMN attempt INTEGER NOT NULL DEFAULT 1`,
		`ALTER TABLE runs ADD COLUMN tries INTEGER NOT NULL DEFAULT 1`,
		`ALTER TABLE runs ADD COLUMN first_run_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE runs ADD COLUMN prev_run_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE runs ADD COLUMN next_run_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE runs ADD COLUMN retry_at INTEGER`,
	),
	execAll(
		`ALTER TABLE routines ADD COLUMN title TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE claude_sessions ADD COLUMN turn_text TEXT NOT NULL DEFAULT ''`,
	),
	execAll(`UPDATE users SET timezone = '' WHERE timezone IN ('` + strings.Join(universalTimezones, "', '") + `')`),
	execAll(`UPDATE routines SET status = 'active', status_reason = '' WHERE status = 'done' AND NOT EXISTS (SELECT 1 FROM routine_triggers WHERE routine_id = routines.id)`),
	execAll(loginRequestsSchema),
	execAll(`ALTER TABLE runs ADD COLUMN answer_until INTEGER`),
	execAll(
		`ALTER TABLE sandboxes ADD COLUMN forked_from_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE sandboxes ADD COLUMN forked_from_name TEXT NOT NULL DEFAULT ''`,
	),
	execAll(
		`DELETE FROM device_codes`,
		`ALTER TABLE device_codes ADD COLUMN user_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE api_tokens ADD COLUMN expires_at INTEGER`,
		`ALTER TABLE routine_triggers ADD COLUMN signing_secret TEXT NOT NULL DEFAULT ''`,
	),
	execAll(
		`ALTER TABLE sandboxes ADD COLUMN auto_stop INTEGER`,
		`ALTER TABLE sandboxes ADD COLUMN stopped_at INTEGER`,
		`ALTER TABLE sandboxes ADD COLUMN stop_reason TEXT NOT NULL DEFAULT ''`,
		`UPDATE sandboxes SET stopped_at = CAST(strftime('%s', 'now') AS INTEGER) WHERE state = 'stopped'`,
	),
	execAll(usageSchema),
	execAll(adminSchema...),
	execAll(backfillSignups),
	execAll(oauthSchema...),
	execAll(`ALTER TABLE claude_sessions ADD COLUMN subagent_model TEXT NOT NULL DEFAULT ''`),
	execAll(`ALTER TABLE sandboxes ADD COLUMN active_at INTEGER`),
	execAll(tokenScopesSchema...),
	execAll(`ALTER TABLE sandboxes ADD COLUMN clean INTEGER NOT NULL DEFAULT 0`),
	execAll(tokenPermissionsSchema...),
	execAll(
		`ALTER TABLE messages ADD COLUMN interrupt_turn TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE claude_sessions ADD COLUMN paused INTEGER NOT NULL DEFAULT 0`,
	),
	execAll(
		`ALTER TABLE ports ADD COLUMN tcp_port INTEGER NOT NULL DEFAULT 0`,
		`CREATE UNIQUE INDEX ports_tcp_port ON ports(tcp_port) WHERE tcp_port > 0`,
	),
	execAll(
		`ALTER TABLE claude_sessions ADD COLUMN claude_user_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE claude_sessions ADD COLUMN started_by TEXT NOT NULL DEFAULT ''`,
	),
}

func schemaVersion(ctx context.Context, db *DB) (int, error) {
	var raw string
	err := db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, schemaVersionKey).Scan(&raw)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(raw)
}

func migrate(ctx context.Context, db *DB, steps []migration) error {
	current, err := schemaVersion(ctx, db)
	if err != nil {
		return err
	}
	if current > len(steps) {
		return fmt.Errorf("database schema version %d is newer than this build (%d)", current, len(steps))
	}
	for i := current; i < len(steps); i++ {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if err := steps[i](ctx, tx); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, schemaVersionKey, strconv.Itoa(i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
