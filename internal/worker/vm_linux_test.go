package worker

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/anforsm/bat.dev/internal/api"
)

func TestConcurrentCreatesGetDistinctAddresses(t *testing.T) {
	n, err := ParseNetwork("10.99.0.0/24")
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(Paths{}, n, nil)
	const count = 40
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := m.reserve(api.SandboxSpec{ID: fmt.Sprintf("sb%d", i)}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	seen := map[string]string{}
	for id, v := range m.vms {
		if other, dup := seen[v.IP]; dup {
			t.Fatalf("%s and %s were both given %s, so each could read the other's metadata", id, other, v.IP)
		}
		seen[v.IP] = id
	}
	if len(seen) != count {
		t.Fatalf("got %d sandboxes, want %d", len(seen), count)
	}
}

func newTestManager(t *testing.T) (*Manager, func() []api.WorkerSandbox) {
	t.Helper()
	n, err := ParseNetwork("10.99.0.0/24")
	if err != nil {
		t.Fatal(err)
	}
	p := Paths{Root: t.TempDir()}
	if err := os.MkdirAll(p.Images(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.BaseImage(), []byte("base"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p.VMs(), 0o700); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var seen []api.WorkerSandbox
	m := NewManager(p, n, func(ws api.WorkerSandbox) {
		mu.Lock()
		seen = append(seen, ws)
		mu.Unlock()
	})
	return m, func() []api.WorkerSandbox {
		mu.Lock()
		defer mu.Unlock()
		return append([]api.WorkerSandbox(nil), seen...)
	}
}

func addStoppedVM(t *testing.T, m *Manager, id string, disk []byte) {
	t.Helper()
	v, err := m.reserve(api.SandboxSpec{ID: id, Name: id, CPUs: 2, MemoryMB: 4096, DiskGB: 30})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(m.dir(id), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.dir(id), "disk.raw"), disk, 0o600); err != nil {
		t.Fatal(err)
	}
	v.Disk, v.State, v.Desired = "disk.raw", api.SandboxStopped, "stopped"
	m.save(v)
}

func TestNoBootCopyStaysStoppedWithTheSourceDisk(t *testing.T) {
	m, seen := newTestManager(t)
	addStoppedVM(t, m, "sbsource", []byte("the template disk"))
	ws, err := m.Create(context.Background(), api.SandboxSpec{ID: "sbcopy", Name: "tpx.v1", CPUs: 2, MemoryMB: 4096, DiskGB: 20, From: "sbsource", NoBoot: true})
	if err != nil {
		t.Fatal(err)
	}
	if ws.State != api.SandboxStopped {
		t.Fatalf("copy is %s, want stopped", ws.State)
	}
	got, err := os.ReadFile(filepath.Join(m.dir("sbcopy"), "disk.raw"))
	if err != nil || string(got) != "the template disk" {
		t.Fatalf("copied disk %q, %v", got, err)
	}
	v, _ := m.get("sbcopy")
	if v.PID != 0 || v.Desired != "stopped" || v.ForkOf != "sbsource" || v.DiskGB != 30 {
		t.Fatalf("copy %+v", v)
	}
	for _, name := range []string{"seed.iso", "agent.iso", "api.sock"} {
		if _, err := os.Stat(filepath.Join(m.dir("sbcopy"), name)); !os.IsNotExist(err) {
			t.Fatalf("a no-boot copy prepared %s", name)
		}
	}
	for _, s := range seen() {
		if s.ID == "sbcopy" && (s.State == api.SandboxStarting || s.State == api.SandboxRunning) {
			t.Fatalf("the copy reported %s", s.State)
		}
	}
	if err := os.WriteFile(filepath.Join(m.dir("sbsource"), "disk.raw"), []byte("changed later"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(m.dir("sbcopy"), "disk.raw")); string(got) != "the template disk" {
		t.Fatalf("the copy followed its source: %q", got)
	}
	ws, err = m.Create(context.Background(), api.SandboxSpec{ID: "sbagain", Name: "tpx.v2", From: "sbcopy", NoBoot: true})
	if err != nil || ws.State != api.SandboxStopped {
		t.Fatalf("copy of a copy: %+v %v", ws, err)
	}
}

func TestNoBootCopyOfAMissingSourceFails(t *testing.T) {
	m, _ := newTestManager(t)
	ws, err := m.Create(context.Background(), api.SandboxSpec{ID: "sbcopy", Name: "tpx.v1", From: "sbgone", NoBoot: true})
	if err == nil || ws.State != api.SandboxError {
		t.Fatalf("got %+v %v", ws, err)
	}
}

func TestInterruptedNoBootCopyIsAnError(t *testing.T) {
	m, _ := newTestManager(t)
	v, err := m.reserve(api.SandboxSpec{ID: "sbcopy", Name: "tpx.v1", NoBoot: true})
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(m.dir(v.ID), 0o700)
	m.Adopt(context.Background())
	if v.State != api.SandboxError {
		t.Fatalf("interrupted copy is %s", v.State)
	}
}
