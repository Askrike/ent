package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/anforsm/bat.dev/internal/agentproto"
)

func TestParseCPUTimes(t *testing.T) {
	got, ok := parseCPUTimes("cpu  100 5 50 800 20 3 2 7 0 0\ncpu0 1 2 3 4\n")
	if !ok || got.busy != 160 || got.total != 980 {
		t.Fatalf("got %+v ok=%v", got, ok)
	}
	if _, ok := parseCPUTimes("intr 1 2 3"); ok {
		t.Fatal("accepted a stat file without a cpu line")
	}
}

func TestCPUPercent(t *testing.T) {
	if got := cpuPercent(cpuTimes{busy: 100, total: 1000}, cpuTimes{busy: 150, total: 1200}); got != 25 {
		t.Fatalf("got %v", got)
	}
	if got := cpuPercent(cpuTimes{busy: 100, total: 1000}, cpuTimes{busy: 100, total: 1000}); got != 0 {
		t.Fatalf("no elapsed time gave %v", got)
	}
}

func TestUsageRecorderSurvivesRestartAndKeepsWindow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run", "usage")
	start := time.Unix(1_800_000_000, 0)
	r := newUsageRecorder(path, start)
	for i := range 5 {
		r.record(agentproto.UsageSample{Time: start.Add(time.Duration(i) * usageInterval).Unix(), CPU: float64(i * 10), MemUsedMB: 100 + i})
	}
	r.record(agentproto.UsageSample{Time: start.Add(4*usageInterval + time.Second).Unix(), CPU: 99})
	reopened := newUsageRecorder(path, start.Add(time.Minute))
	all := reopened.since(0)
	if len(all) != 5 || all[4].CPU != 40 || all[4].MemUsedMB != 104 {
		t.Fatalf("reloaded %+v", all)
	}
	if got := reopened.since(all[2].Time); len(got) != 2 || got[0].Time != all[3].Time {
		t.Fatalf("since gave %+v", got)
	}
	if cpu := reopened.latestCPU(); cpu == nil || *cpu != 40 {
		t.Fatalf("latest cpu %v", cpu)
	}
	if got := newUsageRecorder(path, start.Add(usageWindow+4*usageInterval)).since(0); len(got) != 1 {
		t.Fatalf("window kept %d samples", len(got))
	}
}

func TestUsageRecorderCompactsItsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage")
	start := time.Unix(1_800_000_000, 0)
	r := newUsageRecorder(path, start)
	perWindow := int(usageWindow / usageInterval)
	for i := range 3 * perWindow {
		r.record(agentproto.UsageSample{Time: start.Add(time.Duration(i) * usageInterval).Unix()})
	}
	lines := len(readUsageFile(path))
	if lines > 2*perWindow+61 {
		t.Fatalf("file holds %d samples for a window of %d", lines, perWindow)
	}
	if info, err := os.Stat(path); err != nil || info.Size() == 0 {
		t.Fatalf("usage file missing: %v", err)
	}
}

func TestRecordUsageLoopSamplesOnEachTick(t *testing.T) {
	previous := UsageFile
	UsageFile = filepath.Join(t.TempDir(), "usage")
	t.Cleanup(func() { UsageFile = previous })
	a := New()
	ticks := make(chan time.Time)
	reads := []cpuTimes{{busy: 0, total: 0}, {busy: 50, total: 100}, {busy: 50, total: 200}}
	read := func() (cpuTimes, bool) {
		next := reads[0]
		reads = reads[1:]
		return next, true
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		a.recordUsage(ctx, ticks, read)
		close(done)
	}()
	start := time.Unix(1_800_000_000, 0)
	ticks <- start
	ticks <- start.Add(usageInterval)
	cancel()
	<-done
	got := a.usage.since(0)
	if len(got) != 2 || got[0].CPU != 50 || got[1].CPU != 0 {
		t.Fatalf("samples %+v", got)
	}
}
