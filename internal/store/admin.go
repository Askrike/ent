package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/api"
)

const (
	SignInsKept     = 50
	signInsMaxAge   = 180 * 24 * time.Hour
	UserPageMax     = 200
	userPageDefault = 50
)

type UserQuery struct {
	Search        string
	Status        api.UserStatus
	CreatedAfter  *time.Time
	CreatedBefore *time.Time
	SeenAfter     *time.Time
	SeenBefore    *time.Time
	Sort          string
	Desc          bool
	Offset        int
	Limit         int
}

var userSorts = map[string]string{
	"login":     "lower(u.login)",
	"created":   "u.created_at",
	"seen":      "COALESCE(u.last_seen_at, 0)",
	"hours":     "COALESCE(h.secs, 0)",
	"sandboxes": "COALESCE(b.total, 0)",
	"running":   "COALESCE(b.running, 0)",
}

func UserSortKnown(key string) bool {
	_, ok := userSorts[key]
	return ok
}

func (q UserQuery) normalized() UserQuery {
	if q.Limit <= 0 {
		q.Limit = userPageDefault
	}
	q.Limit = min(q.Limit, UserPageMax)
	q.Offset = max(q.Offset, 0)
	if !UserSortKnown(q.Sort) {
		q.Sort, q.Desc = "created", true
	}
	return q
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func (q UserQuery) where() (string, []any) {
	var conds []string
	var args []any
	if search := strings.TrimPrefix(strings.TrimSpace(q.Search), "@"); search != "" {
		like := "%" + escapeLike(search) + "%"
		conds = append(conds, `(lower(u.login) LIKE lower(?) ESCAPE '\' OR lower(u.name) LIKE lower(?) ESCAPE '\' OR u.id = ?)`)
		args = append(args, like, like, search)
	}
	switch q.Status {
	case api.UserSuspended:
		conds = append(conds, `u.suspended_at IS NOT NULL`)
	case api.UserInvited:
		conds = append(conds, `u.suspended_at IS NULL AND u.last_login_at IS NULL`)
	case api.UserActive:
		conds = append(conds, `u.suspended_at IS NULL AND u.last_login_at IS NOT NULL`)
	}
	for _, bound := range []struct {
		at   *time.Time
		cond string
	}{
		{q.CreatedAfter, `u.created_at >= ?`},
		{q.CreatedBefore, `u.created_at < ?`},
		{q.SeenAfter, `u.last_seen_at >= ?`},
		{q.SeenBefore, `COALESCE(u.last_seen_at, 0) < ?`},
	} {
		if bound.at != nil {
			conds = append(conds, bound.cond)
			args = append(args, bound.at.Unix())
		}
	}
	if len(conds) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

const runningSecondsSQL = `SELECT user_id, SUM(secs) AS secs FROM (
	SELECT user_id, (CASE WHEN ended_at < ?2 THEN ended_at ELSE ?2 END) - (CASE WHEN started_at > ?1 THEN started_at ELSE ?1 END) AS secs FROM usage_segments WHERE ended_at > ?1 AND started_at < ?2
	UNION ALL
	SELECT user_id, ?2 - (CASE WHEN started_at > ?1 THEN started_at ELSE ?1 END) AS secs FROM usage_open WHERE started_at < ?2
) AS spans GROUP BY user_id`

const sandboxCountsSQL = `SELECT user_id, COUNT(*) AS total, SUM(CASE WHEN state = 'running' THEN 1 ELSE 0 END) AS running FROM sandboxes WHERE template_id = '' AND state != 'deleting' GROUP BY user_id`

const openFlagsSQL = `SELECT user_id, COUNT(*) AS n FROM abuse_flags WHERE dismissed_at IS NULL GROUP BY user_id`

func (s *Store) UserPage(ctx context.Context, q UserQuery, now time.Time) ([]api.AdminUser, int, error) {
	q = q.normalized()
	where, args := q.where()
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users u`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	order := userSorts[q.Sort]
	if q.Desc {
		order += " DESC"
	}
	from := now.Add(-30 * 24 * time.Hour).Unix()
	query := `WITH h AS (` + runningSecondsSQL + `), b AS (` + sandboxCountsSQL + `), f AS (` + openFlagsSQL + `)
SELECT ` + prefixed("u.", userCols) + `, COALESCE(b.running, 0), COALESCE(b.total, 0), COALESCE(h.secs, 0), COALESCE(f.n, 0)
FROM users u LEFT JOIN h ON h.user_id = u.id LEFT JOIN b ON b.user_id = u.id LEFT JOIN f ON f.user_id = u.id` + where + ` ORDER BY ` + order + `, u.id LIMIT ? OFFSET ?`
	rows, err := s.db.QueryContext(ctx, query, append(append([]any{from, now.Unix()}, args...), q.Limit, q.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []api.AdminUser{}
	for rows.Next() {
		row, err := scanAdminUser(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, row)
	}
	return out, total, rows.Err()
}

func prefixed(prefix, cols string) string {
	parts := strings.Split(cols, ", ")
	for i, p := range parts {
		if p == "" || p[0] >= '0' && p[0] <= '9' {
			continue
		}
		if strings.HasPrefix(p, "COALESCE(") {
			parts[i] = "COALESCE(" + prefix + strings.TrimPrefix(p, "COALESCE(")
			continue
		}
		parts[i] = prefix + p
	}
	return strings.Join(parts, ", ")
}

func scanAdminUser(rows *sql.Rows) (api.AdminUser, error) {
	var row api.AdminUser
	var secs float64
	u, err := scanUser(scanWithExtra{rows, []any{&row.Running, &row.Sandboxes, &secs, &row.OpenFlags}})
	if err != nil {
		return row, err
	}
	row.User = u
	row.Status = api.StatusOf(u)
	row.RunningHours30d = secs / 3600
	return row, nil
}

type scanWithExtra struct {
	rows  *sql.Rows
	extra []any
}

func (s scanWithExtra) Scan(dest ...any) error {
	return s.rows.Scan(append(dest, s.extra...)...)
}

func (s *Store) AdminUserRow(ctx context.Context, id string, now time.Time) (api.AdminUser, error) {
	from := now.Add(-30 * 24 * time.Hour).Unix()
	rows, err := s.db.QueryContext(ctx, `WITH h AS (`+runningSecondsSQL+`), b AS (`+sandboxCountsSQL+`), f AS (`+openFlagsSQL+`)
SELECT `+prefixed("u.", userCols)+`, COALESCE(b.running, 0), COALESCE(b.total, 0), COALESCE(h.secs, 0), COALESCE(f.n, 0)
FROM users u LEFT JOIN h ON h.user_id = u.id LEFT JOIN b ON b.user_id = u.id LEFT JOIN f ON f.user_id = u.id WHERE u.id = ?3`, from, now.Unix(), id)
	if err != nil {
		return api.AdminUser{}, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return api.AdminUser{}, err
		}
		return api.AdminUser{}, ErrNotFound
	}
	return scanAdminUser(rows)
}

func (s *Store) SuspendUser(ctx context.Context, id, reason string, at time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE users SET suspended_at = COALESCE(suspended_at, ?), suspend_reason = ? WHERE id = ?`, at.Unix(), reason, id)
	if err := affected(res, err); err != nil {
		return err
	}
	for _, q := range []string{
		`DELETE FROM sessions WHERE user_id = ?`,
		`DELETE FROM api_tokens WHERE user_id = ? AND sandbox_id = ''`,
		`DELETE FROM api_tokens WHERE sandbox_id IN (SELECT id FROM sandboxes WHERE user_id = ?)`,
		`DELETE FROM device_codes WHERE user_id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	if err := pruneTokenSandboxes(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) UnsuspendUser(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE users SET suspended_at = NULL, suspend_reason = '' WHERE id = ?`, id)
	return affected(res, err)
}

func (s *Store) TouchSeen(ctx context.Context, id string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET last_seen_at = ? WHERE id = ? AND COALESCE(last_seen_at, 0) < ?`, at.Unix(), id, at.Unix())
	return err
}

func (s *Store) SetGitHubCreated(ctx context.Context, id string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET github_created_at = ? WHERE id = ?`, at.Unix(), id)
	return err
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func (s *Store) RecordSignIn(ctx context.Context, userID string, in api.SignIn) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO sign_ins (user_id, at, ip, user_agent, method) VALUES (?, ?, ?, ?, ?)`, userID, in.At.Unix(), clip(in.IP, 64), clip(in.UserAgent, 300), clip(in.Method, 32)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sign_ins WHERE user_id = ? AND id NOT IN (SELECT id FROM sign_ins WHERE user_id = ? ORDER BY id DESC LIMIT ?)`, userID, userID, SignInsKept); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sign_ins WHERE at < ?`, in.At.Add(-signInsMaxAge).Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) SignIns(ctx context.Context, userID string) ([]api.SignIn, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT at, ip, user_agent, method FROM sign_ins WHERE user_id = ? ORDER BY at DESC, id DESC LIMIT ?`, userID, SignInsKept)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.SignIn{}
	for rows.Next() {
		var in api.SignIn
		var at int64
		if err := rows.Scan(&at, &in.IP, &in.UserAgent, &in.Method); err != nil {
			return nil, err
		}
		in.At = time.Unix(at, 0).UTC()
		out = append(out, in)
	}
	return out, rows.Err()
}

func Day(t time.Time) int64 {
	return t.Unix() / 86400
}

func dayLabel(day int64) string {
	return time.Unix(day*86400, 0).UTC().Format("2006-01-02")
}

func dailySeries(days int, now time.Time, values map[int64]float64) []api.DayCount {
	today := Day(now)
	out := make([]api.DayCount, 0, days)
	for d := today - int64(days) + 1; d <= today; d++ {
		out = append(out, api.DayCount{Day: dayLabel(d), Value: values[d]})
	}
	return out
}

func (s *Store) DailyCounts(ctx context.Context, name string, days int, now time.Time) ([]api.DayCount, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT day, n FROM daily_counts WHERE name = ? AND day > ?`, name, Day(now)-int64(days))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := map[int64]float64{}
	for rows.Next() {
		var day int64
		var n float64
		if err := rows.Scan(&day, &n); err != nil {
			return nil, err
		}
		values[day] = n
	}
	return dailySeries(days, now, values), rows.Err()
}

func (s *Store) DailyCount(ctx context.Context, name string, now time.Time) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(n), 0) FROM daily_counts WHERE name = ? AND day = ?`, name, Day(now)).Scan(&n)
	return n, err
}

func (s *Store) PruneDailyCounts(ctx context.Context, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM daily_counts WHERE day < ?`, Day(now)-400)
	return err
}

func (s *Store) UserRunningHoursByDay(ctx context.Context, userID string, days int, now time.Time) ([]api.DayCount, error) {
	from := (Day(now) - int64(days) + 1) * 86400
	rows, err := s.db.QueryContext(ctx, `SELECT started_at, ended_at FROM usage_segments WHERE user_id = ?1 AND ended_at > ?2
UNION ALL SELECT started_at, ?3 FROM usage_open WHERE user_id = ?1`, userID, from, now.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := map[int64]float64{}
	for rows.Next() {
		var start, end int64
		if err := rows.Scan(&start, &end); err != nil {
			return nil, err
		}
		start = max(start, from)
		for start < end {
			day := start / 86400
			upTo := min(end, (day+1)*86400)
			values[day] += float64(upTo-start) / 3600
			start = upTo
		}
	}
	return dailySeries(days, now, values), rows.Err()
}

func (s *Store) TopUsersByRunningHours(ctx context.Context, since, now time.Time, limit int) ([]api.TopUser, error) {
	rows, err := s.db.QueryContext(ctx, `WITH h AS (`+runningSecondsSQL+`) SELECT u.id, u.login, u.avatar_url, h.secs FROM h JOIN users u ON u.id = h.user_id WHERE h.secs > 0 ORDER BY h.secs DESC LIMIT ?3`, since.Unix(), now.Unix(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.TopUser{}
	for rows.Next() {
		var t api.TopUser
		var secs float64
		if err := rows.Scan(&t.ID, &t.Login, &t.AvatarURL, &secs); err != nil {
			return nil, err
		}
		t.Hours = secs / 3600
		out = append(out, t)
	}
	return out, rows.Err()
}

type UserCounts struct {
	Total     int
	Active7   int
	Active30  int
	Suspended int
}

func (s *Store) CountUserActivity(ctx context.Context, now time.Time) (UserCounts, error) {
	var c UserCounts
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*), COUNT(CASE WHEN last_seen_at >= ? THEN 1 END), COUNT(CASE WHEN last_seen_at >= ? THEN 1 END), COUNT(suspended_at) FROM users`,
		now.Add(-7*24*time.Hour).Unix(), now.Add(-30*24*time.Hour).Unix()).Scan(&c.Total, &c.Active7, &c.Active30, &c.Suspended)
	return c, err
}

func (s *Store) SandboxesCreatedSince(ctx context.Context, userID string, since time.Time) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sandbox_creations WHERE user_id = ? AND at >= ?`, userID, since.Unix()).Scan(&n)
	return n, err
}

func (s *Store) PruneSandboxCreations(ctx context.Context, before time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sandbox_creations WHERE at < ?`, before.Unix())
	return err
}

type CreationBurst struct {
	UserID        string
	Count         int
	LastSandboxID string
}

func (s *Store) CreationBursts(ctx context.Context, since time.Time, atLeast int) ([]CreationBurst, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT c.user_id, COUNT(*), (SELECT sandbox_id FROM sandbox_creations l WHERE l.user_id = c.user_id ORDER BY l.at DESC, l.rowid DESC LIMIT 1)
FROM sandbox_creations c WHERE c.at >= ? AND c.user_id != '' GROUP BY c.user_id HAVING COUNT(*) >= ?`, since.Unix(), atLeast)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CreationBurst{}
	for rows.Next() {
		var b CreationBurst
		if err := rows.Scan(&b.UserID, &b.Count, &b.LastSandboxID); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
