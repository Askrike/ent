package server

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

func reportDisk(t *testing.T, s *Server, nodeID string, freeGB int, used map[string]int) {
	t.Helper()
	stats := api.NodeStats{DiskFreeGB: freeGB, SandboxDiskMB: used}
	if err := s.store.UpdateNodeRuntime(t.Context(), nodeID, nil, &stats, nil, ""); err != nil {
		t.Fatal(err)
	}
}

func sandboxWithDisk(t *testing.T, s *Server, nodeID string, state api.SandboxState, diskGB int) store.SandboxRecord {
	t.Helper()
	owner := addUser(t, s, "owner-"+randomID(4), false)
	rec := store.SandboxRecord{Sandbox: api.Sandbox{
		ID: "sb" + randomID(10), Name: "sb-" + randomID(6), NodeID: nodeID, State: state,
		Size: "custom", CPUs: 1, MemoryMB: 1024, DiskGB: diskGB, UserID: owner.ID, CreatedAt: time.Now().UTC(),
	}}
	if err := s.store.CreateSandbox(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	stored, err := s.store.Sandbox(t.Context(), rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	return stored
}

func TestAWorkerViewCountsTheDiskItsSandboxesMayStillWriteAndHidesTheirIDs(t *testing.T) {
	s := newTestServer(t)
	registerWorker(t, s, "a", "", 65536, allFeatures...)
	connectWorker(t, s, "a")
	reported := sandboxWithDisk(t, s, "a", api.SandboxRunning, 50)
	sandboxWithDisk(t, s, "a", api.SandboxStopped, 30)
	reportDisk(t, s, "a", 200, map[string]int{reported.ID: 4096})

	n, err := s.nodeView(t.Context(), "a")
	if err != nil {
		t.Fatal(err)
	}
	if want := 46*1024 + 30*1024; n.DiskGrowthMB != want {
		t.Fatalf("growth = %d MB, want %d", n.DiskGrowthMB, want)
	}
	b, _ := json.Marshal(n)
	if strings.Contains(string(b), reported.ID) {
		t.Fatalf("the worker view leaks sandbox IDs: %s", b)
	}
	if n.ReservedMemMB != api.DefaultReservedMemoryMB(65536) {
		t.Fatalf("reserved = %d", n.ReservedMemMB)
	}
}

func TestPlacementRefusesAWorkerWhoseThinDisksCouldFillIt(t *testing.T) {
	s := newTestServer(t)
	registerWorker(t, s, "a", "", 65536, allFeatures...)
	connectWorker(t, s, "a")
	first := sandboxWithDisk(t, s, "a", api.SandboxRunning, 50)
	second := sandboxWithDisk(t, s, "a", api.SandboxRunning, 50)
	reportDisk(t, s, "a", 120, map[string]int{first.ID: 100, second.ID: 100})

	_, err := s.schedule(t.Context(), api.Sizes[1], inGroup(""))
	if err == nil || !strings.Contains(err.Error(), "worker-a has 120 GB disk free, and its sandboxes can still grow by 100 GB") {
		t.Fatalf("a 50 GB sandbox went onto 120 GB that two 50 GB sandboxes may still fill: %v", err)
	}
	small := api.Size{Name: "custom", CPUs: 2, MemoryMB: 4096, DiskGB: 15}
	if _, err := s.schedule(t.Context(), small, inGroup("")); err != nil {
		t.Fatalf("a 15 GB sandbox fits: %v", err)
	}
}

func TestStartingOnItsOwnWorkerDoesNotCountTheSandboxsDiskTwice(t *testing.T) {
	s := newTestServer(t)
	registerWorker(t, s, "a", "", 65536, allFeatures...)
	connectWorker(t, s, "a")
	running := sandboxWithDisk(t, s, "a", api.SandboxRunning, 20)
	stopped := sandboxWithDisk(t, s, "a", api.SandboxStopped, 20)
	reportDisk(t, s, "a", 45, map[string]int{running.ID: 0, stopped.ID: 1024})

	started, ok, err := s.startSandbox(t.Context(), stopped)
	if err != nil || !ok || started.State == api.SandboxMoving {
		t.Fatalf("start on its own worker = %s, %v, %v", started.State, ok, err)
	}
	if _, err := s.schedule(t.Context(), api.Size{CPUs: 1, MemoryMB: 1024, DiskGB: 20}, inGroup("")); err == nil {
		t.Fatal("a new 20 GB disk fit in 45 GB that holds 39 GB of promised growth")
	}
}

func TestSavingATemplateNeedsOnlyTheDiskItsSourceUses(t *testing.T) {
	s := newTestServer(t)
	registerWorker(t, s, "a", "", 65536, allFeatures...)
	connectWorker(t, s, "a")
	src := sandboxWithDisk(t, s, "a", api.SandboxStopped, 50)
	reportDisk(t, s, "a", 60, map[string]int{src.ID: 3 * 1024})

	tpl := store.TemplateRecord{}
	tpl.ID, tpl.Name = "tpl1", "web-base"
	if _, err := s.placeCopy(t.Context(), sandboxCopy{src: src, size: sizeOf(src), template: &tpl, noBoot: true, backingFor: tpl.ID}); err != nil {
		t.Fatalf("a 3 GB template copy did not fit in 60 GB: %v", err)
	}
	if _, err := s.placeCopy(t.Context(), sandboxCopy{src: src, size: sizeOf(src), fork: true}); err == nil {
		t.Fatal("a fork that may grow to 50 GB fit next to a source that may grow by 47 GB in 60 GB")
	}
}

func TestTheAdminCanChangeTheMemoryAWorkerKeepsForItsHost(t *testing.T) {
	s := newTestServer(t)
	registerWorker(t, s, "a", "", 32768, allFeatures...)
	connectWorker(t, s, "a")
	placedSandbox(t, s, "a", api.SandboxRunning, 26624)
	small := api.Size{Name: "custom", CPUs: 1, MemoryMB: 2048, DiskGB: 20}
	if _, err := s.schedule(t.Context(), small, inGroup("")); err == nil {
		t.Fatal("placed into the default host share")
	}
	keep := 2048
	if err := s.store.UpdateNode(t.Context(), "a", api.UpdateNodeRequest{ReservedMemoryMB: &keep}); err != nil {
		t.Fatal(err)
	}
	n, err := s.schedule(t.Context(), small, inGroup(""))
	if err != nil || n.ReservedMemMB != 2048 || n.ReservedMemOverrideMB != 2048 {
		t.Fatalf("after the override: %+v, %v", n, err)
	}
	auto := 0
	s.store.UpdateNode(t.Context(), "a", api.UpdateNodeRequest{ReservedMemoryMB: &auto})
	if n, _ := s.nodeView(t.Context(), "a"); n.ReservedMemMB != api.DefaultReservedMemoryMB(32768) {
		t.Fatalf("auto did not go back to the default: %d", n.ReservedMemMB)
	}
}

func TestReservedMemoryProblem(t *testing.T) {
	for mb, want := range map[int]string{
		0:     "",
		4096:  "",
		-1:    "cannot be negative",
		100:   "at least 512 MB",
		32768: "keep less than that",
	} {
		got := reservedMemoryProblem(mb, 32768)
		if want == "" && got != "" || want != "" && !strings.Contains(got, want) {
			t.Errorf("reservedMemoryProblem(%d) = %q, want %q", mb, got, want)
		}
	}
}

func TestAMoveCountsTheWholeDiskOnTheNewWorker(t *testing.T) {
	s := newTestServer(t)
	registerWorker(t, s, "from", "", 65536, allFeatures...)
	registerWorker(t, s, "to", "", 65536, allFeatures...)
	connectWorker(t, s, "from")
	connectWorker(t, s, "to")
	moving := sandboxWithDisk(t, s, "from", api.SandboxStopped, 50)
	there := sandboxWithDisk(t, s, "to", api.SandboxRunning, 50)
	reportDisk(t, s, "from", 500, map[string]int{moving.ID: 2048})
	reportDisk(t, s, "to", 90, map[string]int{there.ID: 10 * 1024})

	_, err := s.elsewhere(t.Context(), moving, sizeOf(moving), "")
	if err == nil || !strings.Contains(err.Error(), "worker-to has 90 GB disk free, and its sandboxes can still grow by 40 GB") {
		t.Fatalf("a 50 GB disk moved onto 90 GB that already holds 40 GB of growth: %v", err)
	}
	reportDisk(t, s, "to", 100, map[string]int{there.ID: 10 * 1024})
	if n, err := s.elsewhere(t.Context(), moving, sizeOf(moving), ""); err != nil || n.ID != "to" {
		t.Fatalf("with room the move went to %q: %v", n.ID, err)
	}
}
