package server

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/anforsm/bat.dev/internal/api"
)

func TestForkNeedsAWorkerThatCanFork(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	owner := addUser(t, s, "owner", false)
	if err := s.store.CreateNode(ctx, api.Node{ID: "node", Name: "old-worker", Info: api.NodeInfo{KVM: true}}, "hash"); err != nil {
		t.Fatal(err)
	}
	addSandbox(t, s, owner.ID, "sbsource", "")
	res := call(s, "POST", "/api/v1/sandboxes/sbsource/fork", userToken(t, s, owner))
	if res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), "restart its bat-worker") {
		t.Fatalf("got %d %s", res.Code, res.Body.String())
	}
}

func TestForkIsScopedToSandboxesTheCallerManages(t *testing.T) {
	s := newTestServer(t)
	owner := addUser(t, s, "owner", false)
	stranger := addUser(t, s, "stranger", false)
	addSandbox(t, s, owner.ID, "sbsource", "")
	if got := call(s, "POST", "/api/v1/sandboxes/sbsource/fork", userToken(t, s, stranger)).Code; got != http.StatusNotFound {
		t.Fatalf("stranger fork: got %d", got)
	}
}

func TestForkNames(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	owner := addUser(t, s, "owner", false)
	if got := s.forkName(ctx, "app"); got != "app-fork" {
		t.Fatalf("got %s", got)
	}
	rec := addSandbox(t, s, owner.ID, "sbone", "")
	s.store.RenameSandbox(ctx, rec.ID, "app-fork")
	if got := s.forkName(ctx, "app"); got != "app-fork-2" {
		t.Fatalf("got %s", got)
	}
	long := strings.Repeat("a", 39) + "-b"
	if got := s.forkName(ctx, long); len(got) > 40 || !nameRe.MatchString(got) {
		t.Fatalf("invalid name %q", got)
	}
}

func TestSandboxNamesNeedALetter(t *testing.T) {
	for name, want := range map[string]bool{"web-3": true, "8000": false, "2024-01": false, "a": true, "-x": false, "x-": false} {
		if got := validSandboxName(name); got != want {
			t.Errorf("validSandboxName(%q) = %v, want %v", name, got, want)
		}
	}
}
