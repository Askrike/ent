package cli

import (
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/api"
)

func TestRoomiestWorkerSkipsUnschedulableOnes(t *testing.T) {
	node := func(name string, total, alloc int, schedulable bool) api.Node {
		return api.Node{Name: name, Connected: true, Schedulable: schedulable, Info: api.NodeInfo{MemoryMB: total}, AllocMemMB: alloc}
	}
	nodes := []api.Node{node("full", 32768, 30720, true), node("draining", 65536, 0, false), node("roomy", 16384, 4096, true)}
	best, ok := roomiestWorker(nodes)
	if !ok || best.Name != "roomy" || best.FreeMemoryMB() != 16384-2457-4096 {
		t.Fatalf("roomiest = %s with %d MB free", best.Name, best.FreeMemoryMB())
	}
	if _, ok := roomiestWorker(nodes[1:2]); ok {
		t.Fatal("a draining worker counted as capacity")
	}
}

func TestCapacityLineWarnsWhenDiskLeavesNoRoom(t *testing.T) {
	roomy := api.Node{Name: "w2", Connected: true, Schedulable: true, Info: api.NodeInfo{MemoryMB: 32768, CPUs: 16}, Stats: api.NodeStats{DiskFreeGB: 50}, DiskGrowthMB: 80 * 1024}
	line := capacityLine(roomy, []api.Node{roomy})
	if !strings.Contains(line, "no worker has room for a small sandbox: w2 has 50 GB disk free, and its running sandboxes can still grow by 80 GB") {
		t.Fatalf("capacity line = %q", line)
	}
	roomy.DiskGrowthMB = 0
	if line := capacityLine(roomy, []api.Node{roomy}); !strings.Contains(line, "memory free on w2") || strings.Contains(line, "no worker") {
		t.Fatalf("capacity line with room = %q", line)
	}
}
