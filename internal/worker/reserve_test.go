package worker

import (
	"strings"
	"testing"
)

func TestReservedMemoryDefaultsToFifteenPercentAndAtLeastTwoGigabytes(t *testing.T) {
	for total, want := range map[int]int{4096: 2048, 31744: 4761, 131072: 19660} {
		got, err := parseReservedMemoryMB("", total)
		if err != nil || got != want {
			t.Errorf("default for %d MB = %d, %v; want %d", total, got, err, want)
		}
	}
}

func TestReservedMemoryFromTheEnvironment(t *testing.T) {
	got, err := parseReservedMemoryMB(" 6144 ", 32768)
	if err != nil || got != 6144 {
		t.Fatalf("6144 = %d, %v", got, err)
	}
	got, err = parseReservedMemoryMB("512", 32768)
	if err != nil || got != 512 {
		t.Fatalf("a small reservation the owner asked for = %d, %v", got, err)
	}
	for _, bad := range []string{"0", "-1", "4G", "lots", "1.5", "32768", "40000"} {
		if _, err := parseReservedMemoryMB(bad, 32768); err == nil || !strings.Contains(err.Error(), reservedMemoryEnv) {
			t.Errorf("%q accepted or error does not name the variable: %v", bad, err)
		}
	}
}

func TestReservedDiskFromTheEnvironment(t *testing.T) {
	got, err := parseReservedDiskGB("", 500)
	if err != nil || got != 5 {
		t.Fatalf("default = %d, %v", got, err)
	}
	got, err = parseReservedDiskGB("50", 500)
	if err != nil || got != 50 {
		t.Fatalf("50 = %d, %v", got, err)
	}
	for _, bad := range []string{"0", "-5", "50GB", "500", "x"} {
		if _, err := parseReservedDiskGB(bad, 500); err == nil || !strings.Contains(err.Error(), reservedDiskEnv) {
			t.Errorf("%q accepted or error does not name the variable: %v", bad, err)
		}
	}
}

func TestAWorkerRefusesToStartWithABadReservation(t *testing.T) {
	t.Setenv(reservedMemoryEnv, "half")
	if _, err := reserveFromEnv(32768, 500); err == nil {
		t.Fatal("a bad ENT_RESERVED_MEMORY_MB was accepted")
	}
	t.Setenv(reservedMemoryEnv, "8192")
	t.Setenv(reservedDiskEnv, "40")
	r, err := reserveFromEnv(32768, 500)
	if err != nil || r != (hostReserve{MemoryMB: 8192, DiskGB: 40}) {
		t.Fatalf("reserve = %+v, %v", r, err)
	}
}

func TestReportsTheDefaultWhenTheEnvironmentIsBad(t *testing.T) {
	t.Setenv(reservedMemoryEnv, "half")
	if r := reserveOrDefault(32768, 500); r != (hostReserve{MemoryMB: 4915, DiskGB: 5}) {
		t.Fatalf("reserve = %+v", r)
	}
}
