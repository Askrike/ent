package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

func refusal(t *testing.T, s *Server, token, body string) api.Error {
	t.Helper()
	res := callBody(s, "POST", "/api/v1/sandboxes", token, body)
	if res.Code != http.StatusServiceUnavailable {
		t.Fatalf("got %d %s, want a capacity refusal", res.Code, res.Body.String())
	}
	var e api.Error
	if err := json.Unmarshal(res.Body.Bytes(), &e); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestCapacityRefusalNamesTheLargestSizeThatFitsUpToTheRequest(t *testing.T) {
	s := newTestServer(t)
	registerWorker(t, s, "a", "", 8192, allFeatures...)
	registerWorker(t, s, "b", "", 7168, allFeatures...)
	connectWorker(t, s, "a")
	connectWorker(t, s, "b")
	placedSandbox(t, s, "a", api.SandboxRunning, 2700)
	token := userToken(t, s, addUser(t, s, "asker", false))

	e := refusal(t, s, token, `{"cpus":4,"memoryMB":8192,"diskGB":40}`)
	want := api.Size{Name: "custom", CPUs: 4, MemoryMB: 5120, DiskGB: 40}
	if e.Fits == nil || *e.Fits != want {
		t.Fatalf("fits = %+v, want %+v (%s)", e.Fits, want, e.Error)
	}

	e = refusal(t, s, token, `{"cpus":40,"memoryMB":4096,"diskGB":20}`)
	want = api.Size{Name: "custom", CPUs: 32, MemoryMB: 4096, DiskGB: 20}
	if e.Fits == nil || *e.Fits != want {
		t.Fatalf("when only vCPUs are short, fits = %+v, want %+v (%s)", e.Fits, want, e.Error)
	}
}

func TestCapacityRefusalSuggestsNothingWhenNoSizeFits(t *testing.T) {
	s := newTestServer(t)
	registerWorker(t, s, "a", "", 4096, allFeatures...)
	connectWorker(t, s, "a")
	placedSandbox(t, s, "a", api.SandboxRunning, 2500)
	token := userToken(t, s, addUser(t, s, "asker", false))
	if e := refusal(t, s, token, `{"size":"medium"}`); e.Fits != nil {
		t.Fatalf("fits = %+v with only 572 MB free", e.Fits)
	}
}

func TestCapacityRefusalForAPickedWorkerSuggestsNoSizeWhenAnotherWorkerHasRoom(t *testing.T) {
	s := newTestServer(t)
	registerWorker(t, s, "small", "", 4096, allFeatures...)
	registerWorker(t, s, "big", "", 32768, allFeatures...)
	connectWorker(t, s, "small")
	connectWorker(t, s, "big")
	token := userToken(t, s, addUser(t, s, "asker", false))
	e := refusal(t, s, token, `{"cpus":2,"memoryMB":8192,"diskGB":30,"node":"worker-small"}`)
	if e.Fits != nil {
		t.Fatalf("fits = %+v, but worker-big has room for the full size: %s", e.Fits, e.Error)
	}
}

func TestAMembersCapacityRefusalNamesNoWorkersAndKeepsTheSizeThatFits(t *testing.T) {
	s := newTestServer(t)
	registerWorker(t, s, "a", "", 8192, allFeatures...)
	connectWorker(t, s, "a")
	placedSandbox(t, s, "a", api.SandboxRunning, 2700)
	member := userToken(t, s, addUser(t, s, "customer", false))
	admin := userToken(t, s, addUser(t, s, "operator", true))

	e := refusal(t, s, member, `{"cpus":4,"memoryMB":8192,"diskGB":40}`)
	if e.Code != api.ErrorNoRoom || e.Error != noRoomForSizeWithNothingRunning || e.Fits == nil {
		t.Fatalf("member refusal = %+v", e)
	}
	e = refusal(t, s, admin, `{"cpus":4,"memoryMB":8192,"diskGB":40}`)
	if e.Code != api.ErrorNoRoom || !strings.Contains(e.Error, "worker-a has") {
		t.Fatalf("admin refusal = %+v, want the worker's shortfall", e)
	}
}

func TestAMemberIsNotToldToPickASmallerSizeWhenNoneFits(t *testing.T) {
	s := newTestServer(t)
	registerWorker(t, s, "a", "", 8192, allFeatures...)
	connectWorker(t, s, "a")
	placedSandbox(t, s, "a", api.SandboxRunning, 6000)
	member := userToken(t, s, addUser(t, s, "customer", false))
	e := refusal(t, s, member, `{"cpus":2,"memoryMB":4096,"diskGB":30}`)
	if e.Code != api.ErrorNoRoom || e.Fits != nil || e.Error != noRoomWithNothingRunning {
		t.Fatalf("member refusal = %+v", e)
	}
}

func TestAMemberIsToldToStopASandboxOnlyWhenOneOfTheirsIsRunning(t *testing.T) {
	s := newTestServer(t)
	registerWorker(t, s, "a", "", 8192, allFeatures...)
	connectWorker(t, s, "a")
	running := placedSandbox(t, s, "a", api.SandboxRunning, 6000)
	owner, err := s.store.User(t.Context(), running.UserID)
	if err != nil {
		t.Fatal(err)
	}
	e := refusal(t, s, userToken(t, s, owner), `{"cpus":2,"memoryMB":4096,"diskGB":30}`)
	if e.Error != noRoomForAnySize {
		t.Fatalf("refusal to the owner of a running sandbox = %q", e.Error)
	}
	e = refusal(t, s, userToken(t, s, addUser(t, s, "newcomer", false)), `{"cpus":2,"memoryMB":4096,"diskGB":30}`)
	if e.Error != noRoomWithNothingRunning || strings.Contains(e.Error, "Stop a sandbox") {
		t.Fatalf("refusal to someone with nothing running = %q", e.Error)
	}
}

func TestAMemberWhoseSandboxCannotStartIsNotToldAboutWorkers(t *testing.T) {
	s := newTestServer(t)
	registerWorker(t, s, "full", "", 16384, allFeatures...)
	connectWorker(t, s, "full")
	placedSandbox(t, s, "full", api.SandboxRunning, 12288)
	stopped := placedSandbox(t, s, "full", api.SandboxStopped, 8192)
	_, _, err := s.startSandbox(t.Context(), stopped)
	if err == nil {
		t.Fatal("started without room")
	}
	member := context.WithValue(t.Context(), principalKey{}, principal{user: api.User{ID: "u1"}})
	if got := forCaller(member, err).Error(); got != noRoomToStart(stopped.Name) {
		t.Fatalf("member sees %q", got)
	}
	admin := context.WithValue(t.Context(), principalKey{}, principal{user: api.User{ID: "u2", Admin: true}})
	if got := forCaller(admin, err).Error(); !strings.Contains(got, "worker-full") {
		t.Fatalf("admin sees %q, want the worker's shortfall", got)
	}
}

func TestARoutineRunThatFindsNoRoomTellsAMemberInPlainWordsAndAnAdminWhichWorker(t *testing.T) {
	s := newTestServer(t)
	registerWorker(t, s, "full", "", 16384, allFeatures...)
	connectWorker(t, s, "full")
	placedSandbox(t, s, "full", api.SandboxRunning, 12288)
	stopped := placedSandbox(t, s, "full", api.SandboxStopped, 8192)
	operator := addUser(t, s, "operator", true)
	for _, tc := range []struct {
		userID string
		admin  bool
	}{{stopped.UserID, false}, {operator.ID, true}} {
		rec := store.RoutineRecord{ID: "rt_" + randomID(6), UserID: tc.userID, Name: "nightly", Prompt: "tick", Status: api.RoutineActive, Action: api.ActionStart,
			Place: api.Place{Kind: "sandbox", Sandbox: stopped.ID}}
		run := store.RunRecord{}
		run.ID = "run" + randomID(10)
		_, err := s.runSandbox(t.Context(), rec, &run)
		if err == nil {
			t.Fatal("started without room")
		}
		got := err.Error()
		if tc.admin && !strings.Contains(got, "worker-full") {
			t.Fatalf("admin's run reason = %q, want the worker's shortfall", got)
		}
		if !tc.admin && got != noRoomToStart(stopped.Name) {
			t.Fatalf("member's run reason = %q", got)
		}
	}
}

func TestCapacityRefusalOffersASmallerDiskWhenOnlyDiskIsShort(t *testing.T) {
	s := newTestServer(t)
	registerWorker(t, s, "a", "", 8192, allFeatures...)
	connectWorker(t, s, "a")
	reportDisk(t, s, "a", api.NodeReservedDiskGB+35, nil)
	token := userToken(t, s, addUser(t, s, "asker", false))

	e := refusal(t, s, token, `{"cpus":2,"memoryMB":2048,"diskGB":50}`)
	want := api.Size{Name: "custom", CPUs: 2, MemoryMB: 2048, DiskGB: 30}
	if e.Fits == nil || *e.Fits != want {
		t.Fatalf("fits = %+v, want %+v (%s)", e.Fits, want, e.Error)
	}

	reportDisk(t, s, "a", api.NodeReservedDiskGB+15, nil)
	if e := refusal(t, s, token, `{"cpus":2,"memoryMB":2048,"diskGB":50}`); e.Fits != nil {
		t.Fatalf("fits = %+v, but no disk of at least 20 GB fits", e.Fits)
	}
}

func TestAMemberIsNotToldToAddAWorkerWhenThereAreNone(t *testing.T) {
	s := newTestServer(t)
	member := userToken(t, s, addUser(t, s, "customer", false))
	admin := userToken(t, s, addUser(t, s, "operator", true))
	e := refusal(t, s, member, `{"cpus":2,"memoryMB":4096,"diskGB":30}`)
	if e.Code != api.ErrorNoRoom || e.Fits != nil || e.Error != noRoomWithNothingRunning {
		t.Fatalf("member refusal = %+v", e)
	}
	e = refusal(t, s, admin, `{"cpus":2,"memoryMB":4096,"diskGB":30}`)
	if !strings.Contains(e.Error, "ent worker add") {
		t.Fatalf("admin refusal = %+v, want how to add a worker", e)
	}
}

func TestWithCustomSizesOffACapacityRefusalOffersOnlyANamedSize(t *testing.T) {
	sizes, err := api.ParseSizes("small=2/2/25,medium=4/8/50")
	if err != nil {
		t.Fatal(err)
	}
	s := newServerWith(t, Config{Sizes: sizes, NoCustomSizes: true})
	registerWorker(t, s, "a", "", 8192, allFeatures...)
	connectWorker(t, s, "a")
	placedSandbox(t, s, "a", api.SandboxRunning, 2700)
	member := userToken(t, s, addUser(t, s, "customer", false))
	e := refusal(t, s, member, `{"size":"medium"}`)
	if e.Code != api.ErrorNoRoom || e.Fits == nil || e.Fits.Name != "small" || e.Error != noRoomForSizeWithNothingRunning {
		t.Fatalf("medium refused = %+v, want small offered", e)
	}
	placedSandbox(t, s, "a", api.SandboxRunning, 2500)
	e = refusal(t, s, member, `{"size":"small"}`)
	if e.Code != api.ErrorNoRoom || e.Fits != nil || e.Error != noRoomWithNothingRunning {
		t.Fatalf("small refused = %+v, want no size offered", e)
	}
}
