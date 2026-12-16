package store

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/api"
)

const (
	AuditPageMax  = 200
	auditKeepRows = 200000
	auditMaxAge   = 2 * 365 * 24 * time.Hour
)

type AuditQuery struct {
	Actor  string
	Action string
	Target string
	Since  *time.Time
	Until  *time.Time
	Before int64
	Limit  int
}

func (s *Store) RecordAudit(ctx context.Context, e api.AuditEntry) error {
	details := ""
	if len(e.Details) > 0 {
		raw, err := json.Marshal(e.Details)
		if err != nil {
			return err
		}
		details = clip(string(raw), 4000)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO audit_log (at, actor_id, actor_login, action, target_kind, target_id, target_label, details) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		e.At.Unix(), e.ActorID, e.ActorLogin, e.Action, e.TargetKind, e.TargetID, clip(e.TargetLabel, 200), details)
	return err
}

func (s *Store) PruneAudit(ctx context.Context, now time.Time) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM audit_log WHERE at < ?`, now.Add(-auditMaxAge).Unix()); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM audit_log WHERE id <= (SELECT id FROM audit_log ORDER BY id DESC LIMIT 1 OFFSET ?)`, auditKeepRows)
	return err
}

func (s *Store) Audit(ctx context.Context, q AuditQuery) ([]api.AuditEntry, error) {
	if q.Limit <= 0 || q.Limit > AuditPageMax {
		q.Limit = AuditPageMax
	}
	var conds []string
	var args []any
	if actor := strings.TrimPrefix(strings.TrimSpace(q.Actor), "@"); actor != "" {
		conds = append(conds, `(actor_id = ? OR lower(actor_login) = lower(?))`)
		args = append(args, actor, actor)
	}
	if action := strings.TrimSpace(q.Action); action != "" {
		if strings.HasSuffix(action, ".") {
			conds = append(conds, `action LIKE ? ESCAPE '\'`)
			args = append(args, escapeLike(action)+"%")
		} else {
			conds = append(conds, `action = ?`)
			args = append(args, action)
		}
	}
	if target := strings.TrimPrefix(strings.TrimSpace(q.Target), "@"); target != "" {
		conds = append(conds, `(target_id = ? OR lower(target_label) LIKE lower(?) ESCAPE '\')`)
		args = append(args, target, "%"+escapeLike(target)+"%")
	}
	if q.Since != nil {
		conds = append(conds, `at >= ?`)
		args = append(args, q.Since.Unix())
	}
	if q.Until != nil {
		conds = append(conds, `at < ?`)
		args = append(args, q.Until.Unix())
	}
	if q.Before > 0 {
		conds = append(conds, `id < ?`)
		args = append(args, q.Before)
	}
	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, at, actor_id, actor_login, action, target_kind, target_id, target_label, details FROM audit_log`+where+` ORDER BY id DESC LIMIT ?`, append(args, q.Limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.AuditEntry{}
	for rows.Next() {
		var e api.AuditEntry
		var at int64
		var details string
		if err := rows.Scan(&e.ID, &at, &e.ActorID, &e.ActorLogin, &e.Action, &e.TargetKind, &e.TargetID, &e.TargetLabel, &details); err != nil {
			return nil, err
		}
		e.At = time.Unix(at, 0).UTC()
		if details != "" {
			json.Unmarshal([]byte(details), &e.Details)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) AuditActions(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT action FROM audit_log ORDER BY action`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
