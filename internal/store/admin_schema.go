package store

var adminSchema = []string{
	`ALTER TABLE users ADD COLUMN suspended_at INTEGER`,
	`ALTER TABLE users ADD COLUMN suspend_reason TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE users ADD COLUMN last_seen_at INTEGER`,
	`ALTER TABLE users ADD COLUMN github_created_at INTEGER`,
	`UPDATE users SET last_seen_at = last_login_at`,
	`CREATE INDEX users_created ON users (created_at)`,
	`CREATE INDEX usage_segments_ended ON usage_segments (ended_at)`,
	`CREATE INDEX usage_segments_user ON usage_segments (user_id, ended_at)`,
	`CREATE TABLE sign_ins (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id TEXT NOT NULL,
	at INTEGER NOT NULL,
	ip TEXT NOT NULL DEFAULT '',
	user_agent TEXT NOT NULL DEFAULT '',
	method TEXT NOT NULL DEFAULT ''
)`,
	`CREATE INDEX sign_ins_user ON sign_ins (user_id, id)`,
	`CREATE TABLE audit_log (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	at INTEGER NOT NULL,
	actor_id TEXT NOT NULL,
	actor_login TEXT NOT NULL DEFAULT '',
	action TEXT NOT NULL,
	target_kind TEXT NOT NULL DEFAULT '',
	target_id TEXT NOT NULL DEFAULT '',
	target_label TEXT NOT NULL DEFAULT '',
	details TEXT NOT NULL DEFAULT ''
)`,
	`CREATE INDEX audit_log_at ON audit_log (at)`,
	`CREATE TABLE daily_counts (
	day INTEGER NOT NULL,
	name TEXT NOT NULL,
	n INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (day, name)
)`,
	`CREATE TRIGGER count_signups AFTER INSERT ON users BEGIN
	INSERT INTO daily_counts (day, name, n) VALUES (NEW.created_at / 86400, 'signups', 1) ON CONFLICT (day, name) DO UPDATE SET n = n + 1;
END`,
	`CREATE TABLE sandbox_creations (
	user_id TEXT NOT NULL,
	sandbox_id TEXT NOT NULL,
	at INTEGER NOT NULL
)`,
	`CREATE INDEX sandbox_creations_user ON sandbox_creations (user_id, at)`,
	`CREATE TRIGGER count_sandbox_creations AFTER INSERT ON sandboxes BEGIN
	INSERT INTO daily_counts (day, name, n) VALUES (CAST(strftime('%s', 'now') AS INTEGER) / 86400, 'sandbox_creates', 1) ON CONFLICT (day, name) DO UPDATE SET n = n + 1;
	INSERT INTO sandbox_creations (user_id, sandbox_id, at) VALUES (NEW.user_id, NEW.id, CAST(strftime('%s', 'now') AS INTEGER));
END`,
	`CREATE TRIGGER count_sandbox_starts AFTER UPDATE OF state ON sandboxes WHEN NEW.state = 'running' AND OLD.state != 'running' BEGIN
	INSERT INTO daily_counts (day, name, n) VALUES (CAST(strftime('%s', 'now') AS INTEGER) / 86400, 'sandbox_starts', 1) ON CONFLICT (day, name) DO UPDATE SET n = n + 1;
END`,
	`CREATE TABLE sandbox_activity (
	sandbox_id TEXT NOT NULL,
	user_id TEXT NOT NULL,
	hour INTEGER NOT NULL,
	sent_bytes INTEGER NOT NULL DEFAULT 0,
	received_bytes INTEGER NOT NULL DEFAULT 0,
	cpu_seconds REAL NOT NULL DEFAULT 0,
	PRIMARY KEY (sandbox_id, hour)
)`,
	`CREATE INDEX sandbox_activity_user ON sandbox_activity (user_id, hour)`,
	`CREATE INDEX sandbox_activity_hour ON sandbox_activity (hour)`,
	`CREATE TABLE abuse_flags (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	sandbox_id TEXT NOT NULL,
	sandbox_name TEXT NOT NULL DEFAULT '',
	user_id TEXT NOT NULL,
	kind TEXT NOT NULL,
	reason TEXT NOT NULL,
	first_at INTEGER NOT NULL,
	last_at INTEGER NOT NULL,
	dismissed_at INTEGER
)`,
	`CREATE INDEX abuse_flags_user ON abuse_flags (user_id, last_at)`,
	`CREATE INDEX abuse_flags_open ON abuse_flags (sandbox_id, kind, dismissed_at)`,
}

const backfillSignups = `INSERT INTO daily_counts (day, name, n)
SELECT created_at / 86400, 'signups', COUNT(*) FROM users WHERE true GROUP BY created_at / 86400
ON CONFLICT (day, name) DO UPDATE SET n = CASE WHEN daily_counts.n > excluded.n THEN daily_counts.n ELSE excluded.n END`
