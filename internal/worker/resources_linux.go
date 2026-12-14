package worker

import (
	"fmt"
	"runtime"

	"github.com/Askrike/ent/internal/api"
)

const maxSandboxDiskGB = 16384

type hostLimits struct {
	CPUs     int
	MemoryMB int
	DiskGB   int
}

func currentHostLimits(root string) hostLimits {
	totalKB, _ := memInfo()
	diskTotal, _ := diskGB(root)
	limits := hostLimits{CPUs: runtime.NumCPU(), MemoryMB: totalKB / 1024, DiskGB: maxSandboxDiskGB}
	if diskTotal > 0 {
		limits.DiskGB = min(limits.DiskGB, diskTotal)
	}
	return limits
}

func checkSandboxResources(spec api.SandboxSpec, limits hostLimits) error {
	for _, r := range []struct {
		want, limit int
		unit        string
	}{
		{spec.CPUs, limits.CPUs, "vCPUs"},
		{spec.MemoryMB, limits.MemoryMB, "MB of memory"},
		{spec.DiskGB, limits.DiskGB, "GB of disk"},
	} {
		if r.want < 0 {
			return fmt.Errorf("refusing a sandbox with %d %s", r.want, r.unit)
		}
		if r.limit > 0 && r.want > r.limit {
			return fmt.Errorf("refusing a sandbox with %d %s: this server has %d", r.want, r.unit, r.limit)
		}
	}
	return nil
}
