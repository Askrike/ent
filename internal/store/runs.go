package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/Askrike/ent/internal/api"
)

const (
	parallelRunLimit = 5
	JobRunStart      = "run.start"
	JobRunCleanup    = "run.cleanup"
	JobRunRetry      = "run.retry"
)

type RunRecord struct {
	ID               string
	RoutineID        string
	TriggerID        string
	DedupKey         string
	BodyHash         string
	ScheduledFor     *time.Time
	Status           api.RunStatus
	Reason           string
	Outcome          string
	Summary          string
	Prompt           string
	Event            string
	SandboxID        string
	CreatedSandbox   bool
	StartedSandbox   bool
	SessionID        string
	MessageID        string
	StateDetail      string
	AgentFailure     bool
	Attempt          int
	Tries            int
	FirstRunID       string
	PrevRunID        string
	NextRunID        string
	RetryAt          *time.Time
	CreatedAt        time.Time
	StartedAt        *time.Time
	FinishedAt       *time.Time
	RoutineName      string
	UserID           string
	SandboxName      string
	ClaudeID         string
	SessionSandbox   string
	SessionSandboxID string
	TriggerKind      string
}

func (r RunRecord) Active() bool {
	switch r.Status {
	case api.RunStarting, api.RunDelivering, api.RunRunning:
		return true
	}
	return false
}

func (r RunRecord) Final() bool {
	return !r.Active() && r.Status != api.RunQueued
}

func (r RunRecord) RetryPending() bool {
	return r.RetryAt != nil && r.NextRunID == ""
}

func (r RunRecord) Firing() string {
	if r.FirstRunID != "" {
		return r.FirstRunID
	}
	return r.ID
}

const runCols = `r.id, r.routine_id, r.trigger_id, r.dedup_key, r.body_hash, r.scheduled_for, r.status, r.reason, r.outcome, r.summary, r.prompt, r.event, r.sandbox_id, r.created_sandbox, r.started_sandbox, r.session_id, r.message_id, r.state_detail, r.agent_failure, r.attempt, r.tries, r.first_run_id, r.prev_run_id, r.next_run_id, r.retry_at, r.created_at, r.started_at, r.finished_at, COALESCE(NULLIF(rt.title, ''), rt.name, ''), COALESCE(rt.user_id, ''), COALESCE(sb.name, ''), COALESCE(cs.claude_id, ''), COALESCE(csb.name, ''), COALESCE(cs.sandbox_id, ''), COALESCE(tg.kind, '')`

const runFrom = ` FROM runs r LEFT JOIN routines rt ON rt.id = r.routine_id LEFT JOIN sandboxes sb ON sb.id = r.sandbox_id LEFT JOIN claude_sessions cs ON cs.id = r.session_id LEFT JOIN sandboxes csb ON csb.id = cs.sandbox_id LEFT JOIN routine_triggers tg ON tg.id = r.trigger_id`

func scanRunRecord(row interface{ Scan(...any) error }) (RunRecord, error) {
	var r RunRecord
	var status string
	var scheduled, started, finished, retryAt sql.NullInt64
	var created int64
	var createdSandbox, startedSandbox, agentFailure int
	err := row.Scan(&r.ID, &r.RoutineID, &r.TriggerID, &r.DedupKey, &r.BodyHash, &scheduled, &status, &r.Reason, &r.Outcome, &r.Summary, &r.Prompt, &r.Event, &r.SandboxID, &createdSandbox, &startedSandbox, &r.SessionID, &r.MessageID, &r.StateDetail, &agentFailure, &r.Attempt, &r.Tries, &r.FirstRunID, &r.PrevRunID, &r.NextRunID, &retryAt, &created, &started, &finished, &r.RoutineName, &r.UserID, &r.SandboxName, &r.ClaudeID, &r.SessionSandbox, &r.SessionSandboxID, &r.TriggerKind)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	r.Status = api.RunStatus(status)
	r.ScheduledFor = fromMilli(scheduled)
	r.StartedAt, r.FinishedAt, r.RetryAt = fromUnix(started), fromUnix(finished), fromUnix(retryAt)
	r.CreatedAt = time.Unix(created, 0).UTC()
	r.CreatedSandbox, r.StartedSandbox, r.AgentFailure = createdSandbox == 1, startedSandbox == 1, agentFailure == 1
	return r, err
}

func queryRuns(ctx context.Context, q queryer, where string, args ...any) ([]RunRecord, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+runCols+runFrom+` `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RunRecord
	for rows.Next() {
		r, err := scanRunRecord(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) Run(ctx context.Context, id string) (RunRecord, error) {
	return scanRunRecord(s.db.QueryRowContext(ctx, `SELECT `+runCols+runFrom+` WHERE r.id = ?`, id))
}

func (s *Store) RoutineRuns(ctx context.Context, routineID string, limit int) ([]RunRecord, error) {
	return queryRuns(ctx, s.db, `WHERE r.routine_id = ? ORDER BY r.created_at DESC, r.rowid DESC LIMIT ?`, routineID, limit)
}

func (s *Store) LastRun(ctx context.Context, routineID string) (RunRecord, error) {
	return scanRunRecord(s.db.QueryRowContext(ctx, `SELECT `+runCols+runFrom+` WHERE r.routine_id = ? ORDER BY r.status = 'skipped', r.created_at DESC, r.rowid DESC LIMIT 1`, routineID))
}

func (s *Store) LastWebhookRun(ctx context.Context, routineID string) (RunRecord, error) {
	return scanRunRecord(s.db.QueryRowContext(ctx, `SELECT `+runCols+runFrom+` WHERE r.routine_id = ? AND r.body_hash <> '' ORDER BY r.created_at DESC, r.rowid DESC LIMIT 1`, routineID))
}

func (s *Store) OpenAnswerWindow(ctx context.Context, runID string, until time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE runs SET answer_until = ? WHERE id = ?`, until.Unix(), runID)
	return err
}

func (s *Store) CloseAnswerWindows(ctx context.Context, sessionID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE runs SET answer_until = NULL WHERE session_id = ? AND answer_until IS NOT NULL`, sessionID)
	return err
}

func (s *Store) AwaitingAnswer(ctx context.Context, sessionID string, now time.Time) (RunRecord, error) {
	return scanRunRecord(s.db.QueryRowContext(ctx, `SELECT `+runCols+runFrom+` WHERE r.session_id = ? AND r.answer_until > ? ORDER BY r.created_at DESC, r.rowid DESC LIMIT 1`, sessionID, now.Unix()))
}

func (s *Store) ReviseVerdict(ctx context.Context, runID, outcome, summary string) (RunRecord, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return RunRecord{}, err
	}
	defer tx.Rollback()
	run, err := scanRunRecord(tx.QueryRowContext(ctx, `SELECT `+runCols+runFrom+` WHERE r.id = ?`, runID))
	if err != nil {
		return run, err
	}
	status, reason, agentFailure := api.RunSucceeded, "", 0
	if outcome == "fail" {
		status, reason, agentFailure = api.RunFailed, cmp.Or(summary, "Claude reported that the run failed"), 1
	}
	if _, err := tx.ExecContext(ctx, `UPDATE runs SET status = ?, reason = ?, outcome = ?, summary = CASE WHEN ? <> '' THEN ? ELSE summary END, agent_failure = ? WHERE id = ?`,
		string(status), reason, outcome, summary, summary, agentFailure, runID); err != nil {
		return run, err
	}
	switch {
	case status == api.RunSucceeded:
		_, err = tx.ExecContext(ctx, `UPDATE routines SET failures = 0 WHERE id = ?`, run.RoutineID)
	case run.Status == api.RunSucceeded:
		_, err = tx.ExecContext(ctx, `UPDATE routines SET failures = failures + 1 WHERE id = ?`, run.RoutineID)
	}
	if err != nil {
		return run, err
	}
	if err := tx.Commit(); err != nil {
		return run, err
	}
	return s.Run(ctx, runID)
}

func (s *Store) OpenRuns(ctx context.Context) ([]RunRecord, error) {
	return queryRuns(ctx, s.db, `WHERE r.status IN ('queued','starting','delivering','running') ORDER BY r.created_at`)
}

func (s *Store) PendingRetries(ctx context.Context) ([]RunRecord, error) {
	return queryRuns(ctx, s.db, `WHERE r.retry_at IS NOT NULL AND r.next_run_id = '' ORDER BY r.retry_at`)
}

func (s *Store) SessionOpenRuns(ctx context.Context, sessionID string) ([]RunRecord, error) {
	return queryRuns(ctx, s.db, `WHERE r.session_id = ? AND r.status IN ('starting','delivering','running') ORDER BY r.created_at`, sessionID)
}

func (s *Store) SandboxOpenRuns(ctx context.Context, sandboxID string) ([]RunRecord, error) {
	return queryRuns(ctx, s.db, `WHERE r.sandbox_id = ? AND r.status IN ('starting','delivering','running')`, sandboxID)
}

func (s *Store) RunsStartedSince(ctx context.Context, userID string, since time.Time) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs r JOIN routines rt ON rt.id = r.routine_id WHERE (? = '' OR rt.user_id = ?) AND r.started_at >= ?`, userID, userID, since.Unix()).Scan(&n)
	return n, err
}

func routineStartedSince(ctx context.Context, q queryer, routineID string, since time.Time) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs WHERE routine_id = ? AND started_at >= ?`, routineID, since.Unix()).Scan(&n)
	return n, err
}

func (s *Store) RoutineStartedSince(ctx context.Context, routineID string, since time.Time) (int, error) {
	return routineStartedSince(ctx, s.db, routineID, since)
}

func (s *Store) UpdateRun(ctx context.Context, r RunRecord) error {
	_, err := s.db.ExecContext(ctx, `UPDATE runs SET sandbox_id = ?, created_sandbox = ?, started_sandbox = ?, session_id = ?, message_id = ?, state_detail = ?, prompt = ? WHERE id = ?`,
		r.SandboxID, flag(r.CreatedSandbox), flag(r.StartedSandbox), r.SessionID, r.MessageID, r.StateDetail, r.Prompt, r.ID)
	return err
}

func (s *Store) AdvanceRun(ctx context.Context, id string, from, to api.RunStatus, detail string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE runs SET status = ?, state_detail = ? WHERE id = ? AND status = ?`, string(to), detail, id, string(from))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (s *Store) SetRunDetail(ctx context.Context, id, detail string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE runs SET state_detail = ? WHERE id = ?`, detail, id)
	return err
}

func (s *Store) SetRunVerdict(ctx context.Context, id, outcome, summary string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE runs SET outcome = ?, summary = CASE WHEN ? <> '' THEN ? ELSE summary END WHERE id = ?`, outcome, summary, summary, id)
	return err
}

type Admission struct {
	Run    RunRecord
	Manual bool
	Missed *RunRecord
	Now    time.Time
}

type admissionRoutine struct {
	status   api.RoutineStatus
	userID   string
	overlap  string
	maxRuns  int
	tries    int
	paused   bool
	actionOK bool
}

func loadAdmissionRoutine(ctx context.Context, q queryer, routineID string) (admissionRoutine, error) {
	var a admissionRoutine
	var status, policy string
	var paused sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT r.status, r.user_id, r.policy, u.automation_paused FROM routines r LEFT JOIN users u ON u.id = r.user_id WHERE r.id = ?`, routineID).Scan(&status, &a.userID, &policy, &paused)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	if err != nil {
		return a, err
	}
	var p api.Policy
	if err := jsonUnmarshal(policy, &p); err != nil {
		return a, err
	}
	a.status, a.overlap, a.maxRuns, a.tries, a.paused = api.RoutineStatus(status), p.Overlap, p.MaxRunsPerDay, max(p.Tries, 1), paused.Int64 == 1
	return a, nil
}

func inactiveReason(status api.RoutineStatus) string {
	switch status {
	case api.RoutineSuggested:
		return "the routine is only suggested; add it to run it"
	case api.RoutinePaused:
		return "the routine is paused"
	case api.RoutineDone, api.RoutineExpired:
		return "the routine has ended"
	}
	return ""
}

func countActive(ctx context.Context, q queryer, routineID string) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs WHERE routine_id = ? AND status IN ('starting','delivering','running')`, routineID).Scan(&n)
	return n, err
}

func admissionVerdict(ctx context.Context, q queryer, a admissionRoutine, routineID string, manual bool, now time.Time) (api.RunStatus, string, error) {
	if reason := inactiveReason(a.status); reason != "" && !(manual && a.status != api.RoutineSuggested) {
		return api.RunSkipped, reason, nil
	}
	if a.paused && !manual {
		return api.RunSkipped, "automation is paused", nil
	}
	if a.maxRuns > 0 && !manual {
		n, err := routineStartedSince(ctx, q, routineID, now.Add(-24*time.Hour))
		if err != nil {
			return "", "", err
		}
		if n >= a.maxRuns {
			return api.RunSkipped, fmt.Sprintf("daily cap of %d runs reached", a.maxRuns), nil
		}
	}
	active, err := countActive(ctx, q, routineID)
	if err != nil {
		return "", "", err
	}
	switch a.overlap {
	case "queue":
		if active > 0 {
			return api.RunQueued, "", nil
		}
	case "parallel":
		if active >= parallelRunLimit {
			return api.RunSkipped, fmt.Sprintf("%d runs are already going", active), nil
		}
	default:
		if active > 0 {
			return api.RunSkipped, "the previous run is still going", nil
		}
	}
	return api.RunStarting, "", nil
}

func insertRun(ctx context.Context, tx execer, r RunRecord) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO runs (id, routine_id, trigger_id, dedup_key, body_hash, scheduled_for, status, reason, prompt, event, session_id, attempt, tries, first_run_id, prev_run_id, created_at, started_at, finished_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.RoutineID, r.TriggerID, r.DedupKey, r.BodyHash, nullableMilli(r.ScheduledFor), string(r.Status), r.Reason, r.Prompt, r.Event, r.SessionID, max(r.Attempt, 1), max(r.Tries, 1), r.FirstRunID, r.PrevRunID, r.CreatedAt.Unix(), nullableTime(r.StartedAt), nullableTime(r.FinishedAt))
	return err
}

func (s *Store) AdmitRun(ctx context.Context, a Admission) (RunRecord, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return RunRecord{}, false, err
	}
	defer tx.Rollback()
	existing, err := scanRunRecord(tx.QueryRowContext(ctx, `SELECT `+runCols+runFrom+` WHERE r.trigger_id = ? AND r.dedup_key = ?`, a.Run.TriggerID, a.Run.DedupKey))
	if err == nil {
		return existing, false, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return RunRecord{}, false, err
	}
	routine, err := loadAdmissionRoutine(ctx, tx, a.Run.RoutineID)
	if err != nil {
		return RunRecord{}, false, err
	}
	status, reason, err := admissionVerdict(ctx, tx, routine, a.Run.RoutineID, a.Manual, a.Now)
	if err != nil {
		return RunRecord{}, false, err
	}
	run := a.Run
	run.Status, run.Reason, run.CreatedAt, run.Tries = status, reason, a.Now, max(routine.tries, run.Attempt, 1)
	switch status {
	case api.RunStarting:
		now := a.Now
		run.StartedAt = &now
	case api.RunSkipped:
		now := a.Now
		run.FinishedAt = &now
	case api.RunQueued:
		if _, err := tx.ExecContext(ctx, `UPDATE runs SET status = 'skipped', reason = 'replaced by a newer run', finished_at = ? WHERE routine_id = ? AND status = 'queued'`, a.Now.Unix(), run.RoutineID); err != nil {
			return RunRecord{}, false, err
		}
	}
	if a.Missed != nil {
		missed := *a.Missed
		missed.Status, missed.CreatedAt = api.RunMissed, a.Now
		finished := a.Now
		missed.FinishedAt = &finished
		if err := insertRun(ctx, tx, missed); err != nil {
			return RunRecord{}, false, err
		}
	}
	if err := insertRun(ctx, tx, run); err != nil {
		return RunRecord{}, false, err
	}
	if run.PrevRunID != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE runs SET next_run_id = ? WHERE id = ?`, run.ID, run.PrevRunID); err != nil {
			return RunRecord{}, false, err
		}
		if status == api.RunSkipped {
			if err := settleOneShot(ctx, tx, run.RoutineID); err != nil {
				return RunRecord{}, false, err
			}
		}
	}
	if status == api.RunStarting {
		if _, err := enqueueJob(ctx, tx, JobRunStart, JobRunStart+":"+run.ID, `{"run":"`+run.ID+`"}`, a.Now); err != nil {
			return RunRecord{}, false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return RunRecord{}, false, err
	}
	saved, err := s.Run(ctx, run.ID)
	return saved, true, err
}

type RunExit struct {
	Status       api.RunStatus
	Reason       string
	Outcome      string
	Summary      string
	AgentFailure bool
	PauseAfter   int
	Tries        int
	RetryAfter   time.Duration
	Now          time.Time
}

func (e RunExit) retries(run RunRecord) bool {
	return e.Status == api.RunFailed && e.RetryAfter > 0 && max(run.Attempt, 1) < e.Tries
}

func (s *Store) LeaveActive(ctx context.Context, runID string, exit RunExit) (RunRecord, string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return RunRecord{}, "", err
	}
	defer tx.Rollback()
	run, err := scanRunRecord(tx.QueryRowContext(ctx, `SELECT `+runCols+runFrom+` WHERE r.id = ?`, runID))
	if err != nil {
		return run, "", err
	}
	if run.Final() {
		return run, "", nil
	}
	wasActive := run.Active()
	var retryAt *time.Time
	if exit.retries(run) {
		at := exit.Now.Add(exit.RetryAfter)
		retryAt = &at
	}
	if _, err := tx.ExecContext(ctx, `UPDATE runs SET status = ?, reason = ?, outcome = CASE WHEN ? <> '' THEN ? ELSE outcome END, summary = CASE WHEN ? <> '' THEN ? ELSE summary END, agent_failure = ?, state_detail = '', finished_at = ?, retry_at = ? WHERE id = ?`,
		string(exit.Status), exit.Reason, exit.Outcome, exit.Outcome, exit.Summary, exit.Summary, flag(exit.AgentFailure), exit.Now.Unix(), nullableTime(retryAt), runID); err != nil {
		return run, "", err
	}
	if retryAt != nil {
		if _, err := enqueueJob(ctx, tx, JobRunRetry, JobRunRetry+":"+run.ID, `{"run":"`+run.ID+`"}`, *retryAt); err != nil {
			return run, "", err
		}
	}
	if exit.Status == api.RunSucceeded {
		if _, err := tx.ExecContext(ctx, `UPDATE routines SET failures = 0 WHERE id = ?`, run.RoutineID); err != nil {
			return run, "", err
		}
	}
	if exit.Status == api.RunFailed && exit.AgentFailure && retryAt == nil {
		var failures int
		if err := tx.QueryRowContext(ctx, `UPDATE routines SET failures = failures + 1 WHERE id = ? RETURNING failures`, run.RoutineID).Scan(&failures); err != nil {
			return run, "", err
		}
		if exit.PauseAfter > 0 && failures >= exit.PauseAfter {
			if _, err := tx.ExecContext(ctx, `UPDATE routines SET status = 'paused', status_reason = ? WHERE id = ? AND status = 'active'`, fmt.Sprintf("after %d failed runs in a row", failures), run.RoutineID); err != nil {
				return run, "", err
			}
		}
	}
	if err := settleOneShot(ctx, tx, run.RoutineID); err != nil {
		return run, "", err
	}
	if run.SandboxID != "" && (run.CreatedSandbox || run.StartedSandbox) {
		if _, err := enqueueJob(ctx, tx, JobRunCleanup, JobRunCleanup+":"+run.ID, `{"run":"`+run.ID+`"}`, exit.Now); err != nil {
			return run, "", err
		}
	}
	promoted := ""
	if wasActive {
		promoted, err = promoteQueued(ctx, tx, run.RoutineID, exit.Now)
		if err != nil {
			return run, "", err
		}
	}
	if err := tx.Commit(); err != nil {
		return run, "", err
	}
	saved, err := s.Run(ctx, runID)
	return saved, promoted, err
}

func settleOneShot(ctx context.Context, tx queryer, routineID string) error {
	var oneShot bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM routine_triggers WHERE routine_id = ? AND kind = 'once') AND NOT EXISTS (SELECT 1 FROM routine_triggers WHERE routine_id = ? AND (kind <> 'once' OR next_fire_at IS NOT NULL))`, routineID, routineID).Scan(&oneShot); err != nil {
		return err
	}
	if !oneShot {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE routines SET status = 'done', status_reason = '' WHERE id = ? AND status = 'active' AND NOT EXISTS (SELECT 1 FROM runs WHERE routine_id = ? AND (status IN ('queued','starting','delivering','running') OR (retry_at IS NOT NULL AND next_run_id = '')))`, routineID, routineID)
	return err
}

func (s *Store) DropRetry(ctx context.Context, runID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var routineID string
	if err := tx.QueryRowContext(ctx, `UPDATE runs SET retry_at = NULL WHERE id = ? AND next_run_id = '' RETURNING routine_id`, runID).Scan(&routineID); errors.Is(err, sql.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM jobs WHERE key = ?`, JobRunRetry+":"+runID); err != nil {
		return err
	}
	if err := settleOneShot(ctx, tx, routineID); err != nil {
		return err
	}
	return tx.Commit()
}

func promoteQueued(ctx context.Context, tx queryer, routineID string, now time.Time) (string, error) {
	var id string
	err := tx.QueryRowContext(ctx, `SELECT id FROM runs WHERE routine_id = ? AND status = 'queued' ORDER BY created_at, rowid LIMIT 1`, routineID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	active, err := countActive(ctx, tx, routineID)
	if err != nil || active > 0 {
		return "", err
	}
	routine, err := loadAdmissionRoutine(ctx, tx, routineID)
	if err != nil {
		return "", err
	}
	if reason := inactiveReason(routine.status); reason != "" || routine.paused {
		if reason == "" {
			reason = "automation is paused"
		}
		_, err := tx.ExecContext(ctx, `UPDATE runs SET status = 'skipped', reason = ?, finished_at = ? WHERE id = ?`, reason, now.Unix(), id)
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE runs SET status = 'starting', started_at = ? WHERE id = ?`, now.Unix(), id); err != nil {
		return "", err
	}
	_, err = enqueueJob(ctx, tx, JobRunStart, JobRunStart+":"+id, `{"run":"`+id+`"}`, now)
	return id, err
}

func (s *Store) PromoteQueued(ctx context.Context, routineID string, now time.Time) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	id, err := promoteQueued(ctx, tx, routineID, now)
	if err != nil {
		return "", err
	}
	return id, tx.Commit()
}

func (s *Store) StalledQueuedRoutines(ctx context.Context, before time.Time) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT routine_id FROM runs q WHERE q.status = 'queued' AND q.created_at < ? AND NOT EXISTS (SELECT 1 FROM runs a WHERE a.routine_id = q.routine_id AND a.status IN ('starting','delivering','running'))`, before.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Store) AdvanceTrigger(ctx context.Context, id string, old, next *time.Time, fired time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE routine_triggers SET next_fire_at = ?, last_fire_at = ? WHERE id = ? AND next_fire_at IS NOT DISTINCT FROM ?`, nullableMilli(next), fired.UnixMilli(), id, nullableMilli(old))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (s *Store) InsertMessageForRun(ctx context.Context, runID string, m MessageRecord) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var existing string
	if err := tx.QueryRowContext(ctx, `SELECT message_id FROM runs WHERE id = ?`, runID).Scan(&existing); err != nil {
		return "", err
	}
	if existing != "" {
		return existing, nil
	}
	id, _, err := insertMessage(ctx, tx, m)
	if err != nil {
		return "", err
	}
	next := "delivering"
	if m.Status == api.MessageDelivered {
		next = "running"
	}
	if _, err := tx.ExecContext(ctx, `UPDATE runs SET message_id = ?, session_id = ?, state_detail = CASE WHEN status = 'starting' AND ? = 'running' THEN '' ELSE state_detail END, status = CASE WHEN status = 'starting' THEN ? ELSE status END WHERE id = ?`, id, m.SessionKey, next, next, runID); err != nil {
		return "", err
	}
	return id, tx.Commit()
}

func (s *Store) DedupSweep(ctx context.Context, before time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE runs SET dedup_key = 'old:' || id WHERE dedup_key LIKE 'idem:%' AND created_at < ?`, before.Unix())
	return err
}

func (s *Store) PruneRuns(ctx context.Context, routineID string, keep int) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM runs WHERE routine_id = ? AND status NOT IN ('queued','starting','delivering','running') AND id NOT IN (SELECT id FROM runs WHERE routine_id = ? ORDER BY created_at DESC LIMIT ?)`, routineID, routineID, keep)
	return err
}

func (s *Store) InsertMissedRun(ctx context.Context, r RunRecord) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO runs (id, routine_id, trigger_id, dedup_key, scheduled_for, status, reason, prompt, created_at, finished_at)
VALUES (?, ?, ?, ?, ?, 'missed', ?, ?, ?, ?) ON CONFLICT(trigger_id, dedup_key) DO NOTHING`,
		r.ID, r.RoutineID, r.TriggerID, r.DedupKey, nullableMilli(r.ScheduledFor), r.Reason, r.Prompt, r.CreatedAt.Unix(), r.CreatedAt.Unix())
	return err
}

func (s *Store) UserLastRuns(ctx context.Context, userID string) (map[string]RunRecord, error) {
	runs, err := queryRuns(ctx, s.db, `WHERE r.rowid IN (SELECT rowid FROM (SELECT rowid, ROW_NUMBER() OVER (PARTITION BY routine_id ORDER BY status = 'skipped', created_at DESC, rowid DESC) AS rank FROM runs WHERE routine_id IN (`+userRoutineIDs+`)) WHERE rank = 1)`, userID, userID)
	if err != nil {
		return nil, err
	}
	byRoutine := make(map[string]RunRecord, len(runs))
	for _, run := range runs {
		byRoutine[run.RoutineID] = run
	}
	return byRoutine, nil
}

func (s *Store) UserRoutinesStartedSince(ctx context.Context, userID string, since time.Time) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT routine_id, COUNT(*) FROM runs WHERE routine_id IN (`+userRoutineIDs+`) AND started_at >= ? GROUP BY routine_id`, userID, userID, since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := make(map[string]int)
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		counts[id] = n
	}
	return counts, rows.Err()
}
