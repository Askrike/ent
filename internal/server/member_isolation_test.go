package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

func TestMembersCannotReachAdminRoutesOrAnotherMembersThings(t *testing.T) {
	s := newTestServer(t)
	ctx := t.Context()
	addUser(t, s, "admin", true)
	bob := addUser(t, s, "bob", false)
	carol := addUser(t, s, "carol", false)
	addSandbox(t, s, bob.ID, "sbbob", "")
	addSandbox(t, s, carol.ID, "sbcarol", "")
	if err := s.store.CreateTemplate(ctx, store.TemplateRecord{Template: api.Template{ID: "tpcarol", UserID: carol.ID, Name: "carols", CreatedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	routine := store.RoutineRecord{ID: "rtcarol", UserID: carol.ID, Name: "carols", Prompt: "x", Status: api.RoutineActive, Action: api.ActionStart, Place: api.Place{Kind: "sandbox", Sandbox: "sbcarol"}, Policy: defaultPolicy(api.ActionStart, nil), Timezone: "UTC", CreatedBy: "user"}
	if err := s.store.CreateRoutine(ctx, routine, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.store.AdmitRun(ctx, store.Admission{Run: store.RunRecord{ID: "runcarol", RoutineID: "rtcarol", TriggerID: "manual", DedupKey: "kcarol", Prompt: "x", ScheduledFor: &now}, Manual: true, Now: now}); err != nil {
		t.Fatal(err)
	}
	carolToken := userToken(t, s, carol)
	tokens, err := s.store.ListAPITokens(ctx, carol.ID)
	if err != nil || len(tokens) == 0 {
		t.Fatalf("carol's tokens: %v %v", tokens, err)
	}
	ids := map[string]string{
		"/api/v1/sandboxes/": "sbcarol",
		"/api/v1/templates/": "tpcarol",
		"/api/v1/routines/":  "rtcarol",
		"/api/v1/runs/":      "runcarol",
		"/api/v1/tokens/":    tokens[0].ID,
		"/api/v1/users/":     carol.ID,
		"/api/v1/admin/":     carol.ID,
	}
	bobToken := userToken(t, s, bob)
	routes := registeredRoutes(t)
	sort.SliceStable(routes, func(i, j int) bool {
		return !strings.HasPrefix(routes[i].pattern, "DELETE ") && strings.HasPrefix(routes[j].pattern, "DELETE ")
	})
	for _, r := range routes {
		if r.guard == "" || r.guard == "meta" {
			continue
		}
		method, path, _ := strings.Cut(r.pattern, " ")
		if !strings.Contains(path, "{") && r.guard != "adminAuth" {
			continue
		}
		id := "x"
		for prefix, v := range ids {
			if strings.HasPrefix(path, prefix) {
				id = v
			}
		}
		path = strings.Replace(path, "{id}", id, 1)
		path = pathWildcard.ReplaceAllString(path, "x")
		rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		req := httptest.NewRequest(method, "https://ent.example.com"+path, strings.NewReader("{}")).WithContext(rctx)
		req.Header.Set("Authorization", "Bearer "+bobToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		cancel()
		if r.guard == "adminAuth" && rec.Code != http.StatusForbidden {
			t.Errorf("%s: member got %d on admin route %s", r.at, rec.Code, r.pattern)
			continue
		}
		if id != "x" && rec.Code < 300 {
			t.Errorf("%s: member got %d on %s %s, which belongs to another member", r.at, rec.Code, method, path)
		}
	}
	if got := call(s, "GET", "/api/v1/me", bobToken).Code; got != http.StatusOK {
		t.Fatalf("bob's token stopped working during the sweep: %d", got)
	}
	if got := call(s, "GET", "/api/v1/me", carolToken).Code; got != http.StatusOK {
		t.Fatalf("carol's token stopped working: %d", got)
	}
	if sb, err := s.store.Sandbox(ctx, "sbcarol"); err != nil || sb.UserID != carol.ID {
		t.Fatalf("carol's sandbox changed: %+v %v", sb, err)
	}
}
