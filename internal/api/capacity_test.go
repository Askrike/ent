package api

import (
	"strings"
	"testing"
)

func readyNode(memoryMB, allocMB, diskFreeGB int) Node {
	return Node{
		Name:       "home",
		Connected:  true,
		Info:       NodeInfo{CPUs: 16, MemoryMB: memoryMB, KVM: true},
		Stats:      NodeStats{DiskFreeGB: diskFreeGB, SandboxDiskMB: map[string]int{}},
		Image:      ImageStatus{State: ImageReady},
		AllocMemMB: allocMB,
	}
}

func TestTheHostKeepsFifteenPercentOfItsMemoryAndAtLeastTwoGigabytes(t *testing.T) {
	cases := []struct{ total, want int }{
		{8192, 2048},
		{13653, 2048},
		{31744, 4761},
		{65536, 9830},
		{262144, 39321},
	}
	for _, c := range cases {
		if got := DefaultReservedMemoryMB(c.total); got != c.want {
			t.Errorf("DefaultReservedMemoryMB(%d) = %d, want %d", c.total, got, c.want)
		}
	}
}

func TestAHostWith31GBAnd30GBAllocatedRefusesAnother2GBSandbox(t *testing.T) {
	n := readyNode(31*1024, 30*1024, 500)
	problem := n.Shortfall(Size{CPUs: 2, MemoryMB: 2048, DiskGB: 20})
	if problem != "home has 0 MB memory free" {
		t.Fatalf("shortfall = %q", problem)
	}
}

func TestAHostWith31GBNeverAllocatesMoreThanItsMemoryLessTheHostShare(t *testing.T) {
	n := readyNode(31*1024, 0, 500)
	limit := 31*1024 - DefaultReservedMemoryMB(31*1024)
	if n.FreeMemoryMB() != limit {
		t.Fatalf("free = %d, want %d", n.FreeMemoryMB(), limit)
	}
	n.AllocMemMB = limit - 1024
	if problem := n.Shortfall(Size{CPUs: 1, MemoryMB: 1024, DiskGB: 20}); problem != "" {
		t.Fatalf("a sandbox that fits was refused: %s", problem)
	}
	if problem := n.Shortfall(Size{CPUs: 1, MemoryMB: 1536, DiskGB: 20}); problem == "" {
		t.Fatal("a sandbox that reaches into the host's share was accepted")
	}
}

func TestTheWorkersOwnReservationAndTheAdminOverrideWin(t *testing.T) {
	n := readyNode(32768, 0, 500)
	n.Info.ReservedMemoryMB = 8192
	if n.HostMemoryMB() != 8192 || n.FreeMemoryMB() != 24576 {
		t.Fatalf("worker setting ignored: reserve %d, free %d", n.HostMemoryMB(), n.FreeMemoryMB())
	}
	n.ReservedMemOverrideMB = 1024
	if n.HostMemoryMB() != 1024 || n.FreeMemoryMB() != 31744 {
		t.Fatalf("admin override ignored: reserve %d, free %d", n.HostMemoryMB(), n.FreeMemoryMB())
	}
}

func TestAnOlderWorkerThatReportsNoReservationGetsTheDefault(t *testing.T) {
	n := readyNode(65536, 0, 500)
	if n.HostMemoryMB() != DefaultReservedMemoryMB(65536) {
		t.Fatalf("reserve = %d", n.HostMemoryMB())
	}
}

func TestDiskCountsWhatExistingSandboxesMayStillWrite(t *testing.T) {
	n := readyNode(65536, 0, 100)
	n.Stats.SandboxDiskMB = map[string]int{"a": 2048, "b": 10 * 1024}
	n.DiskGrowthMB = n.DiskGrowthOf("a", 100) + n.DiskGrowthOf("b", 60)
	if n.DiskGrowthMB != 98*1024+50*1024 {
		t.Fatalf("growth = %d MB", n.DiskGrowthMB)
	}
	if problem := n.Shortfall(Size{CPUs: 2, MemoryMB: 4096, DiskGB: 42}); problem != "" {
		t.Fatalf("42 GB fits in (100 - 5) x 2 - 148: %s", problem)
	}
	problem := n.Shortfall(Size{CPUs: 2, MemoryMB: 4096, DiskGB: 43})
	if problem != "home has 100 GB disk free, and its running sandboxes can still grow by 148 GB, which leaves room for a disk of 42 GB at most" {
		t.Fatalf("shortfall = %q", problem)
	}
}

func TestDiskOvercommitOfThinOverlaysIsRefused(t *testing.T) {
	n := readyNode(262144, 0, 120)
	for _, id := range []string{"a", "b", "c", "d"} {
		n.Stats.SandboxDiskMB[id] = 100
		n.DiskGrowthMB += n.DiskGrowthOf(id, 50)
	}
	if problem := n.Shortfall(Size{CPUs: 2, MemoryMB: 4096, DiskGB: 50}); problem == "" {
		t.Fatal("a fifth 50 GB sandbox was placed on 120 GB that four 50 GB sandboxes may still fill")
	}
	if problem := n.Shortfall(Size{CPUs: 2, MemoryMB: 4096, DiskGB: 15}); problem != "" {
		t.Fatalf("a 15 GB sandbox fits: %s", problem)
	}
}

func TestASandboxTheWorkerHasNotReportedYetCountsItsWholeDisk(t *testing.T) {
	n := readyNode(65536, 0, 100)
	if got := n.DiskGrowthOf("new", 50); got != 50*1024 {
		t.Fatalf("growth of an unreported sandbox = %d MB", got)
	}
	n.Stats.SandboxDiskMB["full"] = 60 * 1024
	if got := n.DiskGrowthOf("full", 50); got != 0 {
		t.Fatalf("growth of a sandbox past its size = %d MB", got)
	}
}

func TestAnOlderWorkerWithoutDiskUseKeepsTheFlatReserve(t *testing.T) {
	n := readyNode(65536, 0, 6)
	n.Stats.SandboxDiskMB = nil
	if got := n.DiskGrowthOf("a", 50); got != 0 {
		t.Fatalf("growth without a report = %d", got)
	}
	if problem := n.Shortfall(Size{CPUs: 2, MemoryMB: 4096, DiskGB: 1}); problem != "" {
		t.Fatalf("refused: %s", problem)
	}
	n.Stats.DiskFreeGB = 4
	if problem := n.Shortfall(Size{CPUs: 2, MemoryMB: 4096, DiskGB: 1}); problem != "home has 4 GB disk free" {
		t.Fatalf("shortfall = %q", problem)
	}
}

func TestStartingASandboxOnItsOwnWorkerDoesNotCountItsDiskTwice(t *testing.T) {
	n := readyNode(65536, 0, 40)
	n.Stats.SandboxDiskMB["home"] = 1024
	n.DiskGrowthMB = n.DiskGrowthOf("home", 30)
	size := Size{CPUs: 2, MemoryMB: 4096, DiskGB: 30}
	if problem := n.Shortfall(size.AlreadyOnDisk()); problem != "" {
		t.Fatalf("start at home refused: %s", problem)
	}
	if problem := n.Shortfall(Size{CPUs: 2, MemoryMB: 4096, DiskGB: 36}); !strings.Contains(problem, "disk free") {
		t.Fatalf("a 36 GB disk fit in the 35 GB left above the reserve: %q", problem)
	}
}

func TestTheWorkersOwnDiskReserveIsKept(t *testing.T) {
	n := readyNode(65536, 0, 30)
	n.Info.ReservedDiskGB = 20
	if problem := n.Shortfall(Size{CPUs: 1, MemoryMB: 1024, DiskGB: 20}); problem == "" {
		t.Fatal("a 20 GB disk was placed into a 20 GB host reserve")
	}
	if problem := n.Shortfall(Size{CPUs: 1, MemoryMB: 1024, DiskGB: 10}); problem != "" {
		t.Fatalf("refused: %s", problem)
	}
}

func TestDiskUsedOfASandboxIsRoundedUpAndCapped(t *testing.T) {
	n := readyNode(65536, 0, 100)
	n.Stats.SandboxDiskMB["a"] = 3*1024 + 1
	n.Stats.SandboxDiskMB["b"] = 90 * 1024
	if got := n.DiskUsedGB("a", 50); got != 4 {
		t.Fatalf("used a = %d", got)
	}
	if got := n.DiskUsedGB("b", 50); got != 50 {
		t.Fatalf("used b = %d", got)
	}
	if got := n.DiskUsedGB("missing", 50); got != 50 {
		t.Fatalf("used of an unreported sandbox = %d", got)
	}
}

func TestADiskLargerThanTheFreeSpaceSaysHowLargeItIs(t *testing.T) {
	n := readyNode(65536, 0, 39)
	n.Stats.SandboxDiskMB = nil
	if problem := n.Shortfall(Size{CPUs: 1, MemoryMB: 2048, DiskGB: 50}); problem != "home has 34 GB disk free after the 5 GB it keeps for itself, too little for a 50 GB disk" {
		t.Fatalf("shortfall = %q", problem)
	}
}

func TestTheDiskShortfallSaysHowLargeADiskStillFits(t *testing.T) {
	n := readyNode(65536, 0, 53)
	n.DiskGrowthMB = 83636
	if got := n.DiskShortfall(30); got != "home has 53 GB disk free, and its running sandboxes can still grow by 82 GB, which leaves room for a disk of 14 GB at most" {
		t.Fatalf("shortfall = %q", got)
	}
	n.DiskGrowthMB = 100 * 1024
	if got := n.DiskShortfall(30); got != "home has 53 GB disk free, and its running sandboxes can still grow by 100 GB, which leaves no room for another disk" {
		t.Fatalf("shortfall = %q", got)
	}
}

func TestADiskLargerThanTheFreeSpaceNamesTheGrowthWhenThatLeavesLessRoom(t *testing.T) {
	n := readyNode(65536, 0, 53)
	n.DiskGrowthMB = 92 * 1024
	if got := n.DiskShortfall(50); got != "home has 53 GB disk free, and its running sandboxes can still grow by 92 GB, which leaves room for a disk of 4 GB at most" {
		t.Fatalf("shortfall = %q", got)
	}
}
