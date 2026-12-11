package worker

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anforsm/bat.dev/internal/agentproto"
	"github.com/anforsm/bat.dev/internal/api"
)

func testManager(t *testing.T) *Manager {
	t.Helper()
	n, err := ParseNetwork("10.99.0.0/24")
	if err != nil {
		t.Fatal(err)
	}
	return NewManager(Paths{Root: t.TempDir()}, n, nil)
}

func qemuImg(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("qemu-img", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("qemu-img %v: %v: %s", args, err, out)
	}
	return string(out)
}

func TestAnOverlayDiskArrivesWholeOnAnotherWorker(t *testing.T) {
	if _, err := exec.LookPath("qemu-img"); err != nil {
		t.Skip("qemu-img is not installed")
	}
	src, dst := testManager(t), testManager(t)
	base := filepath.Join(t.TempDir(), "base.raw")
	if err := os.WriteFile(base, []byte(strings.Repeat("base image bytes ", 4096)), 0o600); err != nil {
		t.Fatal(err)
	}
	v, err := src.reserve(api.SandboxSpec{ID: "sbmove", Name: "mover", CPUs: 2, MemoryMB: 2048, DiskGB: 1, NoBoot: true})
	if err != nil {
		t.Fatal(err)
	}
	dir := src.dir(v.ID)
	os.MkdirAll(dir, 0o700)
	qemuImg(t, "create", "-q", "-f", "qcow2", "-F", "raw", "-b", base, filepath.Join(dir, "disk.qcow2"), "1G")
	os.WriteFile(filepath.Join(dir, "vmlinuz"), []byte("kernel"), 0o600)
	v.Disk, v.Base, v.Boot, v.ForkOf = "disk.qcow2", base, BootKernel, "sbparent"

	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(src.Export("sbmove", pw)) }()
	exported := bufio.NewReader(pr)
	var head api.WorkerMessage
	if err := agentproto.ReadJSONLine(exported, &head); err != nil || head.Error != "" {
		t.Fatalf("export refused: %v %s", err, head.Error)
	}
	ws, err := dst.importDisk(api.SandboxSpec{ID: "sbmove", Name: "mover", CPUs: 2, MemoryMB: 2048, DiskGB: 1}, exported)
	if err != nil {
		t.Fatal(err)
	}
	if ws.State != api.SandboxStopped {
		t.Fatalf("the moved sandbox is %s, want stopped", ws.State)
	}
	moved, _ := dst.get("sbmove")
	if moved.Base != "" || moved.Boot != BootKernel || moved.ForkOf != "sbparent" {
		t.Fatalf("the moved sandbox lost its settings: %+v", moved)
	}
	info := qemuImg(t, "info", filepath.Join(dst.dir("sbmove"), "disk.qcow2"))
	if strings.Contains(info, "backing file") {
		t.Fatalf("the moved disk still points at the old worker's base image:\n%s", info)
	}
	if got := qemuImg(t, "compare", base, filepath.Join(dst.dir("sbmove"), "disk.qcow2")); !strings.Contains(got, "identical") {
		t.Fatalf("the moved disk differs from the original: %s", got)
	}
	if kernel, _ := os.ReadFile(filepath.Join(dst.dir("sbmove"), "vmlinuz")); string(kernel) != "kernel" {
		t.Fatal("the kernel did not arrive")
	}
	if _, err := os.Stat(filepath.Join(dir, exportFile)); !os.IsNotExist(err) {
		t.Fatal("the flattened export was left behind on the old worker")
	}
}

func TestAnImportThatEndsEarlyLeavesNothingBehind(t *testing.T) {
	dst := testManager(t)
	_, err := dst.importDisk(api.SandboxSpec{ID: "sbcut", Name: "cut"}, strings.NewReader(""))
	if err == nil {
		t.Fatal("an empty transfer was accepted")
	}
	if _, gerr := dst.get("sbcut"); gerr == nil {
		t.Fatal("the failed import is still registered")
	}
	if _, serr := os.Stat(dst.dir("sbcut")); !os.IsNotExist(serr) {
		t.Fatal("the failed import left its directory")
	}
}
