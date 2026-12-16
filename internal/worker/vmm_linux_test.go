package worker

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
)

func argValue(args []string, flag string) []string {
	var out []string
	for i, a := range args {
		if a == flag {
			for _, v := range args[i+1:] {
				if strings.HasPrefix(v, "--") {
					break
				}
				out = append(out, v)
			}
		}
	}
	return out
}

func testVM() *VM {
	return &VM{ID: "sbtest", CPUs: 2, MemoryMB: 2048, Tap: "bt0011223344", MAC: "52:54:00:00:00:01", Disk: "disk.qcow2", Base: "/var/lib/ent/images/base-1.raw", Boot: BootKernel}
}

func TestHypervisorArgsKeepSocketsSerialAndLimitsInsideTheVMDir(t *testing.T) {
	p := Paths{Root: "/var/lib/ent"}
	dir := p.VM("sbtest")
	args := hypervisorArgs(p, dir, testVM(), "console=ttyS0", nil, true)
	run := filepath.Join(dir, "run")
	checks := map[string]string{
		"--api-socket": "path=" + filepath.Join(run, "api.sock"),
		"--vsock":      "cid=3,socket=" + filepath.Join(run, "vsock.sock"),
		"--serial":     "socket=" + filepath.Join(run, "serial.sock"),
		"--console":    "off",
		"--seccomp":    "true",
		"--balloon":    "size=0,free_page_reporting=on",
		"--kernel":     filepath.Join(dir, "vmlinuz"),
	}
	for flag, want := range checks {
		if got := argValue(args, flag); len(got) != 1 || got[0] != want {
			t.Errorf("%s = %v, want %s", flag, got, want)
		}
	}
	if !slices.Contains(args, "--landlock") {
		t.Fatal("landlock is not enabled")
	}
	rules := argValue(args, "--landlock-rules")
	for _, want := range []string{"path=" + dir + ",access=rw", "path=/var/lib/ent/images/base-1.raw,access=r", "path=/dev/net/tun,access=rw"} {
		if !slices.Contains(rules, want) {
			t.Errorf("landlock rules %v miss %s", rules, want)
		}
	}
	for _, r := range rules {
		if strings.Contains(r, "path=/var/lib/ent,") || strings.Contains(r, "path=/,") {
			t.Errorf("landlock rule %s opens more than the sandbox's own files", r)
		}
	}
	for _, a := range args {
		if strings.Contains(a, "file=") {
			t.Errorf("argument %q writes to an unbounded file", a)
		}
	}
	if disks := argValue(args, "--disk"); len(disks) != 2 || !strings.Contains(disks[1], "readonly=on") {
		t.Errorf("disks %v", disks)
	}
}

func TestHypervisorArgsWithoutLandlock(t *testing.T) {
	p := Paths{Root: "/var/lib/ent"}
	v := testVM()
	v.Boot = ""
	args := hypervisorArgs(p, p.VM(v.ID), v, "", []string{kernelDiskArg("/x")}, false)
	if slices.Contains(args, "--landlock") || slices.Contains(args, "--landlock-rules") {
		t.Fatal("landlock requested on a kernel without it")
	}
	if got := argValue(args, "--firmware"); len(got) != 1 || got[0] != p.Firmware() {
		t.Fatalf("firmware %v", got)
	}
	disks := argValue(args, "--disk")
	if len(disks) != 3 || disks[2] != "path=/x/kernel.raw,image_type=raw,serial=entkernel" {
		t.Fatalf("disks %v", disks)
	}
}

func TestVMMUnitRunsUnprivilegedWithLimits(t *testing.T) {
	p := Paths{Root: "/var/lib/ent"}
	dir := p.VM("sbtest")
	args := vmmUnitArgs(p, vmmSpec{Unit: vmUnit("sbtest"), Dir: dir, UID: vmmFirstUID + 7, CPUs: 4, MemoryMB: 4096, Args: []string{"--cpus", "boot=4"}}, 255, 993)
	var props []string
	for i, a := range args {
		if a == "-p" {
			props = append(props, args[i+1])
		}
	}
	for _, want := range []string{
		"Type=exec",
		"MemoryMax=4736M",
		"TasksMax=72",
		"CPUWeight=100",
		"OOMScoreAdjust=500",
		"LimitCORE=0",
		"NoNewPrivileges=yes",
		"ProtectSystem=strict",
		"ReadWritePaths=" + dir,
		"ProtectHome=yes",
		"PrivateTmp=yes",
		"RestrictAddressFamilies=AF_UNIX",
		"DevicePolicy=closed",
		"DeviceAllow=/dev/kvm rw",
		"DeviceAllow=/dev/net/tun rw",
		"ProtectProc=invisible",
		"PrivateIPC=yes",
		"CapabilityBoundingSet=CAP_SETUID CAP_SETGID CAP_SETPCAP",
		"StandardOutput=append:" + filepath.Join(dir, "hypervisor.log"),
	} {
		if !slices.Contains(props, want) {
			t.Errorf("unit misses %s", want)
		}
	}
	if !slices.Contains(args, "--slice=ent-sandboxes.slice") || !slices.Contains(args, "--unit=ent-vm-sbtest.service") || !slices.Contains(args, "--collect") {
		t.Errorf("unit options %v", args)
	}
	sep := slices.Index(args, "--")
	if sep < 0 || args[sep+1] != "setpriv" {
		t.Fatalf("cloud-hypervisor is not started through setpriv: %v", args)
	}
	uid := fmt.Sprint(vmmFirstUID + 7)
	tail := args[sep+1:]
	for _, want := range []string{"--reuid=" + uid, "--regid=" + uid, fmt.Sprintf("--groups=%d,993", vmmSharedGID), "--inh-caps=-all", "--bounding-set=-all", "--no-new-privs", p.Hypervisor(), "boot=4"} {
		if !slices.Contains(tail, want) {
			t.Errorf("setpriv command %v misses %s", tail, want)
		}
	}
	old := vmmUnitArgs(p, vmmSpec{Unit: "u", Dir: dir, UID: vmmFirstUID, CPUs: 1, MemoryMB: 1024}, 245, -1)
	for _, a := range old {
		if strings.HasPrefix(a, "ProtectProc") || strings.HasPrefix(a, "PrivateIPC") {
			t.Errorf("systemd 245 gets %s, which it does not know", a)
		}
		if strings.HasPrefix(a, "--groups=") && a != fmt.Sprintf("--groups=%d", vmmSharedGID) {
			t.Errorf("groups %s without a kvm group", a)
		}
	}
}

func TestHomeProtectionAllowsDataUnderHome(t *testing.T) {
	if homeProtection("/var/lib/ent") != "yes" {
		t.Fatal("default data dir should hide /home")
	}
	if homeProtection("/home/me/ent") != "read-only" || homeProtection("/root/ent") != "read-only" {
		t.Fatal("a data dir under a home directory must stay reachable")
	}
	if homeProtection("/homestead") != "yes" {
		t.Fatal("prefix match is too loose")
	}
}

func TestMemoryLimitLeavesRoomForTheHypervisor(t *testing.T) {
	for _, mb := range []int{512, 2048, 16384} {
		limit := vmMemoryLimitMB(mb)
		if limit < mb+256 || limit > mb+mb/4+512 {
			t.Errorf("guest %dM gets a %dM limit", mb, limit)
		}
	}
}

func TestTapIsOwnedByTheHypervisorUser(t *testing.T) {
	got := strings.Join(tapArgs("bt01", 1234), " ")
	if got != "tuntap add dev bt01 mode tap user 1234 group 1234" {
		t.Fatal(got)
	}
}

func TestAssignUIDGivesEachSandboxItsOwnUser(t *testing.T) {
	n, _ := ParseNetwork("10.99.0.0/24")
	m := NewManager(Paths{Root: t.TempDir()}, n, nil)
	seen := map[int]bool{}
	for i := 0; i < 20; i++ {
		v, err := m.reserve(api.SandboxSpec{ID: fmt.Sprintf("sb%d", i)})
		if err != nil {
			t.Fatal(err)
		}
		if err := m.assignUID(v); err != nil {
			t.Fatal(err)
		}
		if seen[v.UID] || v.UID < vmmFirstUID || v.UID >= vmmIDBase+vmmIDCount {
			t.Fatalf("uid %d reused or out of range", v.UID)
		}
		seen[v.UID] = true
		before := v.UID
		m.assignUID(v)
		if v.UID != before {
			t.Fatal("uid changed on restart")
		}
	}
	v, _ := m.get("sb3")
	freed := v.UID
	m.release("sb3")
	w, _ := m.reserve(api.SandboxSpec{ID: "sbnew"})
	m.assignUID(w)
	if w.UID != freed {
		t.Fatalf("got %d, want the freed %d", w.UID, freed)
	}
}

func TestSocketPathFallsBackToLegacyLayout(t *testing.T) {
	dir := t.TempDir()
	if got := socketPath(dir, "vsock.sock"); got != filepath.Join(dir, "run", "vsock.sock") {
		t.Fatal(got)
	}
	os.WriteFile(filepath.Join(dir, "vsock.sock"), nil, 0o600)
	if got := socketPath(dir, "vsock.sock"); got != filepath.Join(dir, "vsock.sock") {
		t.Fatal(got)
	}
	os.MkdirAll(filepath.Join(dir, "run"), 0o700)
	os.WriteFile(filepath.Join(dir, "run", "vsock.sock"), nil, 0o600)
	if got := socketPath(dir, "vsock.sock"); got != filepath.Join(dir, "run", "vsock.sock") {
		t.Fatal(got)
	}
}

func TestDialSocketRefusesSymlinksAndFiles(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real.sock")
	l, err := net.Listen("unix", real)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Write([]byte("hi"))
			c.Close()
		}
	}()
	c, err := dialSocket(real, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 2)
	if _, err := c.Read(buf); err != nil || string(buf) != "hi" {
		t.Fatalf("read %q %v", buf, err)
	}
	c.Close()
	link := filepath.Join(dir, "link.sock")
	os.Symlink(real, link)
	if c, err := dialSocket(link, time.Second); err == nil {
		c.Close()
		t.Fatal("followed a symlink a hypervisor could plant")
	}
	file := filepath.Join(dir, "file.sock")
	os.WriteFile(file, nil, 0o600)
	if _, err := dialSocket(file, time.Second); err == nil {
		t.Fatal("dialed a regular file")
	}
}

func TestPrepareVMMDirLeavesOnlyRunAndDiskWritable(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "disk.qcow2"), nil, 0o644)
	os.WriteFile(filepath.Join(dir, "api.sock"), nil, 0o600)
	os.MkdirAll(filepath.Join(dir, "run"), 0o755)
	os.WriteFile(filepath.Join(dir, "run", "vsock.sock"), nil, 0o600)
	if err := prepareVMMDir(dir, vmmFirstUID, "disk.qcow2"); err != nil {
		t.Fatal(err)
	}
	mode := func(name string) os.FileMode {
		st, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return st.Mode().Perm()
	}
	if mode(".") != 0o750 || mode("run") != 0o700 || mode("disk.qcow2") != 0o600 {
		t.Fatalf("modes dir %v run %v disk %v", mode("."), mode("run"), mode("disk.qcow2"))
	}
	for _, stale := range []string{"api.sock", "run/vsock.sock"} {
		if fileExists(filepath.Join(dir, stale)) {
			t.Errorf("%s survived", stale)
		}
	}
}

func TestCappedLogKeepsTheNewestBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "serial.log")
	l, err := openCappedLog(path, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var all []byte
	for i := 0; i < 500; i++ {
		line := []byte(fmt.Sprintf("line %04d\n", i))
		all = append(all, line...)
		if n, err := l.Write(line); err != nil || n != len(line) {
			t.Fatal(n, err)
		}
	}
	big := bytes.Repeat([]byte("z"), 5000)
	l.Write(big)
	l.Write([]byte("last\n"))
	l.Close()
	cur, _ := os.ReadFile(path)
	prev, _ := os.ReadFile(path + ".1")
	if len(cur) > 1000 || len(prev) > 1000 {
		t.Fatalf("log grew past its cap: %d + %d", len(cur), len(prev))
	}
	if !bytes.HasSuffix(cur, []byte("last\n")) {
		t.Fatalf("newest output lost: %q", cur)
	}
	if !bytes.HasSuffix(prev, bytes.Repeat([]byte("z"), 1000)) {
		t.Fatalf("rotated log %q", prev[:min(len(prev), 40)])
	}
}

func TestLineSplitterBoundsLongLines(t *testing.T) {
	var lines []string
	s := &lineSplitter{onLine: func(l string) { lines = append(lines, l) }}
	s.Write([]byte("ENT_STEP 1/3 a\nENT_ST"))
	s.Write([]byte("EP 2/3 b\n"))
	s.Write(bytes.Repeat([]byte("x"), serialLineMax+10))
	if len(lines) != 3 || lines[0] != "ENT_STEP 1/3 a" || lines[1] != "ENT_STEP 2/3 b" || len(lines[2]) != serialLineMax+10 {
		t.Fatalf("lines %d %q", len(lines), lines[:2])
	}
	if len(s.buf) != 0 {
		t.Fatal("a line without a newline kept growing")
	}
}

func TestDrainSerialCopiesIntoACappedLogUntilTheVMExits(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(runDir(dir), 0o700)
	l, err := net.Listen("unix", filepath.Join(runDir(dir), serialSocketName))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	vmm := exec.Command("sh", "-c", "sleep 30; :", filepath.Join(dir, "marker"))
	if err := vmm.Start(); err != nil {
		t.Fatal(err)
	}
	defer vmm.Process.Kill()
	execDeadline := time.Now().Add(5 * time.Second)
	for !pidAlive(vmm.Process.Pid, dir) {
		if time.Now().After(execDeadline) {
			t.Fatal("the stand-in VMM never started")
		}
		time.Sleep(5 * time.Millisecond)
	}
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		l.Close()
		chunk := bytes.Repeat([]byte("flood flood flood\n"), 4096)
		for i := 0; i < 200; i++ {
			c.Write(chunk)
		}
		c.Write([]byte("ENT_PROVISION_OK\n"))
		c.Close()
		vmm.Process.Kill()
		vmm.Wait()
		l.Close()
	}()
	ok := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		drainSerial(dir, vmm.Process.Pid, func(line string) {
			if line == "ENT_PROVISION_OK" {
				ok <- struct{}{}
			}
		})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("drain did not stop after the VM exited")
	}
	select {
	case <-ok:
	default:
		t.Fatal("line callback missed the final line")
	}
	for _, name := range []string{serialLogName, serialLogName + ".1"} {
		st, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if st.Size() > serialLogCap {
			t.Fatalf("%s is %d bytes", name, st.Size())
		}
	}
}

func kernelDiskWith(t *testing.T, header string, kernel []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kernel.raw")
	if err := createKernelDisk(path); err != nil {
		t.Fatal(err)
	}
	f, _ := os.OpenFile(path, os.O_WRONLY, 0)
	f.WriteAt([]byte(header), 0)
	f.WriteAt(kernel, kernelDiskHeader)
	f.Close()
	return path
}

func TestReadKernelDiskVerifiesSizeAndChecksum(t *testing.T) {
	kernel := bytes.Repeat([]byte("vmlinuz"), 10000)
	sum := sha256.Sum256(kernel)
	good := fmt.Sprintf("ENTKERNEL1 %d %s\n", len(kernel), hex.EncodeToString(sum[:]))
	dst := filepath.Join(t.TempDir(), "base-1.vmlinuz")
	if err := readKernelDisk(kernelDiskWith(t, good, kernel), dst); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dst); !bytes.Equal(got, kernel) {
		t.Fatal("kernel differs")
	}
	tampered := append([]byte(nil), kernel...)
	tampered[5] ^= 1
	cases := map[string]string{
		"blank":        "",
		"wrong magic":  strings.Replace(good, "ENTKERNEL1", "ENTKERNEL9", 1),
		"too big":      fmt.Sprintf("ENTKERNEL1 %d %s\n", kernelDiskMax+1, hex.EncodeToString(sum[:])),
		"negative":     fmt.Sprintf("ENTKERNEL1 -5 %s\n", hex.EncodeToString(sum[:])),
		"bad checksum": fmt.Sprintf("ENTKERNEL1 %d %s\n", len(kernel), strings.Repeat("0", 64)),
		"short sum":    fmt.Sprintf("ENTKERNEL1 %d abcd\n", len(kernel)),
	}
	for name, header := range cases {
		out := filepath.Join(t.TempDir(), "k")
		if err := readKernelDisk(kernelDiskWith(t, header, kernel), out); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if fileExists(out) || fileExists(out+".tmp") {
			t.Errorf("%s: left a kernel behind", name)
		}
	}
	out := filepath.Join(t.TempDir(), "k")
	if err := readKernelDisk(kernelDiskWith(t, good, tampered), out); err == nil || fileExists(out) {
		t.Fatal("accepted a kernel that does not match its checksum")
	}
}

func TestExportKernelScriptWritesTheHeaderTheHostReads(t *testing.T) {
	for _, want := range []string{"/dev/disk/by-id/virtio-entkernel", "readlink -f /boot/vmlinuz", "printf 'ENTKERNEL1 %s %s\\n'", "bs=4096 seek=1"} {
		if !strings.Contains(exportKernelScript, want) {
			t.Errorf("script misses %q", want)
		}
	}
}

func TestPrepareVMMDirLetsTheSandboxReadAKernelThatArrivedWithAMove(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "disk.qcow2"), nil, 0o600)
	os.WriteFile(filepath.Join(dir, transferKernel), []byte("kernel"), 0o600)
	if err := prepareVMMDir(dir, vmmFirstUID, "disk.qcow2"); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(dir, transferKernel))
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o640 {
		t.Fatalf("kernel mode %v, want 0640 so the sandbox's own user can read it through the shared group", st.Mode().Perm())
	}
}
