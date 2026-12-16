package worker

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	vmmIDBase        = 0x5BA70000
	vmmIDCount       = 1 << 16
	vmmSharedGID     = vmmIDBase
	vmmBuilderUID    = vmmIDBase + 1
	vmmFirstUID      = vmmIDBase + 2
	vmSlice          = "ent-sandboxes.slice"
	builderUnit      = "ent-image-builder.service"
	vmOOMScoreAdjust = 500
	vmCPUWeight      = 100
	hypervisorLogCap = 16 << 20
	landlockMinABI   = 3
	runDirName       = "run"
	apiSocketName    = "api.sock"
	vsockSocketName  = "vsock.sock"
	serialSocketName = "serial.sock"
	hypervisorLog    = "hypervisor.log"
)

func vmUnit(id string) string { return "ent-vm-" + id + ".service" }

func vmMemoryLimitMB(guestMB int) int {
	return guestMB + 384 + guestMB/16
}

func vmTasksLimit(cpus int) int {
	return 64 + 2*cpus
}

func runDir(dir string) string { return filepath.Join(dir, runDirName) }

func socketPath(dir, name string) string {
	current := filepath.Join(dir, runDirName, name)
	if _, err := os.Lstat(current); err == nil {
		return current
	}
	legacy := filepath.Join(dir, name)
	if _, err := os.Lstat(legacy); err == nil {
		return legacy
	}
	return current
}

func dialSocket(path string, timeout time.Duration) (net.Conn, error) {
	fd, err := unix.Open(path, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, &net.OpError{Op: "dial", Net: "unix", Err: &os.PathError{Op: "open", Path: path, Err: err}}
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return nil, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFSOCK {
		return nil, fmt.Errorf("%s is not a socket", path)
	}
	return net.DialTimeout("unix", fmt.Sprintf("/proc/self/fd/%d", fd), timeout)
}

func (m *Manager) assignUID(v *VM) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if v.UID >= vmmFirstUID && v.UID < vmmIDBase+vmmIDCount {
		return nil
	}
	used := map[int]bool{}
	for _, o := range m.vms {
		if o != v {
			used[o.UID] = true
		}
	}
	for uid := vmmFirstUID; uid < vmmIDBase+vmmIDCount; uid++ {
		if used[uid] || hostAccountExists(uid) {
			continue
		}
		v.UID = uid
		return nil
	}
	return errors.New("no free hypervisor user IDs")
}

func hostAccountExists(id int) bool {
	s := strconv.Itoa(id)
	if _, err := user.LookupId(s); err == nil {
		return true
	}
	_, err := user.LookupGroupId(s)
	return err == nil
}

func kvmGID() int {
	var st syscall.Stat_t
	if err := syscall.Stat("/dev/kvm", &st); err != nil {
		return -1
	}
	return int(st.Gid)
}

var (
	landlockOnce sync.Once
	landlockABIv int
)

func landlockABI() int {
	landlockOnce.Do(func() {
		if os.Getenv("ENT_LANDLOCK") == "0" {
			return
		}
		r, _, errno := syscall.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
		if errno == 0 {
			landlockABIv = int(r)
		}
	})
	return landlockABIv
}

var (
	systemdOnce sync.Once
	systemdVer  int
	versionRe   = regexp.MustCompile(`^systemd (\d+)`)
)

func systemdVersion() int {
	systemdOnce.Do(func() {
		out, err := exec.Command("systemctl", "--version").Output()
		if err != nil {
			return
		}
		if m := versionRe.FindSubmatch(out); m != nil {
			systemdVer, _ = strconv.Atoi(string(m[1]))
		}
	})
	return systemdVer
}

func homeProtection(paths ...string) string {
	for _, p := range paths {
		for _, prefix := range []string{"/home", "/root", "/run/user"} {
			if p == prefix || strings.HasPrefix(p, prefix+"/") {
				return "read-only"
			}
		}
	}
	return "yes"
}

type vmmSpec struct {
	Unit     string
	Title    string
	Dir      string
	UID      int
	CPUs     int
	MemoryMB int
	Args     []string
}

func hypervisorArgs(p Paths, dir string, v *VM, cmdline string, extraDisks []string, landlock bool) []string {
	run := runDir(dir)
	args := []string{"--api-socket", "path=" + filepath.Join(run, apiSocketName)}
	extraDisk := filepath.Join(dir, "seed.iso")
	if v.Boot == BootKernel {
		args = append(args, "--kernel", filepath.Join(dir, "vmlinuz"), "--cmdline", cmdline)
		extraDisk = filepath.Join(dir, "agent.iso")
	} else {
		args = append(args, "--firmware", p.Firmware())
	}
	disks := append([]string{v.diskArg(dir), "path=" + extraDisk + ",readonly=on,image_type=raw"}, extraDisks...)
	args = append(args,
		"--cpus", fmt.Sprintf("boot=%d", v.CPUs),
		"--memory", fmt.Sprintf("size=%dM", v.MemoryMB),
		"--balloon", "size=0,free_page_reporting=on",
		"--disk")
	args = append(args, disks...)
	args = append(args,
		"--net", fmt.Sprintf("tap=%s,mac=%s", v.Tap, v.MAC),
		"--vsock", "cid=3,socket="+filepath.Join(run, vsockSocketName),
		"--rng", "src=/dev/urandom",
		"--serial", "socket="+filepath.Join(run, serialSocketName),
		"--console", "off",
		"--seccomp", "true",
	)
	if landlock {
		rules := []string{"path=" + dir + ",access=rw", "path=/dev/net/tun,access=rw"}
		if v.Base != "" && v.Disk == "disk.qcow2" {
			rules = append(rules, "path="+v.Base+",access=r")
		}
		args = append(args, "--landlock", "--landlock-rules")
		args = append(args, rules...)
	}
	return args
}

func vmmUnitArgs(p Paths, s vmmSpec, systemd int, kvm int) []string {
	prop := func(kv string) []string { return []string{"-p", kv} }
	var args []string
	args = append(args, "--quiet", "--collect", "--unit="+s.Unit, "--description="+s.Title, "--slice="+vmSlice)
	logPath := filepath.Join(s.Dir, hypervisorLog)
	props := []string{
		"Type=exec",
		"WorkingDirectory=" + s.Dir,
		"StandardInput=null",
		"StandardOutput=append:" + logPath,
		"StandardError=append:" + logPath,
		fmt.Sprintf("MemoryMax=%dM", vmMemoryLimitMB(s.MemoryMB)),
		fmt.Sprintf("TasksMax=%d", vmTasksLimit(s.CPUs)),
		fmt.Sprintf("CPUWeight=%d", vmCPUWeight),
		fmt.Sprintf("OOMScoreAdjust=%d", vmOOMScoreAdjust),
		"LimitCORE=0",
		"CapabilityBoundingSet=CAP_SETUID CAP_SETGID CAP_SETPCAP",
		"NoNewPrivileges=yes",
		"ProtectSystem=strict",
		"ReadWritePaths=" + s.Dir,
		"ProtectHome=" + homeProtection(p.Root, s.Dir),
		"PrivateTmp=yes",
		"ProtectKernelTunables=yes",
		"ProtectKernelModules=yes",
		"ProtectKernelLogs=yes",
		"ProtectControlGroups=yes",
		"ProtectClock=yes",
		"ProtectHostname=yes",
		"RestrictNamespaces=yes",
		"RestrictRealtime=yes",
		"RestrictSUIDSGID=yes",
		"LockPersonality=yes",
		"MemoryDenyWriteExecute=yes",
		"SystemCallArchitectures=native",
		"RestrictAddressFamilies=AF_UNIX",
		"DevicePolicy=closed",
		"DeviceAllow=/dev/kvm rw",
		"DeviceAllow=/dev/net/tun rw",
		"KeyringMode=private",
		"UMask=0077",
	}
	if systemd >= 247 {
		props = append(props, "ProtectProc=invisible")
	}
	if systemd >= 248 {
		props = append(props, "PrivateIPC=yes")
	}
	for _, kv := range props {
		args = append(args, prop(kv)...)
	}
	groups := strconv.Itoa(vmmSharedGID)
	if kvm > 0 {
		groups += "," + strconv.Itoa(kvm)
	}
	args = append(args, "--", "setpriv",
		"--reuid="+strconv.Itoa(s.UID), "--regid="+strconv.Itoa(s.UID), "--groups="+groups,
		"--inh-caps=-all", "--bounding-set=-all", "--no-new-privs",
		"--", p.Hypervisor())
	return append(args, s.Args...)
}

func startVMM(p Paths, s vmmSpec) (int, error) {
	stopUnit(s.Unit)
	logPath := filepath.Join(s.Dir, hypervisorLog)
	os.Remove(logPath)
	if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); err == nil {
		f.Close()
	}
	if err := run("systemd-run", vmmUnitArgs(p, s, systemdVersion(), kvmGID())...); err != nil {
		return 0, fmt.Errorf("start cloud-hypervisor: %w", err)
	}
	pid, err := unitMainPID(s.Unit)
	if err != nil || pid <= 0 {
		b, _ := os.ReadFile(logPath)
		return 0, fmt.Errorf("cloud-hypervisor exited immediately: %s", strings.TrimSpace(string(b)))
	}
	apiSock := filepath.Join(runDir(s.Dir), apiSocketName)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !pidAlive(pid, s.Dir) {
			break
		}
		if fileExists(apiSock) {
			return pid, nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !pidAlive(pid, s.Dir) {
		b, _ := os.ReadFile(logPath)
		return 0, fmt.Errorf("cloud-hypervisor exited immediately: %s", strings.TrimSpace(string(b)))
	}
	return pid, nil
}

func unitMainPID(unit string) (int, error) {
	out, err := exec.Command("systemctl", "show", "--property=MainPID", "--value", unit).Output()
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(out)))
}

func stopUnit(unit string) {
	exec.Command("systemctl", "kill", "--signal=SIGKILL", unit).Run()
	exec.Command("systemctl", "stop", unit).Run()
	exec.Command("systemctl", "reset-failed", unit).Run()
}

func pidAlive(pid int, dir string) bool {
	if pid <= 0 {
		return false
	}
	cmdline, err := settledCmdline(pid)
	if err != nil {
		return false
	}
	return strings.Contains(string(cmdline), dir+"/") && processRunning(pid)
}

func settledCmdline(pid int) ([]byte, error) {
	path := fmt.Sprintf("/proc/%d/cmdline", pid)
	deadline := time.Now().Add(500 * time.Millisecond)
	for {
		cmdline, err := os.ReadFile(path)
		if err != nil || len(cmdline) > 0 || !processRunning(pid) || time.Now().After(deadline) {
			return cmdline, err
		}
		time.Sleep(time.Millisecond)
	}
}

func secureHostLayout(p Paths) error {
	for _, d := range []string{p.Root, p.VMs(), p.Images()} {
		if err := os.MkdirAll(d, 0o710); err != nil {
			return err
		}
		if err := setOwnerMode(d, 0, vmmSharedGID, 0o710); err != nil {
			return err
		}
	}
	for _, pattern := range []string{"base-*.raw", "base-*.vmlinuz", "agent-*.iso"} {
		matches, _ := filepath.Glob(filepath.Join(p.Images(), pattern))
		for _, f := range matches {
			shareReadOnly(f)
		}
	}
	return nil
}

func shareReadOnly(path string) error {
	return setOwnerMode(path, 0, vmmSharedGID, 0o640)
}

func setOwnerMode(path string, uid, gid int, mode os.FileMode) error {
	if os.Geteuid() == 0 {
		if err := os.Lchown(path, uid, gid); err != nil {
			return err
		}
	}
	return os.Chmod(path, mode)
}

func prepareVMMDir(dir string, uid int, ownedFiles ...string) error {
	if err := setOwnerMode(dir, 0, uid, 0o750); err != nil {
		return err
	}
	run := runDir(dir)
	if st, err := os.Lstat(run); err == nil && !st.IsDir() {
		os.Remove(run)
	}
	if err := os.MkdirAll(run, 0o700); err != nil {
		return err
	}
	if err := setOwnerMode(run, uid, uid, 0o700); err != nil {
		return err
	}
	entries, _ := os.ReadDir(run)
	for _, e := range entries {
		os.Remove(filepath.Join(run, e.Name()))
	}
	for _, name := range []string{apiSocketName, vsockSocketName} {
		os.Remove(filepath.Join(dir, name))
	}
	for _, f := range ownedFiles {
		if err := setOwnerMode(filepath.Join(dir, f), uid, uid, 0o600); err != nil {
			return err
		}
	}
	if kernel := filepath.Join(dir, transferKernel); fileExists(kernel) {
		if err := shareReadOnly(kernel); err != nil {
			return err
		}
	}
	return nil
}

func capFile(path string, limit int64) {
	if st, err := os.Stat(path); err == nil && st.Size() > limit {
		os.Truncate(path, 0)
	}
}
