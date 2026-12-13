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

func TestForkRemembersItsSourceThroughRenamesAndDeletion(t *testing.T) {
	s := newTestServer(t)
	ctx := t.Context()
	registerWorker(t, s, "w", "", 32768, allFeatures...)
	attachMovingWorker(t, s, "w")
	src := placedSandbox(t, s, "w", api.SandboxStopped, 4096)
	owner := addUser(t, s, "forker", false)
	fork, err := s.forkSandbox(ctx, src, "the-fork", owner, "")
	if err != nil {
		t.Fatal(err)
	}
	if fork.ForkedFrom == nil || fork.ForkedFrom.ID != src.ID || fork.ForkedFrom.Name != src.Name || fork.ForkedFrom.Deleted {
		t.Fatalf("forkedFrom = %+v, want %s (%s)", fork.ForkedFrom, src.ID, src.Name)
	}
	if fork.ParentID != "" {
		t.Fatalf("a fork made by a person has no managing sandbox, got %q", fork.ParentID)
	}
	if src.ForkedFrom != nil {
		t.Fatalf("the source was not forked from anything, got %+v", src.ForkedFrom)
	}

	s.store.RenameSandbox(ctx, src.ID, "renamed-source")
	got, _ := s.store.Sandbox(ctx, fork.ID)
	if got.ForkedFrom == nil || got.ForkedFrom.Name != "renamed-source" || got.ForkedFrom.Deleted {
		t.Fatalf("after a rename, forkedFrom = %+v", got.ForkedFrom)
	}

	if err := s.store.DeleteSandbox(ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	got, _ = s.store.Sandbox(ctx, fork.ID)
	if got.ForkedFrom == nil || got.ForkedFrom.ID != src.ID || got.ForkedFrom.Name != "renamed-source" || !got.ForkedFrom.Deleted {
		t.Fatalf("after deleting the source, forkedFrom = %+v", got.ForkedFrom)
	}
	all, _ := s.store.ListSandboxes(ctx, "")
	for _, r := range all {
		if r.ID == fork.ID && (r.ForkedFrom == nil || !r.ForkedFrom.Deleted) {
			t.Fatalf("listed forkedFrom = %+v", r.ForkedFrom)
		}
	}
	body := call(s, "GET", "/api/v1/sandboxes/"+fork.ID, userToken(t, s, owner)).Body.String()
	if !strings.Contains(body, `"forkedFrom":{"id":"`+src.ID+`","name":"renamed-source","deleted":true}`) {
		t.Fatalf("the API does not show the fork's source: %s", body)
	}
}
