package worker

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/Askrike/ent/internal/api"
)

const (
	reservedMemoryEnv = "ENT_RESERVED_MEMORY_MB"
	reservedDiskEnv   = "ENT_RESERVED_DISK_GB"
)

type hostReserve struct {
	MemoryMB int
	DiskGB   int
}

func reserveFromEnv(totalMemoryMB, totalDiskGB int) (hostReserve, error) {
	memory, err := parseReservedMemoryMB(os.Getenv(reservedMemoryEnv), totalMemoryMB)
	if err != nil {
		return hostReserve{}, err
	}
	disk, err := parseReservedDiskGB(os.Getenv(reservedDiskEnv), totalDiskGB)
	if err != nil {
		return hostReserve{}, err
	}
	return hostReserve{MemoryMB: memory, DiskGB: disk}, nil
}

func reserveOrDefault(totalMemoryMB, totalDiskGB int) hostReserve {
	if r, err := reserveFromEnv(totalMemoryMB, totalDiskGB); err == nil {
		return r
	}
	return hostReserve{MemoryMB: api.DefaultReservedMemoryMB(totalMemoryMB), DiskGB: api.NodeReservedDiskGB}
}

func parseReservedMemoryMB(value string, totalMB int) (int, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return api.DefaultReservedMemoryMB(totalMB), nil
	}
	mb, err := strconv.Atoi(value)
	if err != nil || mb <= 0 {
		return 0, fmt.Errorf("%s: %q is not a whole number of megabytes above 0", reservedMemoryEnv, value)
	}
	if totalMB > 0 && mb >= totalMB {
		return 0, fmt.Errorf("%s: %d MB is all of this server's %d MB of memory; keep less for the host", reservedMemoryEnv, mb, totalMB)
	}
	return mb, nil
}

func parseReservedDiskGB(value string, totalGB int) (int, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return api.NodeReservedDiskGB, nil
	}
	gb, err := strconv.Atoi(value)
	if err != nil || gb <= 0 {
		return 0, fmt.Errorf("%s: %q is not a whole number of gigabytes above 0", reservedDiskEnv, value)
	}
	if totalGB > 0 && gb >= totalGB {
		return 0, fmt.Errorf("%s: %d GB is all of this disk's %d GB; keep less for the host", reservedDiskEnv, gb, totalGB)
	}
	return gb, nil
}
