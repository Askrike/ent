package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

func TestMigrateRunsEachStepOnce(t *testing.T) {
	ctx := context.Background()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	base, err := schemaVersion(ctx, st.db)
	if err != nil || base != len(migrations) {
		t.Fatalf("version after open = %d, %v; want %d", base, err, len(migrations))
	}
	runs := 0
	steps := append(append([]migration{}, migrations...), func(ctx context.Context, tx *sql.Tx) error {
		runs++
		_, err := tx.ExecContext(ctx, `CREATE TABLE migrate_probe (id INTEGER)`)
		return err
	})
	for range 2 {
		if err := migrate(ctx, st.db, steps); err != nil {
			t.Fatal(err)
		}
	}
	if runs != 1 {
		t.Fatalf("new step ran %d times", runs)
	}
	if v, _ := schemaVersion(ctx, st.db); v != len(steps) {
		t.Fatalf("version = %d, want %d", v, len(steps))
	}
	if err := migrate(ctx, st.db, migrations); err == nil {
		t.Fatal("an older build accepted a newer schema")
	}
}

func TestMigrateRollsBackAFailedStep(t *testing.T) {
	ctx := context.Background()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	boom := errors.New("boom")
	steps := append(append([]migration{}, migrations...), func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `CREATE TABLE half_done (id INTEGER)`); err != nil {
			return err
		}
		return boom
	})
	if err := migrate(ctx, st.db, steps); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if v, _ := schemaVersion(ctx, st.db); v != len(migrations) {
		t.Fatalf("version moved to %d", v)
	}
	var n int
	st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE name = 'half_done'`).Scan(&n)
	if n != 0 {
		t.Fatal("failed step left a table behind")
	}
}
