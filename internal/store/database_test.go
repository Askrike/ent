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

func freshPostgres(t *testing.T) string {
	base := testPostgresURL(t)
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
	target := freshPostgres(t)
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

	if _, err := s.SwitchDatabase(ctx, "postgres://nobody@127.0.0.1:1/none"); err == nil {
		t.Fatal("switched to a database that does not answer")
	}
	report, err := s.SwitchDatabase(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	if report.Rows == 0 {
		t.Fatalf("copied nothing: %+v", report)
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

	if _, err := s.SwitchDatabase(ctx, target); err == nil {
		t.Fatal("switched to the database already in use")
	}
	if _, err := s.SwitchDatabase(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if s.Database().Dialect != SQLite {
		t.Fatal("did not go back to SQLite")
	}
	check("back on sqlite")
	if _, err := s.SwitchDatabase(ctx, target); !errors.Is(err, ErrDatabaseNotEmpty) {
		t.Fatalf("switching into a database that holds ent data: %v", err)
	}
}
