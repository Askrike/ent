package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/api"
)

type RoutineRecord struct {
	ID             string
	UserID         string
	Owner          string
	Name           string
	Title          string
	Prompt         string
	Status         api.RoutineStatus
	StatusReason   string
	Action         api.RoutineAction
	SessionID      string
	Place          api.Place
	SessionOpts    api.SessionOpts
	Consult        bool
	Policy         api.Policy
	Timezone       string
	CreatedBy      string
	CreatedIn      string
	CreatedSandbox string
	Failures       int
	ExpiresAt      *time.Time
	Version        int
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type TriggerSpec struct {
	At     *time.Time `json:"at,omitempty"`
	Cron   string     `json:"cron,omitempty"`
	Every  string     `json:"every,omitempty"`
	Repo   string     `json:"repo,omitempty"`
	Events []string   `json:"events,omitempty"`
	Branch string     `json:"branch,omitempty"`
}

func (a TriggerSpec) Same(b TriggerSpec) bool {
	sameAt := a.At == nil && b.At == nil || a.At != nil && b.At != nil && a.At.Equal(*b.At)
	return sameAt && a.Cron == b.Cron && a.Every == b.Every && strings.EqualFold(a.Repo, b.Repo) && slices.Equal(a.Events, b.Events) && a.Branch == b.Branch
}

type TriggerRecord struct {
	ID         string
	RoutineID  string
	Kind       api.TriggerKind
	Spec       TriggerSpec
	SecretHash string
	Signing    string
	NextFireAt *time.Time
	LastFireAt *time.Time
	Enabled    bool
}

const routineCols = `r.id, r.user_id, COALESCE(u.login, ''), r.name, r.title, r.prompt, r.status, r.status_reason, r.action, COALESCE(r.session_id, ''), r.place, r.session_opts, r.consult, r.policy, r.timezone, r.created_by, r.created_in, r.created_sandbox, r.failures, r.expires_at, r.version, r.created_at, r.updated_at`

const routineFrom = ` FROM routines r LEFT JOIN users u ON u.id = r.user_id`

func scanRoutine(row interface{ Scan(...any) error }) (RoutineRecord, error) {
	var r RoutineRecord
	var status, action, place, opts, policy string
	var consult int
	var expires sql.NullInt64
	var created, updated int64
	err := row.Scan(&r.ID, &r.UserID, &r.Owner, &r.Name, &r.Title, &r.Prompt, &status, &r.StatusReason, &action, &r.SessionID, &place, &opts, &consult, &policy, &r.Timezone, &r.CreatedBy, &r.CreatedIn, &r.CreatedSandbox, &r.Failures, &expires, &r.Version, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	r.Status, r.Action, r.Consult = api.RoutineStatus(status), api.RoutineAction(action), consult == 1
	json.Unmarshal([]byte(place), &r.Place)
	json.Unmarshal([]byte(opts), &r.SessionOpts)
	json.Unmarshal([]byte(policy), &r.Policy)
	r.ExpiresAt = fromUnix(expires)
	r.CreatedAt, r.UpdatedAt = time.Unix(created, 0).UTC(), time.Unix(updated, 0).UTC()
	return r, nil
}

func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func (s *Store) Routine(ctx context.Context, id string) (RoutineRecord, error) {
	return scanRoutine(s.db.QueryRowContext(ctx, `SELECT `+routineCols+routineFrom+` WHERE r.id = ?`, id))
}

func (s *Store) RoutineByName(ctx context.Context, userID, name string) (RoutineRecord, error) {
	return scanRoutine(s.db.QueryRowContext(ctx, `SELECT `+routineCols+routineFrom+` WHERE r.user_id = ? AND r.name = ?`, userID, name))
}

func (s *Store) Routines(ctx context.Context, where string, args ...any) ([]RoutineRecord, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+routineCols+routineFrom+` `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RoutineRecord
	for rows.Next() {
		r, err := scanRoutine(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) UserRoutines(ctx context.Context, userID string) ([]RoutineRecord, error) {
	if userID == "" {
		return s.Routines(ctx, `ORDER BY r.created_at DESC, r.rowid DESC`)
	}
	return s.Routines(ctx, `WHERE r.user_id = ? ORDER BY r.created_at DESC, r.rowid DESC`, userID)
}

func (s *Store) RoutineNameTaken(ctx context.Context, userID, name, exceptID string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM routines WHERE user_id = ? AND name = ? AND id <> ?`, userID, name, exceptID).Scan(&n)
	return n > 0, err
}

func (s *Store) CountRoutines(ctx context.Context, where string, args ...any) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM routines r `+where, args...).Scan(&n)
	return n, err
}

func insertTrigger(ctx context.Context, tx execer, secrets *Secrets, t TriggerRecord) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO routine_triggers (id, routine_id, kind, spec, secret_hash, signing_secret, next_fire_at, last_fire_at, enabled) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.RoutineID, string(t.Kind), jsonText(t.Spec), t.SecretHash, sealOptional(secrets, t.Signing), nullableMilli(t.NextFireAt), nullableMilli(t.LastFireAt), flag(t.Enabled))
	return err
}

func nullableMilli(t *time.Time) any {
	if t == nil || t.IsZero() {
		return nil
	}
	return t.UnixMilli()
}

func fromMilli(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.UnixMilli(v.Int64).UTC()
	return &t
}

func (s *Store) CreateRoutine(ctx context.Context, r RoutineRecord, triggers []TriggerRecord) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC()
	if r.CreatedAt.IsZero() {
		r.CreatedAt = now
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO routines (id, user_id, name, title, prompt, status, status_reason, action, session_id, place, session_opts, consult, policy, timezone, created_by, created_in, created_sandbox, expires_at, version, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?)`,
		r.ID, r.UserID, r.Name, r.Title, r.Prompt, string(r.Status), r.StatusReason, string(r.Action), nullableString(r.SessionID), jsonText(r.Place), jsonText(r.SessionOpts), flag(r.Consult), jsonText(r.Policy), r.Timezone, r.CreatedBy, r.CreatedIn, r.CreatedSandbox, nullableTime(r.ExpiresAt), r.CreatedAt.Unix(), now.Unix())
	if err != nil {
		return err
	}
	for _, t := range triggers {
		t.RoutineID = r.ID
		if err := insertTrigger(ctx, tx, s.secrets, t); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) UpdateRoutine(ctx context.Context, r RoutineRecord, triggers []TriggerRecord) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE routines SET name = ?, title = ?, prompt = ?, status = ?, status_reason = ?, action = ?, session_id = ?, place = ?, session_opts = ?, consult = ?, policy = ?, timezone = ?, expires_at = ?, failures = ?, version = version + 1, updated_at = ? WHERE id = ?`,
		r.Name, r.Title, r.Prompt, string(r.Status), r.StatusReason, string(r.Action), nullableString(r.SessionID), jsonText(r.Place), jsonText(r.SessionOpts), flag(r.Consult), jsonText(r.Policy), r.Timezone, nullableTime(r.ExpiresAt), r.Failures, time.Now().Unix(), r.ID)
	if err := affected(res, err); err != nil {
		return err
	}
	if triggers != nil {
		keep := map[string]bool{}
		for _, t := range triggers {
			keep[t.ID] = true
		}
		existing, err := routineTriggers(ctx, tx, s.secrets, r.ID)
		if err != nil {
			return err
		}
		for _, old := range existing {
			if !keep[old.ID] {
				if _, err := tx.ExecContext(ctx, `DELETE FROM routine_triggers WHERE id = ?`, old.ID); err != nil {
					return err
				}
			}
		}
		for _, t := range triggers {
			t.RoutineID = r.ID
			if _, err := tx.ExecContext(ctx, `DELETE FROM routine_triggers WHERE id = ?`, t.ID); err != nil {
				return err
			}
			if err := insertTrigger(ctx, tx, s.secrets, t); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func (s *Store) SetRoutineStatus(ctx context.Context, id string, status api.RoutineStatus, reason string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE routines SET status = ?, status_reason = ?, updated_at = ? WHERE id = ?`, string(status), reason, time.Now().Unix(), id)
	return affected(res, err)
}

func (s *Store) DeleteRoutine(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE messages SET status = 'cancelled', error = 'the routine was deleted' WHERE status = 'pending' AND run_id IN (SELECT id FROM runs WHERE routine_id = ?)`, id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM routines WHERE id = ?`, id)
	if err := affected(res, err); err != nil {
		return err
	}
	return tx.Commit()
}

const triggerCols = `id, routine_id, kind, spec, secret_hash, signing_secret, next_fire_at, last_fire_at, enabled`

func scanTrigger(secrets *Secrets, row interface{ Scan(...any) error }) (TriggerRecord, error) {
	var t TriggerRecord
	var kind, spec string
	var next, last sql.NullInt64
	var enabled int
	err := row.Scan(&t.ID, &t.RoutineID, &kind, &spec, &t.SecretHash, &t.Signing, &next, &last, &enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	t.Kind, t.Enabled = api.TriggerKind(kind), enabled == 1
	json.Unmarshal([]byte(spec), &t.Spec)
	t.NextFireAt, t.LastFireAt = fromMilli(next), fromMilli(last)
	if err != nil {
		return t, err
	}
	t.Signing, err = secrets.OpenString(t.Signing)
	return t, err
}

func sealOptional(secrets *Secrets, v string) string {
	if v == "" {
		return ""
	}
	return secrets.SealString(v)
}

func routineTriggers(ctx context.Context, q queryer, secrets *Secrets, routineID string) ([]TriggerRecord, error) {
	return queryTriggers(ctx, q, secrets, `WHERE routine_id = ? ORDER BY rowid`, routineID)
}

func queryTriggers(ctx context.Context, q queryer, secrets *Secrets, where string, args ...any) ([]TriggerRecord, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+triggerCols+` FROM routine_triggers `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TriggerRecord
	for rows.Next() {
		t, err := scanTrigger(secrets, rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) RoutineTriggers(ctx context.Context, routineID string) ([]TriggerRecord, error) {
	return routineTriggers(ctx, s.db, s.secrets, routineID)
}

func (s *Store) Trigger(ctx context.Context, id string) (TriggerRecord, error) {
	return scanTrigger(s.secrets, s.db.QueryRowContext(ctx, `SELECT `+triggerCols+` FROM routine_triggers WHERE id = ?`, id))
}

func (s *Store) TriggersOfKind(ctx context.Context, kind api.TriggerKind) ([]TriggerRecord, error) {
	return queryTriggers(ctx, s.db, s.secrets, `WHERE kind = ? AND enabled = 1`, string(kind))
}

func (s *Store) TriggerBySecret(ctx context.Context, hash string) (TriggerRecord, error) {
	return scanTrigger(s.secrets, s.db.QueryRowContext(ctx, `SELECT `+triggerCols+` FROM routine_triggers WHERE secret_hash = ? AND secret_hash <> ''`, hash))
}

func (s *Store) DueTriggers(ctx context.Context, now time.Time, limit int) ([]TriggerRecord, error) {
	return queryTriggers(ctx, s.db, s.secrets, `WHERE enabled = 1 AND next_fire_at IS NOT NULL AND next_fire_at <= ? ORDER BY next_fire_at LIMIT ?`, now.UnixMilli(), limit)
}

func (s *Store) NextTriggerAt(ctx context.Context) (*time.Time, error) {
	var next sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT MIN(next_fire_at) FROM routine_triggers WHERE enabled = 1 AND next_fire_at IS NOT NULL`).Scan(&next)
	return fromMilli(next), err
}

func (s *Store) StuckTriggers(ctx context.Context, before time.Time) ([]TriggerRecord, error) {
	return queryTriggers(ctx, s.db, s.secrets, `WHERE enabled = 1 AND next_fire_at IS NOT NULL AND next_fire_at < ?`, before.UnixMilli())
}

func (s *Store) SetTriggerNext(ctx context.Context, id string, next *time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE routine_triggers SET next_fire_at = ? WHERE id = ?`, nullableMilli(next), id)
	return err
}

func (s *Store) SetTriggerSecret(ctx context.Context, id, hash string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE routine_triggers SET secret_hash = ? WHERE id = ?`, hash, id)
	return affected(res, err)
}

func (s *Store) SetTriggerSigning(ctx context.Context, id, secret string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE routine_triggers SET signing_secret = ? WHERE id = ?`, sealOptional(s.secrets, secret), id)
	return affected(res, err)
}

func (s *Store) AutomationPaused(ctx context.Context, userID string) (bool, error) {
	var v int
	err := s.db.QueryRowContext(ctx, `SELECT automation_paused FROM users WHERE id = ?`, userID).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return v == 1, err
}

func (s *Store) SetAutomationPaused(ctx context.Context, userID string, paused bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET automation_paused = ? WHERE id = ?`, flag(paused), userID)
	return err
}

const userRoutineIDs = `SELECT id FROM routines WHERE ? = '' OR user_id = ?`

func (s *Store) UserRoutineTriggers(ctx context.Context, userID string) (map[string][]TriggerRecord, error) {
	triggers, err := queryTriggers(ctx, s.db, s.secrets, `WHERE routine_id IN (`+userRoutineIDs+`) ORDER BY rowid`, userID, userID)
	if err != nil {
		return nil, err
	}
	byRoutine := make(map[string][]TriggerRecord)
	for _, t := range triggers {
		byRoutine[t.RoutineID] = append(byRoutine[t.RoutineID], t)
	}
	return byRoutine, nil
}
