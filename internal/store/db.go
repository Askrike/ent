package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5/pgconn"
)

type Dialect string

const (
	SQLite   Dialect = "sqlite"
	Postgres Dialect = "postgres"
)

type DB struct {
	mu      sync.RWMutex
	sql     *sql.DB
	dialect Dialect
	queries sync.Map
}

func newDB(db *sql.DB, d Dialect) *DB {
	return &DB{sql: db, dialect: d}
}

func (db *DB) Dialect() Dialect {
	db.mu.RLock()
	defer db.mu.RUnlock()
	return db.dialect
}

func (db *DB) query(q string) string {
	if db.dialect != Postgres {
		return q
	}
	if v, ok := db.queries.Load(q); ok {
		return v.(string)
	}
	out := postgresQuery(q)
	db.queries.Store(q, out)
	return out
}

func (db *DB) ddl(script string) []string {
	if db.dialect != Postgres {
		return []string{script}
	}
	return postgresDDL(script)
}

func (db *DB) args(args []any) []any {
	if db.dialect != Postgres {
		return args
	}
	return postgresArgs(args)
}

func (db *DB) ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error) {
	db.mu.RLock()
	defer db.mu.RUnlock()
	return db.sql.ExecContext(ctx, db.query(q), db.args(args)...)
}

func (db *DB) Exec(q string, args ...any) (sql.Result, error) {
	return db.ExecContext(context.Background(), q, args...)
}

func (db *DB) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	db.mu.RLock()
	defer db.mu.RUnlock()
	return db.sql.QueryContext(ctx, db.query(q), db.args(args)...)
}

func (db *DB) QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row {
	db.mu.RLock()
	defer db.mu.RUnlock()
	return db.sql.QueryRowContext(ctx, db.query(q), db.args(args)...)
}

const writeLock = 0x656e74

func (db *DB) BeginTx(ctx context.Context, opts *sql.TxOptions) (*Tx, error) {
	db.mu.RLock()
	tx, err := db.sql.BeginTx(ctx, opts)
	if err != nil {
		db.mu.RUnlock()
		return nil, err
	}
	if db.dialect == Postgres {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1, hashtext(current_schema()))`, writeLock); err != nil {
			tx.Rollback()
			db.mu.RUnlock()
			return nil, err
		}
	}
	return &Tx{tx: tx, db: db}, nil
}

func (db *DB) Close() error {
	db.mu.Lock()
	defer db.mu.Unlock()
	return db.sql.Close()
}

type Tx struct {
	tx   *sql.Tx
	db   *DB
	once sync.Once
}

func (tx *Tx) release() {
	tx.once.Do(tx.db.mu.RUnlock)
}

func (tx *Tx) ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error) {
	return tx.tx.ExecContext(ctx, tx.db.query(q), tx.db.args(args)...)
}

func (tx *Tx) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	return tx.tx.QueryContext(ctx, tx.db.query(q), tx.db.args(args)...)
}

func (tx *Tx) QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row {
	return tx.tx.QueryRowContext(ctx, tx.db.query(q), tx.db.args(args)...)
}

func (tx *Tx) Commit() error {
	defer tx.release()
	return tx.tx.Commit()
}

func (tx *Tx) Rollback() error {
	defer tx.release()
	return tx.tx.Rollback()
}

func postgresArgs(args []any) []any {
	var out []any
	for i, a := range args {
		if text, ok := a.(string); ok && strings.IndexByte(text, 0) >= 0 {
			if out == nil {
				out = append([]any(nil), args...)
			}
			out[i] = strings.ReplaceAll(text, "\x00", "")
		}
		if b, ok := a.(bool); ok {
			if out == nil {
				out = append([]any(nil), args...)
			}
			if b {
				out[i] = int64(1)
			} else {
				out[i] = int64(0)
			}
		}
	}
	if out == nil {
		return args
	}
	return out
}

func postgresQuery(q string) string {
	var b strings.Builder
	b.Grow(len(q) + 16)
	highest := 0
	for i := 0; i < len(q); i++ {
		c := q[i]
		switch c {
		case '\'':
			end := strings.IndexByte(q[i+1:], '\'')
			if end < 0 {
				b.WriteString(q[i:])
				i = len(q)
				continue
			}
			b.WriteString(q[i : i+end+2])
			i += end + 1
		case '?':
			j := i + 1
			for j < len(q) && q[j] >= '0' && q[j] <= '9' {
				j++
			}
			n := highest + 1
			if j > i+1 {
				n, _ = strconv.Atoi(q[i+1 : j])
			}
			highest = max(highest, n)
			b.WriteString("$" + strconv.Itoa(n))
			i = j - 1
		default:
			b.WriteByte(c)
		}
	}
	out := b.String()
	if insertOrIgnore.MatchString(out) {
		out = insertOrIgnore.ReplaceAllString(out, "INSERT INTO") + " ON CONFLICT DO NOTHING"
	}
	return out
}

var insertOrIgnore = regexp.MustCompile(`(?i)\bINSERT\s+OR\s+IGNORE\s+INTO\b`)

var tablesWithRowid = []string{"runs", "routine_triggers", "sandbox_members", "sandbox_creations"}

var (
	createTable   = regexp.MustCompile(`(?i)^(\s*CREATE TABLE (?:IF NOT EXISTS )?(\w+) \()`)
	autoincrement = regexp.MustCompile(`(?i)\bINTEGER PRIMARY KEY( AUTOINCREMENT)?\b`)
	integerType   = regexp.MustCompile(`\bINTEGER\b`)
	realType      = regexp.MustCompile(`\bREAL\b`)
	blobType      = regexp.MustCompile(`\bBLOB\b`)
	addColumn     = regexp.MustCompile(`(?i)\bADD COLUMN\b`)
	createTrigger = regexp.MustCompile(`(?is)^\s*CREATE TRIGGER (\w+)`)
	nowUnix       = "CAST(strftime('%s', 'now') AS INTEGER)"
)

func postgresDDL(script string) []string {
	var out []string
	for _, stmt := range splitStatements(script) {
		if m := createTrigger.FindStringSubmatch(stmt); m != nil {
			pg, ok := postgresTriggers[m[1]]
			if !ok {
				panic("store: no Postgres version of trigger " + m[1])
			}
			out = append(out, pg...)
			continue
		}
		stmt = strings.ReplaceAll(stmt, nowUnix, "CAST(EXTRACT(EPOCH FROM now()) AS BIGINT)")
		stmt = autoincrement.ReplaceAllString(stmt, "BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY")
		stmt = integerType.ReplaceAllString(stmt, "BIGINT")
		stmt = realType.ReplaceAllString(stmt, "DOUBLE PRECISION")
		stmt = blobType.ReplaceAllString(stmt, "BYTEA")
		stmt = addColumn.ReplaceAllString(stmt, "ADD COLUMN IF NOT EXISTS")
		if m := createTable.FindStringSubmatch(stmt); m != nil && containsFold(tablesWithRowid, m[2]) {
			stmt = strings.Replace(stmt, m[1], m[1]+"\n\trowid BIGINT GENERATED BY DEFAULT AS IDENTITY UNIQUE,", 1)
		}
		out = append(out, stmt)
	}
	return out
}

func containsFold(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}

func splitStatements(script string) []string {
	var out []string
	var cur strings.Builder
	inQuote, depth := false, 0
	words := func(s string) string { return strings.ToUpper(strings.TrimSpace(s)) }
	for i := 0; i < len(script); i++ {
		c := script[i]
		cur.WriteByte(c)
		switch {
		case c == '\'':
			inQuote = !inQuote
		case inQuote:
		case c == ';':
			text := cur.String()
			upper := words(text)
			if strings.HasPrefix(upper, "CREATE TRIGGER") {
				depth = strings.Count(upper, " BEGIN") + strings.Count(upper, "\nBEGIN") - strings.Count(upper, "END;")
				if depth > 0 {
					continue
				}
			}
			if s := strings.TrimSpace(strings.TrimSuffix(text, ";")); s != "" {
				out = append(out, s)
			}
			cur.Reset()
		}
	}
	if s := strings.TrimSpace(cur.String()); s != "" {
		out = append(out, s)
	}
	return out
}

var postgresTriggers = map[string][]string{
	"count_signups": {
		`CREATE OR REPLACE FUNCTION count_signups() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	INSERT INTO daily_counts (day, name, n) VALUES (NEW.created_at / 86400, 'signups', 1) ON CONFLICT (day, name) DO UPDATE SET n = daily_counts.n + 1;
	RETURN NEW;
END $$`,
		`CREATE TRIGGER count_signups AFTER INSERT ON users FOR EACH ROW EXECUTE FUNCTION count_signups()`,
	},
	"count_sandbox_creations": {
		`CREATE OR REPLACE FUNCTION count_sandbox_creations() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	INSERT INTO daily_counts (day, name, n) VALUES (CAST(EXTRACT(EPOCH FROM now()) AS BIGINT) / 86400, 'sandbox_creates', 1) ON CONFLICT (day, name) DO UPDATE SET n = daily_counts.n + 1;
	INSERT INTO sandbox_creations (user_id, sandbox_id, at) VALUES (NEW.user_id, NEW.id, CAST(EXTRACT(EPOCH FROM now()) AS BIGINT));
	RETURN NEW;
END $$`,
		`CREATE TRIGGER count_sandbox_creations AFTER INSERT ON sandboxes FOR EACH ROW EXECUTE FUNCTION count_sandbox_creations()`,
	},
	"count_sandbox_starts": {
		`CREATE OR REPLACE FUNCTION count_sandbox_starts() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	INSERT INTO daily_counts (day, name, n) VALUES (CAST(EXTRACT(EPOCH FROM now()) AS BIGINT) / 86400, 'sandbox_starts', 1) ON CONFLICT (day, name) DO UPDATE SET n = daily_counts.n + 1;
	RETURN NEW;
END $$`,
		`CREATE TRIGGER count_sandbox_starts AFTER UPDATE OF state ON sandboxes FOR EACH ROW WHEN (NEW.state = 'running' AND OLD.state <> 'running') EXECUTE FUNCTION count_sandbox_starts()`,
	},
}

func isUniqueViolation(err error, table, column string) bool {
	if err == nil {
		return false
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return pg.Code == "23505" && (table == "" || pg.TableName == table) && (column == "" || strings.Contains(pg.ConstraintName, column) || strings.Contains(pg.Detail, "("+column+")"))
	}
	msg := err.Error()
	if !strings.Contains(msg, "UNIQUE constraint failed") {
		return false
	}
	return table == "" || strings.Contains(msg, fmt.Sprintf("%s.%s", table, column))
}
