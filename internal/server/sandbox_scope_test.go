package server

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/api"
)

func listedNames(t *testing.T, s *Server, path, token string) string {
	t.Helper()
	var listed []api.Sandbox
	if err := json.Unmarshal(call(s, "GET", path, token).Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, sb := range listed {
		names = append(names, sb.Name)
	}
	sort.Strings(names)
	return strings.Join(names, " ")
}

func TestSandboxListScopes(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	admin := addUser(t, s, "admin", true)
	member := addUser(t, s, "member", false)
	addSandbox(t, s, admin.ID, "sbmine", "")
	addSandbox(t, s, member.ID, "sbtheirs", "")
	adminToken, err := s.newAPIToken(ctx, admin.ID, "admin", nil)
	if err != nil {
		t.Fatal(err)
	}
	memberToken, err := s.newAPIToken(ctx, member.ID, "member", nil)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct{ path, token, want string }{
		{"/api/v1/sandboxes", adminToken.Token, "nsbmine nsbtheirs"},
		{"/api/v1/sandboxes?scope=mine", adminToken.Token, "nsbmine"},
		{"/api/v1/sandboxes?scope=others", adminToken.Token, "nsbtheirs"},
		{"/api/v1/sandboxes", memberToken.Token, "nsbtheirs"},
		{"/api/v1/sandboxes?scope=mine", memberToken.Token, "nsbtheirs"},
		{"/api/v1/sandboxes?scope=others", memberToken.Token, ""},
	}
	for _, c := range cases {
		if got := listedNames(t, s, c.path, c.token); got != c.want {
			t.Errorf("%s: got %q, want %q", c.path, got, c.want)
		}
	}
}
