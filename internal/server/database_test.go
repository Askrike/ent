package server

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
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
