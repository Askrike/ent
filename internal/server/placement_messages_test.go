package server

import (
	"testing"

	"github.com/anforsm/bat.dev/internal/api"
)

func TestSizeProblemNamesTheLimitThatWasMissed(t *testing.T) {
	for _, c := range []struct {
		size api.Size
		want string
	}{
		{api.Size{CPUs: 2, MemoryMB: 4096, DiskGB: 30}, ""},
		{api.Size{CPUs: 65, MemoryMB: 4096, DiskGB: 30}, "a sandbox has from 1 to 64 vCPUs, not 65"},
		{api.Size{CPUs: 0, MemoryMB: 4096, DiskGB: 30}, "a sandbox has from 1 to 64 vCPUs, not 0"},
		{api.Size{CPUs: 1, MemoryMB: 512, DiskGB: 30}, "a sandbox needs at least 1024 MB of memory, not 512"},
		{api.Size{CPUs: 1, MemoryMB: 1024, DiskGB: 10}, "a sandbox needs at least 20 GB of disk, not 10"},
	} {
		if got := sizeProblem(c.size); got != c.want {
			t.Errorf("%+v: got %q, want %q", c.size, got, c.want)
		}
	}
}

func TestAWorkerMissingRightAfterARestartIsReconnectingNotOffline(t *testing.T) {
	s := newTestServer(t)
	if got := s.offline("the worker w1"); got != "the worker w1 is reconnecting after a båt update; try again in a few seconds" {
		t.Fatalf("right after a restart: %q", got)
	}
	s.started = s.started.Add(-2 * reconnectGrace)
	if got := s.offline("the worker w1"); got != "the worker w1 is offline" {
		t.Fatalf("long after a restart: %q", got)
	}
}
