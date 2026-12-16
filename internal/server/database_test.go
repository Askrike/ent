package server

import (
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestAdminsSeeAndGuardTheDatabase(t *testing.T) {
	s := newServerWith(t, Config{})
	admin := addUser(t, s, "admin", true)
	member := addUser(t, s, "alice", false)
	adminToken, memberToken := userToken(t, s, admin), userToken(t, s, member)

	if got := callBody(s, "GET", "/api/v1/admin/database", memberToken, ""); got.Code != http.StatusForbidden {
		t.Fatalf("member read the database settings: %d", got.Code)
	}
	if got := callBody(s, "PUT", "/api/v1/admin/database", memberToken, `{"engine":"postgres","url":"postgresql://x@h/db"}`); got.Code != http.StatusForbidden {
		t.Fatalf("member switched the database: %d", got.Code)
	}
	overview := decode[api.AdminOverview](t, callBody(s, "GET", "/api/v1/admin/overview", adminToken, ""))
	want := "sqlite"
	if os.Getenv("ENT_TEST_POSTGRES_URL") != "" {
		want = "postgres"
	}
	if overview.Database.Engine != want || overview.Database.Location == "" {
		t.Fatalf("overview database %+v", overview.Database)
	}
	for _, bad := range []string{`{"engine":"mysql"}`, `{"engine":"postgres","url":"mysql://h/db"}`, `{"engine":"postgres","url":""}`, `not json`} {
		if got := callBody(s, "PUT", "/api/v1/admin/database", adminToken, bad); got.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d", bad, got.Code)
		}
	}
	if got := callBody(s, "PUT", "/api/v1/admin/database", adminToken, `{"engine":"postgres","url":"postgresql://nobody:hunter2@127.0.0.1:1/none"}`); got.Code != http.StatusBadGateway {
		t.Fatalf("unreachable database: %d %s", got.Code, got.Body)
	} else if body := got.Body.String(); strings.Contains(body, "hunter2") {
		t.Fatalf("the error repeats the password: %s", body)
	}
	if got := callBody(s, "POST", "/api/v1/admin/database/check", memberToken, `{"engine":"sqlite"}`); got.Code != http.StatusForbidden {
		t.Fatalf("member checked a migration: %d", got.Code)
	}
	if got := callBody(s, "POST", "/api/v1/admin/database/check", adminToken, `{"engine":"mysql"}`); got.Code != http.StatusBadRequest {
		t.Fatalf("check with a bad engine: %d", got.Code)
	}
	if got := decode[api.Database](t, callBody(s, "GET", "/api/v1/admin/database", adminToken, "")); got.Engine != want {
		t.Fatalf("a failed switch changed the database: %+v", got)
	}
	entries, err := s.store.Audit(t.Context(), store.AuditQuery{})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(fmt.Sprint(e.Details), "hunter2") {
			t.Fatalf("the audit log holds the password: %+v", e)
		}
	}
}

func emptyPostgres(t *testing.T) string {
	base := os.Getenv("ENT_TEST_POSTGRES_URL")
	if base == "" {
		t.Skip("ENT_TEST_POSTGRES_URL is not set")
	}
	db, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	schema := "ent_migrate_" + strings.ToLower(randomID(8))
	if _, err := db.Exec(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatal(err)
	}
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	return base + sep + "search_path=" + schema
}

func TestAdminsCheckThenMigrateTheDatabase(t *testing.T) {
	target := emptyPostgres(t)
	t.Setenv("ENT_TEST_POSTGRES_URL", "")
	s := newServerWith(t, Config{})
	admin := addUser(t, s, "admin", true)
	token := userToken(t, s, admin)
	body := `{"engine":"postgres","url":"` + target + `"}`

	checked := decode[api.Database](t, callBody(s, "POST", "/api/v1/admin/database/check", token, body))
	if checked.Engine != "sqlite" || checked.Migration == nil || checked.Migration.Migrated || checked.Migration.Rows == 0 || checked.Migration.Verified != checked.Migration.Tables || checked.Migration.To != "postgres" {
		t.Fatalf("check %+v %+v", checked, checked.Migration)
	}
	migrated := decode[api.Database](t, callBody(s, "PUT", "/api/v1/admin/database", token, body))
	if migrated.Engine != "postgres" || migrated.Migration == nil || !migrated.Migration.Migrated || strings.Contains(migrated.Location, "test") {
		t.Fatalf("migrate %+v %+v", migrated, migrated.Migration)
	}
	if got := callBody(s, "GET", "/api/v1/admin/overview", token, ""); got.Code != http.StatusOK {
		t.Fatalf("overview after migrating: %d %s", got.Code, got.Body)
	}
	if got := callBody(s, "PUT", "/api/v1/admin/database", token, body); got.Code != http.StatusConflict {
		t.Fatalf("migrating to the database in use: %d", got.Code)
	}
	entries, err := s.store.Audit(t.Context(), store.AuditQuery{})
	if err != nil {
		t.Fatal(err)
	}
	var actions []string
	for _, e := range entries {
		actions = append(actions, e.Action)
		if strings.Contains(fmt.Sprint(e.Details), "test@") {
			t.Fatalf("the audit log holds the password: %+v", e)
		}
	}
	if !strings.Contains(strings.Join(actions, ","), "settings.database_check") {
		t.Fatalf("the check before migrating is missing from the audit log, which moved with the data: %v", actions)
	}
}
