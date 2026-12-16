package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

const (
	DatabaseURLEnv     = "ENT_DATABASE_URL"
	databaseConfigFile = "database.json"
	sqliteFile         = "ent.sqlite"
	testPostgresEnv    = "ENT_TEST_POSTGRES_URL"
)

type databaseConfig struct {
	URL string `json:"url"`
}

type DatabaseInfo struct {
	Dialect  Dialect `json:"dialect"`
	Location string  `json:"location"`
	FromEnv  bool    `json:"from_env"`
}

func ConfiguredDatabaseURL(dir string) (string, error) {
	if v := strings.TrimSpace(os.Getenv(DatabaseURLEnv)); v != "" {
		return v, nil
	}
	raw, err := os.ReadFile(filepath.Join(dir, databaseConfigFile))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var c databaseConfig
	if err := json.Unmarshal(raw, &c); err != nil {
		return "", fmt.Errorf("%s: %w", databaseConfigFile, err)
	}
	return strings.TrimSpace(c.URL), nil
}

func writeDatabaseConfig(dir, url string) error {
	path := filepath.Join(dir, databaseConfigFile)
	if url == "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	raw, err := json.Marshal(databaseConfig{URL: url})
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func ValidPostgresURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Host == "" {
		return errors.New("the database URL must look like postgresql://user:password@host:5432/database")
	}
	return nil
}

func RedactDatabaseURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "postgres"
	}
	name := strings.TrimPrefix(u.Path, "/")
	out := u.Host
	if u.User != nil && u.User.Username() != "" {
		out = u.User.Username() + "@" + out
	}
	if name != "" {
		out += "/" + name
	}
	return out
}

func openDatabase(ctx context.Context, dir, url string) (*DB, error) {
	if url != "" {
		return openPostgres(ctx, url)
	}
	path := filepath.Join(dir, sqliteFile)
	if base := os.Getenv(testPostgresEnv); base != "" {
		if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
			return openTestPostgres(ctx, dir, base)
		}
	}
	db, err := openSQLite(path)
	if err != nil {
		return nil, err
	}
	os.Chmod(path, 0o600)
	return db, nil
}

func openSQLite(path string) (*DB, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return newDB(db, SQLite), nil
}

func openPostgres(ctx context.Context, url string) (*DB, error) {
	if err := ValidPostgresURL(url); err != nil {
		return nil, err
	}
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("database URL: %w", err)
	}
	if strings.Contains(cfg.Host, "pooler.supabase.com") && cfg.Port == 6543 {
		cfg.DefaultQueryExecMode = pgx.QueryExecModeExec
	}
	db := stdlib.OpenDB(*cfg)
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(8)
	db.SetConnMaxIdleTime(5 * time.Minute)
	pingCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		db.Close()
		return nil, fmt.Errorf("connect to %s: %w", RedactDatabaseURL(url), err)
	}
	return newDB(db, Postgres), nil
}

func openTestPostgres(ctx context.Context, dir, base string) (*DB, error) {
	admin, err := openPostgres(ctx, base)
	if err != nil {
		return nil, err
	}
	suffix := make([]byte, 6)
	rand.Read(suffix)
	schema := "ent_test_" + hex.EncodeToString(suffix)
	_, err = admin.ExecContext(ctx, `CREATE SCHEMA `+schema)
	admin.Close()
	if err != nil {
		return nil, err
	}
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	url := base + sep + "search_path=" + schema
	if err := writeDatabaseConfig(dir, url); err != nil {
		return nil, err
	}
	return openPostgres(ctx, url)
}

func prepareSchema(ctx context.Context, db *DB) error {
	for _, script := range []string{schema, templatesSchema} {
		for _, stmt := range db.ddl(script) {
			if _, err := db.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("migrate: %w", err)
			}
		}
	}
	for _, column := range addedColumns {
		for _, stmt := range db.ddl(column) {
			if _, err := db.ExecContext(ctx, stmt); err != nil && !strings.Contains(err.Error(), "duplicate column name") {
				return fmt.Errorf("migrate: %w", err)
			}
		}
	}
	return migrate(ctx, db, migrations)
}

func (s *Store) Database() DatabaseInfo {
	url, _ := ConfiguredDatabaseURL(s.dir)
	info := DatabaseInfo{Dialect: s.db.Dialect(), FromEnv: strings.TrimSpace(os.Getenv(DatabaseURLEnv)) != ""}
	if info.Dialect == Postgres {
		info.Location = RedactDatabaseURL(url)
	} else {
		info.Location = filepath.Join(s.dir, sqliteFile)
	}
	return info
}

var ErrDatabaseFromEnv = errors.New("the database is set by " + DatabaseURLEnv + " on the server: change it there")

var ErrDatabaseNotEmpty = errors.New("that database already holds ent tables: give an empty database so nothing in it is overwritten")

type CopyReport struct {
	Tables int   `json:"tables"`
	Rows   int64 `json:"rows"`
}

func (s *Store) SwitchDatabase(ctx context.Context, url string) (CopyReport, error) {
	s.switchMu.Lock()
	defer s.switchMu.Unlock()
	if strings.TrimSpace(os.Getenv(DatabaseURLEnv)) != "" {
		return CopyReport{}, ErrDatabaseFromEnv
	}
	url = strings.TrimSpace(url)
	current, err := ConfiguredDatabaseURL(s.dir)
	if err != nil {
		return CopyReport{}, err
	}
	if url == current && (url != "" || s.db.Dialect() == SQLite) {
		return CopyReport{}, errors.New("the server already uses that database")
	}
	var target *DB
	var sqlitePath string
	if url == "" {
		sqlitePath = filepath.Join(s.dir, fmt.Sprintf("ent.sqlite.switching-%d", time.Now().Unix()))
		target, err = openSQLite(sqlitePath)
	} else {
		target, err = openPostgres(ctx, url)
	}
	if err != nil {
		return CopyReport{}, err
	}
	keep := false
	defer func() {
		if !keep {
			target.Close()
			if sqlitePath != "" {
				removeSQLite(sqlitePath)
			}
		}
	}()
	if used, err := holdsEntTables(ctx, target); err != nil {
		return CopyReport{}, err
	} else if used {
		return CopyReport{}, ErrDatabaseNotEmpty
	}
	if err := prepareSchema(ctx, target); err != nil {
		return CopyReport{}, err
	}

	s.db.mu.Lock()
	defer s.db.mu.Unlock()
	report, err := copyDatabase(ctx, s.db, target)
	if err != nil {
		return report, err
	}
	if sqlitePath != "" {
		if err := target.sql.Close(); err != nil {
			return report, err
		}
		live := filepath.Join(s.dir, sqliteFile)
		if _, err := os.Stat(live); err == nil {
			if err := renameSQLite(live, filepath.Join(s.dir, fmt.Sprintf("ent.sqlite.before-sqlite-%d", time.Now().Unix()))); err != nil {
				return report, err
			}
		}
		if err := renameSQLite(sqlitePath, live); err != nil {
			return report, err
		}
		sqlitePath = ""
		reopened, err := openSQLite(live)
		if err != nil {
			return report, err
		}
		os.Chmod(live, 0o600)
		target = reopened
	}
	if err := writeDatabaseConfig(s.dir, url); err != nil {
		return report, err
	}
	keep = true
	old := s.db.sql
	s.db.sql, s.db.dialect = target.sql, target.dialect
	s.db.queries.Range(func(k, _ any) bool { s.db.queries.Delete(k); return true })
	old.Close()
	return report, nil
}

func renameSQLite(from, to string) error {
	if err := os.Rename(from, to); err != nil {
		return err
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.Rename(from+suffix, to+suffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

func removeSQLite(path string) {
	for _, suffix := range []string{"", "-wal", "-shm"} {
		os.Remove(path + suffix)
	}
}

func holdsEntTables(ctx context.Context, db *DB) (bool, error) {
	tables, err := listTables(ctx, db)
	return slices.Contains(tables, "settings"), err
}

func listTables(ctx context.Context, db *DB) ([]string, error) {
	q := `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`
	if db.dialect == Postgres {
		q = `SELECT table_name FROM information_schema.tables WHERE table_schema = current_schema() AND table_type = 'BASE TABLE' ORDER BY table_name`
	}
	return queryStrings(ctx, db.sql, q)
}

func listColumns(ctx context.Context, db *DB, table string) ([]string, error) {
	if db.dialect == Postgres {
		return queryStrings(ctx, db.sql, `SELECT column_name FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = $1 ORDER BY ordinal_position`, table)
	}
	return queryStrings(ctx, db.sql, `SELECT name FROM pragma_table_info(?) ORDER BY cid`, table)
}

func foreignKeyParents(ctx context.Context, db *DB, table string) ([]string, error) {
	if db.dialect == Postgres {
		return queryStrings(ctx, db.sql, `SELECT DISTINCT ccu.table_name FROM information_schema.table_constraints tc JOIN information_schema.constraint_column_usage ccu ON ccu.constraint_name = tc.constraint_name AND ccu.table_schema = tc.table_schema WHERE tc.constraint_type = 'FOREIGN KEY' AND tc.table_schema = current_schema() AND tc.table_name = $1`, table)
	}
	return queryStrings(ctx, db.sql, `SELECT DISTINCT "table" FROM pragma_foreign_key_list(?)`, table)
}

func queryStrings(ctx context.Context, db *sql.DB, q string, args ...any) ([]string, error) {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

var triggerTargets = []string{"daily_counts", "sandbox_creations"}

func copyOrder(ctx context.Context, db *DB, tables []string) ([]string, error) {
	parents := map[string][]string{}
	for _, t := range tables {
		p, err := foreignKeyParents(ctx, db, t)
		if err != nil {
			return nil, err
		}
		parents[t] = p
	}
	var order []string
	done := map[string]bool{}
	var visit func(string, int) error
	visit = func(t string, depth int) error {
		if done[t] {
			return nil
		}
		if depth > len(tables) {
			return fmt.Errorf("foreign keys of %s form a cycle", t)
		}
		for _, p := range parents[t] {
			if p != t && slices.Contains(tables, p) {
				if err := visit(p, depth+1); err != nil {
					return err
				}
			}
		}
		done[t] = true
		order = append(order, t)
		return nil
	}
	for _, t := range tables {
		if slices.Contains(triggerTargets, t) {
			continue
		}
		if err := visit(t, 0); err != nil {
			return nil, err
		}
	}
	for _, t := range triggerTargets {
		if slices.Contains(tables, t) && !done[t] {
			order = append(order, t)
		}
	}
	return order, nil
}

func copyDatabase(ctx context.Context, from, to *DB) (CopyReport, error) {
	var report CopyReport
	sourceTables, err := listTables(ctx, from)
	if err != nil {
		return report, err
	}
	tables, err := listTables(ctx, to)
	if err != nil {
		return report, err
	}
	for _, t := range sourceTables {
		if !slices.Contains(tables, t) {
			return report, fmt.Errorf("table %s has no place in the new database", t)
		}
	}
	order, err := copyOrder(ctx, to, tables)
	if err != nil {
		return report, err
	}
	columns := map[string][]string{}
	for _, table := range order {
		if columns[table], err = listColumns(ctx, to, table); err != nil {
			return report, err
		}
	}
	tx, err := to.sql.BeginTx(ctx, nil)
	if err != nil {
		return report, err
	}
	defer tx.Rollback()
	for _, table := range order {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table); err != nil {
			return report, fmt.Errorf("clear %s: %w", table, err)
		}
		if !slices.Contains(sourceTables, table) {
			continue
		}
		n, err := copyTable(ctx, from, to.dialect, tx, table, columns[table])
		if err != nil {
			return report, fmt.Errorf("copy %s: %w", table, err)
		}
		report.Tables++
		report.Rows += n
	}
	if to.dialect == Postgres {
		if err := resetIdentities(ctx, tx); err != nil {
			return report, err
		}
	}
	for _, table := range order {
		if !slices.Contains(sourceTables, table) {
			continue
		}
		var want, got int64
		if err := from.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&want); err != nil {
			return report, err
		}
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&got); err != nil {
			return report, err
		}
		if want != got {
			return report, fmt.Errorf("copy %s: %d rows in the old database, %d in the new one", table, want, got)
		}
	}
	return report, tx.Commit()
}

func copyTable(ctx context.Context, from *DB, to Dialect, tx *sql.Tx, table string, columns []string) (int64, error) {
	sourceColumns, err := listColumns(ctx, from, table)
	if err != nil {
		return 0, err
	}
	var selected []string
	for _, c := range columns {
		switch {
		case slices.Contains(sourceColumns, c):
			selected = append(selected, c)
		case c == "rowid" && from.dialect == SQLite:
			selected = append(selected, c)
		}
	}
	for _, c := range sourceColumns {
		if c != "rowid" && !slices.Contains(columns, c) {
			return 0, fmt.Errorf("column %s has no place in the new database", c)
		}
	}
	rows, err := from.sql.QueryContext(ctx, `SELECT `+strings.Join(selected, ", ")+` FROM `+table)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	perBatch := max(1, 500/len(selected))
	var batch [][]any
	var copied int64
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		var b strings.Builder
		b.WriteString(`INSERT INTO ` + table + ` (` + strings.Join(selected, ", ") + `) VALUES `)
		args := make([]any, 0, len(batch)*len(selected))
		for i, row := range batch {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteByte('(')
			for j, v := range row {
				if j > 0 {
					b.WriteString(", ")
				}
				if to == Postgres {
					fmt.Fprintf(&b, "$%d", len(args)+1)
				} else {
					b.WriteByte('?')
				}
				args = append(args, v)
			}
			b.WriteByte(')')
		}
		if _, err := tx.ExecContext(ctx, b.String(), args...); err != nil {
			return err
		}
		copied += int64(len(batch))
		batch = batch[:0]
		return nil
	}
	for rows.Next() {
		values := make([]any, len(selected))
		ptrs := make([]any, len(selected))
		for i := range values {
			ptrs[i] = &values[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return copied, err
		}
		batch = append(batch, values)
		if len(batch) >= perBatch {
			if err := flush(); err != nil {
				return copied, err
			}
		}
	}
	if err := rows.Err(); err != nil {
		return copied, err
	}
	return copied, flush()
}

func resetIdentities(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT table_name, column_name FROM information_schema.columns WHERE table_schema = current_schema() AND is_identity = 'YES'`)
	if err != nil {
		return err
	}
	var pairs [][2]string
	for rows.Next() {
		var t, c string
		if err := rows.Scan(&t, &c); err != nil {
			rows.Close()
			return err
		}
		pairs = append(pairs, [2]string{t, c})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, p := range pairs {
		q := fmt.Sprintf(`SELECT setval(pg_get_serial_sequence('%s', '%s'), COALESCE((SELECT MAX(%s) FROM %s), 0) + 1, false)`, p[0], p[1], p[1], p[0])
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("reset %s.%s: %w", p[0], p[1], err)
		}
	}
	return nil
}
