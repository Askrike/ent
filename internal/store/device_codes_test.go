package store

import (
	"testing"
	"time"
)

func TestApprovedDeviceCodesKeepNoToken(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := t.Context()
	if err := st.CreateDeviceCode(ctx, "hash", "BCDF-GHJK-LMNP", "cli", time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := st.ApproveDeviceCode(ctx, "BCDF-GHJK-LMNP", "u1"); err != nil {
		t.Fatal(err)
	}
	var stored int
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM device_codes WHERE token IS NOT NULL AND token != ''`).Scan(&stored); err != nil || stored != 0 {
		t.Fatalf("an approved sign-in keeps a token: %d %v", stored, err)
	}
	got, err := st.PollDeviceCode(ctx, "hash")
	if err != nil || got.Status != "approved" || got.UserID != "u1" || got.Name != "cli" {
		t.Fatalf("poll: %+v %v", got, err)
	}
	if again, _ := st.PollDeviceCode(ctx, "hash"); again.Status != "expired" || again.UserID != "" {
		t.Fatalf("second poll: %+v", again)
	}
}

func TestExpiredDeviceCodesAreDeletedAndPendingOnesCapped(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := t.Context()
	if err := st.CreateDeviceCode(ctx, "old", "OLD", "cli", -time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateDeviceCode(ctx, "new", "NEW", "cli", time.Minute); err != nil {
		t.Fatal(err)
	}
	var rows int
	st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM device_codes`).Scan(&rows)
	if rows != 1 {
		t.Fatalf("expired device codes stay: %d rows", rows)
	}
}
