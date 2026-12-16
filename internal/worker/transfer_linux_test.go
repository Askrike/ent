package worker

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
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

func moveLayers(t *testing.T, src, dst *Manager, id string) *VM {
	t.Helper()
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(src.ExportLayers(id, pw)) }()
	exported := bufio.NewReader(pr)
	var head api.WorkerMessage
	if err := agentproto.ReadJSONLine(exported, &head); err != nil || head.Error != "" {
		t.Fatalf("export refused: %v %s", err, head.Error)
	}
	if _, err := dst.importDisk(api.SandboxSpec{ID: id, Name: id, CPUs: 2, MemoryMB: 2048, DiskGB: 1}, exported); err != nil {
		t.Fatal(err)
	}
	moved, err := dst.get(id)
	if err != nil {
		t.Fatal(err)
	}
	return moved
}

func overlaySandbox(t *testing.T, m *Manager, id, base string) string {
	t.Helper()
	v, err := m.reserve(api.SandboxSpec{ID: id, Name: id, CPUs: 2, MemoryMB: 2048, DiskGB: 1, NoBoot: true})
	if err != nil {
		t.Fatal(err)
	}
	dir := m.dir(v.ID)
	os.MkdirAll(dir, 0o700)
	disk := filepath.Join(dir, "disk.qcow2")
	qemuImg(t, "create", "-q", "-f", "qcow2", "-F", "raw", "-b", base, disk, "1G")
	if out, err := exec.Command("qemu-io", "-f", "qcow2", "-c", "write -P 0x5a 1M 64k", disk).CombinedOutput(); err != nil {
		t.Fatalf("qemu-io: %v: %s", err, out)
	}
	v.Disk, v.Base = "disk.qcow2", base
	return disk
}

func sparseBase(t *testing.T, path string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	f.Truncate(256 << 20)
	f.WriteAt([]byte(strings.Repeat("base image bytes ", 4096)), 0)
	f.WriteAt([]byte("tail of the base"), 200<<20)
}

func allocatedBytes(t *testing.T, path string) int64 {
	t.Helper()
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		t.Fatal(err)
	}
	return st.Blocks * 512
}

func TestALayeredMoveKeepsTheDiskSparseAndSharesTheBase(t *testing.T) {
	needQemuTools(t)
	src, dst := testManager(t), testManager(t)
	os.MkdirAll(src.paths.Images(), 0o700)
	os.MkdirAll(dst.paths.Images(), 0o700)
	base := filepath.Join(src.paths.Images(), "base-100.raw")
	sparseBase(t, base)
	first := overlaySandbox(t, src, "sbone", base)
	second := overlaySandbox(t, src, "sbtwo", base)

	one := moveLayers(t, src, dst, "sbone")
	two := moveLayers(t, src, dst, "sbtwo")

	if one.Base == "" || one.Base != two.Base || filepath.Dir(one.Base) != dst.paths.Images() {
		t.Fatalf("the moved sandboxes do not share one local base: %q and %q", one.Base, two.Base)
	}
	if bases, _ := filepath.Glob(filepath.Join(dst.paths.Images(), "base-*.raw")); len(bases) != 1 {
		t.Fatalf("the base was stored %d times, want once", len(bases))
	}
	if allocatedBytes(t, one.Base) > 8<<20 {
		t.Fatalf("the base arrived as %d bytes on disk; its holes were filled in", allocatedBytes(t, one.Base))
	}
	if !dst.BasesInUse()[one.Base] {
		t.Fatal("the shared base is not counted as in use, so it could be collected")
	}
	for orig, moved := range map[string]*VM{first: one, second: two} {
		got := filepath.Join(dst.dir(moved.ID), moved.Disk)
		if out := qemuImg(t, "compare", orig, got); !strings.Contains(out, "identical") {
			t.Fatalf("the moved disk differs from the original: %s", out)
		}
		if info := qemuImg(t, "info", got); !strings.Contains(info, one.Base) {
			t.Fatalf("the moved disk does not sit on the local base:\n%s", info)
		}
	}
	if _, err := os.Stat(filepath.Join(src.dir("sbone"), exportFile)); !os.IsNotExist(err) {
		t.Fatal("a layered move wrote a flattened copy on the old worker")
	}
}

func TestALayeredMoveReusesAnEqualBaseTheWorkerBuiltItself(t *testing.T) {
	needQemuTools(t)
	src, dst := testManager(t), testManager(t)
	os.MkdirAll(src.paths.Images(), 0o700)
	os.MkdirAll(dst.paths.Images(), 0o700)
	base := filepath.Join(src.paths.Images(), "base-100.raw")
	sparseBase(t, base)
	own := filepath.Join(dst.paths.Images(), "base-200.raw")
	if out, err := exec.Command("cp", base, own).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	overlaySandbox(t, src, "sbsame", base)
	if moved := moveLayers(t, src, dst, "sbsame"); moved.Base != own {
		t.Fatalf("the move kept its own base %q instead of the equal %q", moved.Base, own)
	}
}

func TestAnOverlayWithoutItsBaseIsRefused(t *testing.T) {
	needQemuTools(t)
	src, dst := testManager(t), testManager(t)
	base := filepath.Join(t.TempDir(), "base.raw")
	sparseBase(t, base)
	overlaySandbox(t, src, "sbbare", base)
	v, _ := src.get("sbbare")
	v.Base = ""
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(src.ExportLayers("sbbare", pw)) }()
	exported := bufio.NewReader(pr)
	var head api.WorkerMessage
	agentproto.ReadJSONLine(exported, &head)
	if _, err := dst.importDisk(api.SandboxSpec{ID: "sbbare", Name: "sbbare"}, exported); err == nil {
		t.Fatal("an overlay that names a backing file but arrived without a base was accepted")
	}
}

func needQemuTools(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"qemu-img", "qemu-io"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not installed")
		}
	}
}

func layeredExport(t *testing.T, src *Manager, id string) *bufio.Reader {
	t.Helper()
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(src.ExportLayers(id, pw)) }()
	exported := bufio.NewReader(pr)
	var head api.WorkerMessage
	if err := agentproto.ReadJSONLine(exported, &head); err != nil || head.Error != "" {
		t.Fatalf("export refused: %v %s", err, head.Error)
	}
	return exported
}

func TestARestoredSandboxForgetsWhereItCameFrom(t *testing.T) {
	needQemuTools(t)
	src, dst := testManager(t), testManager(t)
	os.MkdirAll(src.paths.Images(), 0o700)
	os.MkdirAll(dst.paths.Images(), 0o700)
	base := filepath.Join(src.paths.Images(), "base-100.raw")
	sparseBase(t, base)
	disk := overlaySandbox(t, src, "sborig", base)
	v, _ := src.get("sborig")
	v.ForkOf = "sbsomeoneelse"
	if _, err := dst.importDisk(api.SandboxSpec{ID: "sbback", Name: "back", DiskGB: 1, Restore: true}, layeredExport(t, src, "sborig")); err != nil {
		t.Fatal(err)
	}
	restored, _ := dst.get("sbback")
	if restored.ForkOf != "" {
		t.Fatalf("the restored sandbox claims to be a fork of %q", restored.ForkOf)
	}
	if out := qemuImg(t, "compare", disk, filepath.Join(dst.dir("sbback"), restored.Disk)); !strings.Contains(out, "identical") {
		t.Fatalf("the restored disk differs: %s", out)
	}
}

func TestARestoreLargerThanItsSandboxIsRefused(t *testing.T) {
	needQemuTools(t)
	src, dst := testManager(t), testManager(t)
	os.MkdirAll(src.paths.Images(), 0o700)
	os.MkdirAll(dst.paths.Images(), 0o700)
	base := filepath.Join(src.paths.Images(), "base-100.raw")
	sparseBase(t, base)
	v, err := src.reserve(api.SandboxSpec{ID: "sbbig", Name: "big", DiskGB: 1, NoBoot: true})
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(src.dir("sbbig"), 0o700)
	qemuImg(t, "create", "-q", "-f", "qcow2", "-F", "raw", "-b", base, filepath.Join(src.dir("sbbig"), "disk.qcow2"), "5G")
	v.Disk, v.Base = "disk.qcow2", base
	_, err = dst.importDisk(api.SandboxSpec{ID: "sbsmall", Name: "small", DiskGB: 1, Restore: true}, layeredExport(t, src, "sbbig"))
	if err == nil || !strings.Contains(err.Error(), "5 GB") {
		t.Fatalf("a 5 GB disk was restored into a 1 GB sandbox: %v", err)
	}
	if _, serr := os.Stat(dst.dir("sbsmall")); !os.IsNotExist(serr) {
		t.Fatal("the refused restore left its files behind")
	}
	if bases, _ := filepath.Glob(filepath.Join(dst.paths.Images(), "base-*.raw")); len(bases) != 0 {
		t.Fatalf("the refused restore kept its base image: %v", bases)
	}
}
