package api

import (
	"strings"
	"testing"
)

func TestShortfallRefusesMoreVCPUsThanThreads(t *testing.T) {
	n := Node{Name: "home", Info: NodeInfo{CPUs: 4, MemoryMB: 32768}, Stats: NodeStats{DiskFreeGB: 100}}
	if got := n.Shortfall(Size{CPUs: 4, MemoryMB: 4096, DiskGB: 30}); got != "" {
		t.Fatalf("a sandbox that fits was refused: %s", got)
	}
	if got := n.Shortfall(Size{CPUs: 8, MemoryMB: 4096, DiskGB: 30}); !strings.Contains(got, "4 threads") {
		t.Fatalf("8 vCPUs on 4 threads: %q", got)
	}
}
