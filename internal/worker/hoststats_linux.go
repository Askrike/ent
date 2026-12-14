package worker

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Askrike/ent/internal/api"
)

const cgroupRoot = "/sys/fs/cgroup"

func (m *Manager) HostStats() map[string]api.SandboxHostStats {
	m.mu.Lock()
	vms := make([]*VM, 0, len(m.vms))
	for _, v := range m.vms {
		vms = append(vms, v)
	}
	m.mu.Unlock()
	out := make(map[string]api.SandboxHostStats, len(vms))
	for _, v := range vms {
		if !v.mu.TryLock() {
			continue
		}
		id, tap, running := v.ID, v.Tap, v.State == api.SandboxRunning
		v.mu.Unlock()
		if !running || tap == "" {
			continue
		}
		received, okRx := readCounter(filepath.Join("/sys/class/net", tap, "statistics", "tx_bytes"))
		sent, okTx := readCounter(filepath.Join("/sys/class/net", tap, "statistics", "rx_bytes"))
		if !okRx || !okTx {
			continue
		}
		out[id] = api.SandboxHostStats{SentBytes: sent, ReceivedBytes: received, CPUMicros: cgroupCPUMicros(filepath.Join(cgroupRoot, vmSlice, vmUnit(id), "cpu.stat"))}
	}
	return out
}

func readCounter(path string) (uint64, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	n, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
	return n, err == nil
}

func cgroupCPUMicros(path string) uint64 {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		key, value, ok := strings.Cut(scanner.Text(), " ")
		if ok && key == "usage_usec" {
			n, _ := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
			return n
		}
	}
	return 0
}
