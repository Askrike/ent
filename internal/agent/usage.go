package agent

import (
	"bufio"
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/anforsm/bat.dev/internal/agentproto"
)

const (
	usageInterval = 10 * time.Second
	usageWindow   = 24 * time.Hour
)

var UsageFile = "/run/bat/usage"

type cpuTimes struct {
	busy, total uint64
}

type usageRecorder struct {
	mu      sync.Mutex
	path    string
	samples []agentproto.UsageSample
	written int
}

func newUsageRecorder(path string, now time.Time) *usageRecorder {
	r := &usageRecorder{path: path}
	r.samples = keepWindow(readUsageFile(path), now)
	r.written = len(r.samples)
	return r
}

func (r *usageRecorder) record(s agentproto.UsageSample) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if n := len(r.samples); n > 0 && s.Time-r.samples[n-1].Time < int64(usageInterval/time.Second)/2 {
		return
	}
	r.samples = keepWindow(append(r.samples, s), time.Unix(s.Time, 0))
	if r.written > 2*len(r.samples)+60 {
		r.rewrite()
		return
	}
	r.appendLine(s)
}

func (r *usageRecorder) since(from int64) []agentproto.UsageSample {
	r.mu.Lock()
	defer r.mu.Unlock()
	start := len(r.samples)
	for start > 0 && r.samples[start-1].Time > from {
		start--
	}
	return append([]agentproto.UsageSample{}, r.samples[start:]...)
}

func (r *usageRecorder) latestCPU() *float64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.samples) == 0 {
		return nil
	}
	cpu := r.samples[len(r.samples)-1].CPU
	return &cpu
}

func (r *usageRecorder) appendLine(s agentproto.UsageSample) {
	if err := os.MkdirAll(filepath.Dir(r.path), 0o755); err != nil {
		return
	}
	f, err := os.OpenFile(r.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	if _, err := f.WriteString(formatUsageLine(s)); err == nil {
		r.written++
	}
}

func (r *usageRecorder) rewrite() {
	var b strings.Builder
	for _, s := range r.samples {
		b.WriteString(formatUsageLine(s))
	}
	tmp := r.path + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o644); err != nil {
		return
	}
	if os.Rename(tmp, r.path) == nil {
		r.written = len(r.samples)
	}
}

func formatUsageLine(s agentproto.UsageSample) string {
	return fmt.Sprintf("%d %.1f %d\n", s.Time, s.CPU, s.MemUsedMB)
}

func readUsageFile(path string) []agentproto.UsageSample {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []agentproto.UsageSample
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) != 3 {
			continue
		}
		t, err1 := strconv.ParseInt(fields[0], 10, 64)
		cpu, err2 := strconv.ParseFloat(fields[1], 64)
		mem, err3 := strconv.Atoi(fields[2])
		if err1 != nil || err2 != nil || err3 != nil {
			continue
		}
		if n := len(out); n > 0 && t <= out[n-1].Time {
			continue
		}
		out = append(out, agentproto.UsageSample{Time: t, CPU: cpu, MemUsedMB: mem})
	}
	return out
}

func keepWindow(samples []agentproto.UsageSample, now time.Time) []agentproto.UsageSample {
	cutoff := now.Add(-usageWindow).Unix()
	start := 0
	for start < len(samples) && samples[start].Time < cutoff {
		start++
	}
	return samples[start:]
}

func (a *Agent) RecordUsageLoop() {
	a.recordUsage(a.background, time.NewTicker(usageInterval).C, readCPUTimes)
}

func (a *Agent) recordUsage(ctx context.Context, ticks <-chan time.Time, read func() (cpuTimes, bool)) {
	prev, ok := read()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticks:
			cur, curOK := read()
			if ok && curOK {
				total, avail := meminfo()
				a.usage.record(agentproto.UsageSample{Time: now.Unix(), CPU: cpuPercent(prev, cur), MemUsedMB: (total - avail) / 1024})
			}
			prev, ok = cur, curOK
		}
	}
}

func cpuPercent(prev, cur cpuTimes) float64 {
	if cur.total <= prev.total || cur.busy < prev.busy {
		return 0
	}
	pct := float64(cur.busy-prev.busy) / float64(cur.total-prev.total) * 100
	return math.Round(math.Min(100, pct)*10) / 10
}

func readCPUTimes() (cpuTimes, bool) {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return cpuTimes{}, false
	}
	return parseCPUTimes(string(b))
}

func parseCPUTimes(stat string) (cpuTimes, bool) {
	line, _, _ := strings.Cut(stat, "\n")
	fields := strings.Fields(line)
	if len(fields) < 5 || fields[0] != "cpu" {
		return cpuTimes{}, false
	}
	var t cpuTimes
	for i, f := range fields[1:] {
		if i >= 7 {
			break
		}
		v, err := strconv.ParseUint(f, 10, 64)
		if err != nil {
			return cpuTimes{}, false
		}
		t.total += v
		if i != 3 && i != 4 {
			t.busy += v
		}
	}
	return t, true
}
