package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Askrike/ent/internal/api"
)

const templatesSchema = `
CREATE TABLE IF NOT EXISTS templates (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL,
	name TEXT NOT NULL,
	sandbox_id TEXT NOT NULL DEFAULT '',
	version INTEGER NOT NULL DEFAULT 0,
	source_id TEXT NOT NULL DEFAULT '',
	setup TEXT NOT NULL DEFAULT '',
	pending_id TEXT NOT NULL DEFAULT '',
	pending_source_id TEXT NOT NULL DEFAULT '',
	pending_setup TEXT NOT NULL DEFAULT '',
	error TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL,
	UNIQUE (user_id, name)
);
`

var ErrTemplateBusy = errors.New("template is being saved")

type TemplateRecord struct {
	api.Template
	SandboxID       string
	PendingID       string
	PendingSourceID string
	PendingSetup    string
}

const templateCols = `t.id, t.user_id, COALESCE(u.login, ''), t.name, t.sandbox_id, t.version, t.source_id, COALESCE(src.name, ''), t.setup, t.pending_id, t.pending_source_id, t.pending_setup, t.error, t.created_at, t.updated_at, COALESCE(b.node_id, ''), COALESCE(n.name, ''), COALESCE(b.size, ''), COALESCE(b.cpus, 0), COALESCE(b.memory_mb, 0), COALESCE(b.disk_gb, 0), COALESCE(b.clean, 0)`

const templateFrom = ` FROM templates t LEFT JOIN users u ON u.id = t.user_id LEFT JOIN sandboxes src ON src.id = t.source_id LEFT JOIN sandboxes b ON b.id = CASE WHEN t.sandbox_id != '' THEN t.sandbox_id ELSE t.pending_id END LEFT JOIN nodes n ON n.id = b.node_id`

func scanTemplate(row interface{ Scan(...any) error }) (TemplateRecord, error) {
	var t TemplateRecord
	var created, updated int64
	var clean int
	err := row.Scan(&t.ID, &t.UserID, &t.Owner, &t.Name, &t.SandboxID, &t.Version, &t.SourceID, &t.SourceName, &t.Setup, &t.PendingID, &t.PendingSourceID, &t.PendingSetup, &t.Error, &created, &updated, &t.NodeID, &t.NodeName, &t.Size, &t.CPUs, &t.MemoryMB, &t.DiskGB, &clean)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	if err != nil {
		return t, err
	}
	t.CreatedAt = time.Unix(created, 0).UTC()
	t.UpdatedAt = time.Unix(updated, 0).UTC()
	t.Clean = clean == 1
	switch {
	case t.PendingID != "":
		t.State = api.TemplateSaving
	case t.Version > 0:
		t.State = api.TemplateReady
	default:
		t.State = api.TemplateFailed
	}
	return t, nil
}

func (s *Store) CreateTemplate(ctx context.Context, t TemplateRecord) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO templates (id, user_id, name, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		t.ID, t.UserID, t.Name, unix(t.CreatedAt), unix(t.CreatedAt))
	if err != nil && isUniqueViolation(err, "templates", "") {
		return ErrNameTaken
	}
	return err
}

func (s *Store) Template(ctx context.Context, id string) (TemplateRecord, error) {
	return scanTemplate(s.db.QueryRowContext(ctx, `SELECT `+templateCols+templateFrom+` WHERE t.id = ?`, id))
}

func (s *Store) TemplateByName(ctx context.Context, userID, name string) (TemplateRecord, error) {
	return scanTemplate(s.db.QueryRowContext(ctx, `SELECT `+templateCols+templateFrom+` WHERE t.user_id = ? AND t.name = ?`, userID, name))
}

func (s *Store) ListTemplates(ctx context.Context, userID string) ([]TemplateRecord, error) {
	q := `SELECT ` + templateCols + templateFrom
	args := []any{}
	if userID != "" {
		q += ` WHERE t.user_id = ?`
		args = append(args, userID)
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY t.name, t.user_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TemplateRecord{}
	for rows.Next() {
		t, err := scanTemplate(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) BeginTemplateSave(ctx context.Context, id, pendingID, sourceID, setup string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE templates SET pending_id = ?, pending_source_id = ?, pending_setup = ?, error = '', updated_at = ? WHERE id = ? AND pending_id = ''`,
		pendingID, sourceID, setup, time.Now().Unix(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrTemplateBusy
	}
	return nil
}

func (s *Store) CommitTemplateSave(ctx context.Context, id, pendingID string) (previous string, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, `SELECT sandbox_id FROM templates WHERE id = ? AND pending_id = ?`, id, pendingID).Scan(&previous)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE templates SET sandbox_id = pending_id, version = version + 1, source_id = pending_source_id, setup = pending_setup, pending_id = '', pending_source_id = '', pending_setup = '', error = '', updated_at = ? WHERE id = ?`, time.Now().Unix(), id); err != nil {
		return "", err
	}
	return previous, tx.Commit()
}

func (s *Store) FailTemplateSave(ctx context.Context, id, pendingID, msg string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE templates SET pending_id = '', pending_source_id = '', pending_setup = '', error = ?, updated_at = ? WHERE id = ? AND pending_id = ?`,
		msg, time.Now().Unix(), id, pendingID)
	return affected(res, err)
}

func (s *Store) DeleteTemplate(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM templates WHERE id = ?`, id)
	return affected(res, err)
}

func (s *Store) TemplateRoutines(ctx context.Context, templateID string) ([]string, error) {
	kind, template := `json_extract(place, '$.kind')`, `json_extract(place, '$.template')`
	if s.db.Dialect() == Postgres {
		kind, template = `(place::jsonb ->> 'kind')`, `(place::jsonb ->> 'template')`
	}
	rows, err := s.db.QueryContext(ctx, `SELECT name FROM routines WHERE action = 'start' AND `+kind+` = 'template' AND `+template+` = ? ORDER BY name`, templateID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

func (s *Store) ClaimSandboxSetup(ctx context.Context, id string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE sandboxes SET setup_state = ? WHERE id = ? AND setup_state = ?`, string(api.SetupRunning), id, string(api.SetupPending))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Store) FinishSandboxSetup(ctx context.Context, id string, state api.SetupState, log string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sandboxes SET setup_state = ?, setup_log = ? WHERE id = ?`, string(state), log, id)
	return err
}

func (s *Store) FailInterruptedSetups(ctx context.Context, msg string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sandboxes SET setup_state = ?, setup_log = CASE WHEN setup_log = '' THEN ? ELSE setup_log || ? END WHERE setup_state = ?`,
		string(api.SetupFailed), msg, "\n"+msg, string(api.SetupRunning))
	return err
}
