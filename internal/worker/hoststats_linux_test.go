package worker

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHostCountersAreReadFromSysfsAndCgroups(t *testing.T) {
	dir := t.TempDir()
	stat := filepath.Join(dir, "cpu.stat")
	os.WriteFile(stat, []byte("usage_usec 123456\nuser_usec 100000\nsystem_usec 23456\n"), 0o644)
	if got := cgroupCPUMicros(stat); got != 123456 {
		t.Fatalf("cpu %d", got)
	}
	if got := cgroupCPUMicros(filepath.Join(dir, "missing")); got != 0 {
		t.Fatalf("missing cgroup %d", got)
	}
	counter := filepath.Join(dir, "rx_bytes")
	os.WriteFile(counter, []byte("987654321\n"), 0o644)
	if n, ok := readCounter(counter); !ok || n != 987654321 {
		t.Fatalf("counter %d %v", n, ok)
	}
	os.WriteFile(counter, []byte("garbage"), 0o644)
	if _, ok := readCounter(counter); ok {
		t.Fatal("garbage parsed")
	}
}
