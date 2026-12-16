package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
)

func TestPostgresQueryNumbersPlaceholdersLikeSQLite(t *testing.T) {
	cases := map[string]string{
		`SELECT a FROM t WHERE b = ? AND c = ?`:                         `SELECT a FROM t WHERE b = $1 AND c = $2`,
		`SELECT ?2 - ?1 FROM t WHERE x = '?' LIMIT ? OFFSET ?`:          `SELECT $2 - $1 FROM t WHERE x = '?' LIMIT $3 OFFSET $4`,
		`INSERT OR IGNORE INTO s (k, v) SELECT ?, v FROM s WHERE k = ?`: `INSERT INTO s (k, v) SELECT $1, v FROM s WHERE k = $2 ON CONFLICT DO NOTHING`,
	}
	for in, want := range cases {
		if got := postgresQuery(in); got != want {
			t.Errorf("postgresQuery(%q)\n got %q\nwant %q", in, got, want)
		}
	}
}

func TestPostgresDDLKeepsTriggerBodiesWhole(t *testing.T) {
	for _, script := range append(append([]string{schema, templatesSchema, usageSchema, jobsSchema, loginRequestsSchema}, adminSchema...), routinesSchema...) {
		for _, stmt := range postgresDDL(script) {
			if stmt == "" {
				t.Fatalf("empty statement from %q", script)
			}
		}
	}
	if got := postgresDDL(adminSchema[16]); len(got) != 2 {
		t.Fatalf("trigger became %d statements: %q", len(got), got)
	}
}

func testPostgresURL(t *testing.T) string {
	url := os.Getenv(testPostgresEnv)
	if url == "" {
		t.Skip(testPostgresEnv + " is not set")
	}
	return url
}

func freshPostgres(t *testing.T, base string) string {
	scratch := t.TempDir()
	db, err := openTestPostgres(t.Context(), scratch, base)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	url, err := ConfiguredDatabaseURL(scratch)
	if err != nil {
		t.Fatal(err)
	}
	return url
}

func TestSwitchingDatabasesCarriesEverythingAcross(t *testing.T) {
	base := testPostgresURL(t)
	target := freshPostgres(t, base)
	t.Setenv(testPostgresEnv, "")
	ctx := t.Context()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	if s.Database().Dialect != SQLite {
		t.Fatalf("starts on %s", s.Database().Dialect)
	}
	now := time.Now().UTC().Truncate(time.Second)
	if err := s.CreateUser(ctx, api.User{ID: "u1", Login: "Ada", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting(ctx, "secret", "very secret"); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordAudit(ctx, api.AuditEntry{At: now, ActorID: "u1", Action: "settings.signup"}); err != nil {
		t.Fatal(err)
	}
	var signups int
	s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(n), 0) FROM daily_counts WHERE name = 'signups'`).Scan(&signups)

	if _, err := s.MigrateDatabase(ctx, "postgres://nobody@127.0.0.1:1/none"); err == nil {
		t.Fatal("migrated to a database that does not answer")
	}
	checked, err := s.CheckMigration(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	if checked.Migrated || checked.Rows == 0 || checked.Verified != checked.Tables || checked.Target != Postgres {
		t.Fatalf("check %+v", checked)
	}
	if s.Database().Dialect != SQLite {
		t.Fatal("a check switched the database")
	}
	if _, err := os.Stat(filepath.Join(dir, databaseConfigFile)); err == nil {
		t.Fatal("a check saved the database URL")
	}
	report, err := s.MigrateDatabase(ctx, target)
	if err != nil {
		t.Fatalf("migrating after a check left empty tables behind: %v", err)
	}
	if !report.Migrated || report.Rows != checked.Rows || report.Verified != report.Tables {
		t.Fatalf("migrated %+v after checking %+v", report, checked)
	}
	if s.Database().Dialect != Postgres {
		t.Fatalf("still on %s", s.Database().Dialect)
	}
	if _, err := os.Stat(filepath.Join(dir, sqliteFile)); err != nil {
		t.Fatalf("the old SQLite file should stay as a backup: %v", err)
	}
	check := func(where string) {
		t.Helper()
		u, err := s.UserByLogin(ctx, "ada")
		if err != nil || u.ID != "u1" {
			t.Fatalf("%s: user %+v %v", where, u, err)
		}
		if v, err := s.Setting(ctx, "secret"); err != nil || v != "very secret" {
			t.Fatalf("%s: secret %q %v", where, v, err)
		}
		entries, err := s.Audit(ctx, AuditQuery{})
		if err != nil || len(entries) != 1 {
			t.Fatalf("%s: audit %+v %v", where, entries, err)
		}
		var n int
		s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(n), 0) FROM daily_counts WHERE name = 'signups'`).Scan(&n)
		if n != signups {
			t.Fatalf("%s: %d signups counted, want %d", where, n, signups)
		}
	}
	check("on postgres")
	if err := s.RecordAudit(ctx, api.AuditEntry{At: now, ActorID: "u1", Action: "settings.database"}); err != nil {
		t.Fatalf("new rows must not collide with copied ids: %v", err)
	}
	s.db.ExecContext(ctx, `DELETE FROM audit_log WHERE action = 'settings.database'`)

	s.Close()
	if s, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	if s.Database().Dialect != Postgres {
		t.Fatal("a restart went back to SQLite")
	}
	check("after a restart")

	if _, err := s.MigrateDatabase(ctx, target); err == nil {
		t.Fatal("migrated to the database already in use")
	}
	second := freshPostgres(t, base)
	if _, err := s.CheckMigration(ctx, second); err != nil {
		t.Fatal(err)
	}
	if report, err := s.MigrateDatabase(ctx, second); err != nil || !report.Migrated || report.Source != Postgres {
		t.Fatalf("moving to another Postgres URL: %+v %v", report, err)
	}
	if url, _ := ConfiguredDatabaseURL(dir); url != second {
		t.Fatalf("saved URL %q", url)
	}
	check("on the second postgres")
	if _, err := s.MigrateDatabase(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if s.Database().Dialect != SQLite {
		t.Fatal("did not go back to SQLite")
	}
	check("back on sqlite")
	if _, err := s.MigrateDatabase(ctx, target); !errors.Is(err, ErrDatabaseNotEmpty) {
		t.Fatalf("migrating into a database that holds ent data: %v", err)
	}
	if _, err := s.CheckMigration(ctx, target); !errors.Is(err, ErrDatabaseNotEmpty) {
		t.Fatalf("checking a database that holds ent data: %v", err)
	}
}

func TestDigestsMatchAcrossEnginesAndCatchChanges(t *testing.T) {
	ctx := t.Context()
	lite, err := openSQLite(filepath.Join(t.TempDir(), "a.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer lite.Close()
	other, err := openSQLite(filepath.Join(t.TempDir(), "b.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	for _, db := range []*DB{lite, other} {
		if _, err := db.Exec(`CREATE TABLE t (a INTEGER, b TEXT, c REAL, d BLOB)`); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO t VALUES (1, 'x', 1.5, x'00ff'), (2, NULL, 0, NULL), (2, NULL, 0, NULL)`); err != nil {
			t.Fatal(err)
		}
	}
	columns := []string{"a", "b", "c", "d"}
	digest := func(db *DB) uint64 {
		sum, err := tableDigest(ctx, db.sql, "t", columns)
		if err != nil {
			t.Fatal(err)
		}
		return sum
	}
	if digest(lite) != digest(other) {
		t.Fatal("equal tables digest differently")
	}
	other.Exec(`UPDATE t SET b = 'y' WHERE a = 1`)
	if digest(lite) == digest(other) {
		t.Fatal("a changed value went unnoticed")
	}
	other.Exec(`UPDATE t SET b = 'x' WHERE a = 1`)
	other.Exec(`DELETE FROM t WHERE rowid = (SELECT MAX(rowid) FROM t)`)
	other.Exec(`INSERT INTO t VALUES (3, NULL, 0, NULL)`)
	if digest(lite) == digest(other) {
		t.Fatal("a swapped duplicate row went unnoticed")
	}
	if canonicalValue(int64(5)) != canonicalValue("5") || canonicalValue([]byte("ab")) != canonicalValue("ab") || canonicalValue(nil) == canonicalValue("") {
		t.Fatal("values that the engines return differently must digest the same, and NULL must not look like empty text")
	}
}
