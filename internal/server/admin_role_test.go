package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

func setAdmin(t *testing.T, s *Server, actor, target api.User, admin bool) *httptest.ResponseRecorder {
	t.Helper()
	body := `{"admin":false}`
	if admin {
		body = `{"admin":true}`
	}
	return callBody(s, "POST", "/api/v1/admin/users/"+target.ID+"/admin", userToken(t, s, actor), body)
}

func TestAdminsCanPromoteAndDemoteOtherUsers(t *testing.T) {
	s := newTestServer(t)
	owner := addUser(t, s, "boss", true)
	alice := addUser(t, s, "alice", false)
	bob := addUser(t, s, "bob", false)

	if got := call(s, "GET", "/api/v1/admin/users", userToken(t, s, alice)); got.Code != http.StatusForbidden {
		t.Fatalf("a member listing users: %d", got.Code)
	}
	if got := setAdmin(t, s, alice, alice, true); got.Code != http.StatusForbidden {
		t.Fatalf("a member promoting themselves: %d", got.Code)
	}
	got := setAdmin(t, s, owner, alice, true)
	if got.Code != http.StatusOK {
		t.Fatalf("promote: %d %s", got.Code, got.Body)
	}
	if row := decode[api.AdminUser](t, got); !row.Admin {
		t.Fatalf("promoted row %+v", row)
	}
	if got := call(s, "GET", "/api/v1/admin/users", userToken(t, s, alice)); got.Code != http.StatusOK {
		t.Fatalf("a promoted admin listing users: %d", got.Code)
	}
	if got := setAdmin(t, s, alice, bob, true); got.Code != http.StatusOK {
		t.Fatalf("a promoted admin promoting another: %d %s", got.Code, got.Body)
	}
	if got := setAdmin(t, s, alice, owner, false); got.Code != http.StatusBadRequest || !strings.Contains(got.Body.String(), "owns this server") {
		t.Fatalf("demoting the owner: %d %s", got.Code, got.Body)
	}
	if got := setAdmin(t, s, alice, alice, false); got.Code != http.StatusBadRequest {
		t.Fatalf("demoting yourself: %d %s", got.Code, got.Body)
	}
	if got := suspend(t, s, owner, bob, "x"); got.Code != http.StatusBadRequest {
		t.Fatalf("suspending an admin: %d", got.Code)
	}
	if got := setAdmin(t, s, alice, bob, false); got.Code != http.StatusOK {
		t.Fatalf("demote: %d %s", got.Code, got.Body)
	}
	if got := call(s, "GET", "/api/v1/admin/users", userToken(t, s, bob)); got.Code != http.StatusForbidden {
		t.Fatalf("a demoted user listing users: %d", got.Code)
	}
	if first, _ := s.store.AdminUser(t.Context()); first.ID != owner.ID {
		t.Fatalf("the owner changed to %s", first.Login)
	}
	detail := decode[api.AdminUserDetail](t, call(s, "GET", "/api/v1/admin/users/"+owner.ID, userToken(t, s, alice)))
	if !detail.Owner {
		t.Fatal("the owner's detail is not marked as the owner")
	}

	entries, err := s.store.Audit(t.Context(), store.AuditQuery{Action: "user.admin"})
	if err != nil {
		t.Fatal(err)
	}
	roles := []string{}
	for _, e := range entries {
		if e.Action == "user.admin" {
			roles = append(roles, e.ActorLogin+">"+e.TargetLabel)
		}
	}
	if strings.Join(roles, ",") != "alice>bob,alice>bob,boss>alice" {
		t.Fatalf("audit of role changes: %v", roles)
	}
}

func TestOnlySignedInActiveUsersCanBecomeAdmins(t *testing.T) {
	s := newTestServer(t)
	owner := addUser(t, s, "boss", true)
	invited := api.User{ID: "u" + randomID(10), Login: "newbie", CreatedAt: time.Now().UTC()}
	if err := s.store.CreateUser(t.Context(), invited); err != nil {
		t.Fatal(err)
	}
	if got := setAdmin(t, s, owner, invited, true); got.Code != http.StatusBadRequest {
		t.Fatalf("promoting an invited user: %d %s", got.Code, got.Body)
	}
	mallory := addUser(t, s, "mallory", false)
	if got := suspend(t, s, owner, mallory, "x"); got.Code != http.StatusOK {
		t.Fatal(got.Body)
	}
	if got := setAdmin(t, s, owner, mallory, true); got.Code != http.StatusBadRequest {
		t.Fatalf("promoting a suspended user: %d %s", got.Code, got.Body)
	}
}

func TestPinnedOwnerStaysOwnerWhenAnOlderUserIsPromoted(t *testing.T) {
	s := newTestServer(t)
	older := addUser(t, s, "older", false)
	time.Sleep(1100 * time.Millisecond)
	owner := addUser(t, s, "boss", true)
	if err := s.store.SetSetting(t.Context(), adminPinSetting, "BOSS"); err != nil {
		t.Fatal(err)
	}
	if got := setAdmin(t, s, owner, older, true); got.Code != http.StatusOK {
		t.Fatal(got.Body)
	}
	if first, _ := s.store.AdminUser(t.Context()); first.ID != owner.ID {
		t.Fatalf("owner is %s", first.Login)
	}
}
