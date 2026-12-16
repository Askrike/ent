package worker

import (
	"bufio"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/version"
)

func kvmAvailable() bool {
	f, err := os.OpenFile("/dev/kvm", os.O_RDWR, 0)
	if err != nil {
		return false
	}
	f.Close()
	return true
}

func osName() string {
	f, err := os.Open("/etc/os-release")
	if err != nil {
		return "Linux"
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if v, ok := strings.CutPrefix(sc.Text(), "PRETTY_NAME="); ok {
			return strings.Trim(v, `"`)
		}
	}
	return "Linux"
}

func cpuModel() string {
	f, err := os.Open("/proc/cpuinfo")
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "model name") || strings.HasPrefix(line, "Model") {
			if _, v, ok := strings.Cut(line, ":"); ok {
				return strings.TrimSpace(v)
			}
		}
	}
	return ""
}

func memInfo() (totalKB, availKB int) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		v, _ := strconv.Atoi(fields[1])
		switch fields[0] {
		case "MemTotal:":
			totalKB = v
		case "MemAvailable:":
			availKB = v
		}
	}
	return
}

func diskGB(path string) (total, free int) {
	var fs syscall.Statfs_t
	if syscall.Statfs(path, &fs) != nil {
		return 0, 0
	}
	bs := uint64(fs.Bsize)
	return int(fs.Blocks * bs >> 30), int(fs.Bavail * bs >> 30)
}

func kernel() string {
	var u syscall.Utsname
	if syscall.Uname(&u) != nil {
		return ""
	}
	var b strings.Builder
	for _, c := range u.Release {
		if c == 0 {
			break
		}
		b.WriteByte(byte(c))
	}
	return b.String()
}

func hypervisorVersion(p Paths) string {
	out, err := exec.Command(p.Hypervisor(), "--version").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func nodeInfo(p Paths) api.NodeInfo {
	host, _ := os.Hostname()
	total, _ := memInfo()
	disk, _ := diskGB(p.Root)
	reserve := reserveOrDefault(total/1024, disk)
	return api.NodeInfo{
		Hostname:         host,
		OS:               osName(),
		Kernel:           kernel(),
		Arch:             runtime.GOARCH,
		CPUModel:         cpuModel(),
		CPUs:             runtime.NumCPU(),
		MemoryMB:         total / 1024,
		DiskGB:           disk,
		KVM:              kvmAvailable(),
		Hypervisor:       hypervisorVersion(p),
		Version:          version.Version,
		Commit:           version.Commit(),
		Features:         []string{api.FeatureFork, api.FeatureTemplate, api.FeatureMove, api.FeatureLayers},
		ReservedMemoryMB: reserve.MemoryMB,
		ReservedDiskGB:   reserve.DiskGB,
	}
}

func hostReserveFor(p Paths) (hostReserve, error) {
	total, _ := memInfo()
	disk, _ := diskGB(p.Root)
	return reserveFromEnv(total/1024, disk)
}

type cpuSampler struct {
	mu         sync.Mutex
	idle, tot  uint64
	hasSampled bool
}

func (c *cpuSampler) percent() float64 {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0
	}
	line, _, _ := strings.Cut(string(b), "\n")
	fields := strings.Fields(line)
	if len(fields) < 5 {
		return 0
	}
	var idle, total uint64
	for i, f := range fields[1:] {
		v, _ := strconv.ParseUint(f, 10, 64)
		total += v
		if i == 3 || i == 4 {
			idle += v
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	defer func() { c.idle, c.tot, c.hasSampled = idle, total, true }()
	if !c.hasSampled || total <= c.tot {
		return 0
	}
	dt := float64(total - c.tot)
	di := float64(idle - c.idle)
	return (1 - di/dt) * 100
}

func (w *Worker) stats() api.NodeStats {
	total, avail := memInfo()
	_, free := diskGB(w.paths.Root)
	var load float64
	if b, err := os.ReadFile("/proc/loadavg"); err == nil {
		if f := strings.Fields(string(b)); len(f) > 0 {
			load, _ = strconv.ParseFloat(f[0], 64)
		}
	}
	return api.NodeStats{
		CPUPercent:    w.cpu.percent(),
		Load1:         load,
		MemUsedMB:     (total - avail) / 1024,
		DiskFreeGB:    free,
		SandboxDiskMB: w.vms.DiskUseMB(),
		SandboxHost:   w.vms.HostStats(),
	}
}
