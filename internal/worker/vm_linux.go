package worker

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
)

type VM struct {
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	CPUs     int              `json:"cpus"`
	MemoryMB int              `json:"memoryMB"`
	DiskGB   int              `json:"diskGB"`
	IP       string           `json:"ip"`
	MAC      string           `json:"mac"`
	Tap      string           `json:"tap"`
	PID      int              `json:"pid"`
	Disk     string           `json:"disk,omitempty"`
	Base     string           `json:"base,omitempty"`
	Boot     string           `json:"boot,omitempty"`
	ForkOf   string           `json:"forkOf,omitempty"`
	State    api.SandboxState `json:"state"`
	Desired  string           `json:"desired"`
	Error    string           `json:"error,omitempty"`
	Created  time.Time        `json:"created"`

	mu sync.Mutex
}

type Manager struct {
	paths    Paths
	net      Network
	mu       sync.Mutex
	vms      map[string]*VM
	notify   func(api.WorkerSandbox)
	onDelete func()
}

func NewManager(p Paths, n Network, notify func(api.WorkerSandbox)) *Manager {
	return &Manager{paths: p, net: n, vms: map[string]*VM{}, notify: notify}
}

func (m *Manager) dir(id string) string { return m.paths.VM(id) }

func (v *VM) snapshot() api.WorkerSandbox {
	return api.WorkerSandbox{ID: v.ID, State: v.State, IP: v.IP, Error: v.Error}
}

func (m *Manager) save(v *VM) error {
	b, _ := json.MarshalIndent(v, "", "  ")
	tmp := filepath.Join(m.dir(v.ID), "vm.json.tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(m.dir(v.ID), "vm.json"))
}

func (m *Manager) setState(v *VM, st api.SandboxState, errMsg string) {
	v.State = st
	v.Error = errMsg
	m.save(v)
	if m.notify != nil {
		m.notify(v.snapshot())
	}
}

func (m *Manager) List() []api.WorkerSandbox {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]api.WorkerSandbox, 0, len(m.vms))
	for _, v := range m.vms {
		out = append(out, v.snapshot())
	}
	return out
}

func (m *Manager) get(id string) (*VM, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.vms[id]
	if !ok {
		return nil, fmt.Errorf("sandbox %s not found on this worker", id)
	}
	return v, nil
}

func (m *Manager) Load() error {
	if err := os.MkdirAll(m.paths.VMs(), 0o700); err != nil {
		return err
	}
	entries, err := os.ReadDir(m.paths.VMs())
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(m.paths.VMs(), e.Name(), "vm.json"))
		if err != nil {
			continue
		}
		var v VM
		if json.Unmarshal(b, &v) != nil || v.ID == "" {
			continue
		}
		m.vms[v.ID] = &v
	}
	return nil
}

func (m *Manager) Adopt(ctx context.Context) {
	m.mu.Lock()
	vms := make([]*VM, 0, len(m.vms))
	for _, v := range m.vms {
		vms = append(vms, v)
	}
	m.mu.Unlock()
	for _, v := range vms {
		v := v
		if m.alive(v) {
			if err := guardTap(v.Tap, v.IP, v.MAC); err != nil {
				slog.Warn("could not bind the sandbox to its address", "sandbox", v.ID, "err", err)
			}
			go m.watch(v)
			go func() {
				if err := m.waitAgent(ctx, v, 2*time.Minute); err == nil {
					v.mu.Lock()
					m.setState(v, api.SandboxRunning, "")
					v.mu.Unlock()
				}
			}()
			continue
		}
		if v.State == api.SandboxCreating && v.Desired == "stopped" {
			m.setState(v, api.SandboxError, "the worker restarted while it was copying this disk")
			continue
		}
		if v.Desired == "running" {
			go func() {
				v.mu.Lock()
				defer v.mu.Unlock()
				if err := m.start(ctx, v); err != nil {
					m.setState(v, api.SandboxError, err.Error())
				}
			}()
		} else if v.State != api.SandboxStopped && v.State != api.SandboxError {
			m.setState(v, api.SandboxStopped, "")
		}
	}
}

func (m *Manager) alive(v *VM) bool {
	if v.PID <= 0 {
		return false
	}
	cmdline, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", v.PID))
	if err != nil {
		return false
	}
	return strings.Contains(string(cmdline), m.dir(v.ID))
}

func (m *Manager) reserve(spec api.SandboxSpec) (*VM, error) {
	if err := checkSandboxID(spec.ID); err != nil {
		return nil, err
	}
	if err := checkSandboxResources(spec, currentHostLimits(m.paths.Root)); err != nil {
		return nil, err
	}
	if checkSandboxName(spec.Name) != nil {
		spec.Name = spec.ID
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.vms[spec.ID]; exists {
		return nil, fmt.Errorf("sandbox %s already exists", spec.ID)
	}
	used := map[string]bool{}
	for _, v := range m.vms {
		used[v.IP] = true
	}
	size := m.net.Size()
	for i := 10; i < size-10; i++ {
		ip := m.net.Nth(i).String()
		if used[ip] {
			continue
		}
		desired := "running"
		if spec.NoBoot {
			desired = "stopped"
		}
		v := &VM{
			ID: spec.ID, Name: spec.Name, CPUs: spec.CPUs, MemoryMB: spec.MemoryMB, DiskGB: spec.DiskGB,
			IP: ip, MAC: macAddress(spec.ID), Tap: tapName(spec.ID), State: api.SandboxCreating, Desired: desired, Created: time.Now().UTC(),
		}
		m.vms[v.ID] = v
		return v, nil
	}
	return nil, errors.New("no free IP addresses in the sandbox subnet")
}

func (m *Manager) release(id string) {
	m.mu.Lock()
	delete(m.vms, id)
	m.mu.Unlock()
}

func (m *Manager) Create(ctx context.Context, spec api.SandboxSpec) (api.WorkerSandbox, error) {
	if _, err := os.Stat(m.paths.BaseImage()); err != nil {
		return api.WorkerSandbox{}, errors.New("the base image is not built yet")
	}
	v, err := m.reserve(spec)
	if err != nil {
		return api.WorkerSandbox{}, err
	}
	if err := os.MkdirAll(m.dir(v.ID), 0o700); err != nil {
		m.release(v.ID)
		return api.WorkerSandbox{}, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	m.setState(v, api.SandboxCreating, "")
	makeDisk := m.createDisk
	if spec.From != "" {
		makeDisk = func(v *VM) error { return m.copyDiskFrom(v, spec.From) }
	}
	if err := makeDisk(v); err != nil {
		m.setState(v, api.SandboxError, err.Error())
		return v.snapshot(), err
	}
	m.save(v)
	if spec.NoBoot {
		m.setState(v, api.SandboxStopped, "")
		return v.snapshot(), nil
	}
	if err := m.start(ctx, v); err != nil {
		m.setState(v, api.SandboxError, err.Error())
		return v.snapshot(), err
	}
	return v.snapshot(), nil
}

func (m *Manager) createDisk(v *VM) error {
	base, err := filepath.EvalSymlinks(m.paths.BaseImage())
	if err != nil {
		return err
	}
	v.Base = base
	dir := m.dir(v.ID)
	if kernel := KernelFor(base); fileExists(kernel) {
		if err := linkOrCopy(kernel, filepath.Join(dir, "vmlinuz")); err == nil {
			v.Boot = BootKernel
		}
	}
	if os.Getenv("BAT_DISK_MODE") != "copy" {
		disk := filepath.Join(dir, "disk.qcow2")
		out, err := exec.Command("qemu-img", "create", "-q", "-f", "qcow2", "-F", "raw", "-b", base, disk, fmt.Sprintf("%dG", v.DiskGB)).CombinedOutput()
		if err == nil {
			v.Disk = "disk.qcow2"
			return nil
		}
		fmt.Fprintf(os.Stderr, "qcow2 overlay failed, falling back to a full copy: %v: %s\n", err, strings.TrimSpace(string(out)))
	}
	disk := filepath.Join(dir, "disk.raw")
	if err := cloneDisk(base, disk); err != nil {
		return err
	}
	v.Disk = "disk.raw"
	return growFile(disk, int64(v.DiskGB)<<30)
}

func (v *VM) diskArg(dir string) string {
	if v.Disk == "disk.qcow2" {
		return "path=" + filepath.Join(dir, v.Disk) + ",image_type=qcow2,backing_files=on"
	}
	return "path=" + filepath.Join(dir, "disk.raw") + ",image_type=raw"
}

func (m *Manager) BasesInUse() map[string]bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	used := map[string]bool{}
	for _, v := range m.vms {
		if v.Base != "" && v.Disk == "disk.qcow2" {
			used[v.Base] = true
		}
	}
	return used
}

func cloneDisk(src, dst string) error {
	out, err := exec.Command("cp", "--reflink=auto", "--sparse=always", src, dst).CombinedOutput()
	if err != nil {
		return fmt.Errorf("copy base image: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func growFile(path string, size int64) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if st.Size() >= size {
		return nil
	}
	return os.Truncate(path, size)
}

func (m *Manager) Start(ctx context.Context, id, name string) (api.WorkerSandbox, error) {
	v, err := m.get(id)
	if err != nil {
		return api.WorkerSandbox{}, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if m.alive(v) {
		m.setState(v, api.SandboxRunning, "")
		return v.snapshot(), nil
	}
	v.Desired = "running"
	if name != "" && checkSandboxName(name) == nil {
		v.Name = name
	}
	if err := m.start(ctx, v); err != nil {
		m.setState(v, api.SandboxError, err.Error())
		return v.snapshot(), err
	}
	return v.snapshot(), nil
}

func (m *Manager) seed(v *VM) error {
	meta := fmt.Sprintf("instance-id: %s\nlocal-hostname: %s\n", v.ID, v.Name)
	network := fmt.Sprintf(`version: 2
ethernets:
  primary:
    match:
      macaddress: "%s"
    set-name: eth0
    addresses: [%s/%d]
    routes:
      - to: default
        via: %s
    nameservers:
      addresses: [1.1.1.1, 8.8.8.8]
`, v.MAC, v.IP, m.net.Prefix, m.net.Gateway)
	userData := "#cloud-config\npreserve_hostname: false\nhostname: " + v.Name + "\nmanage_etc_hosts: true\n"
	if v.ForkOf != "" {
		userData += forkIdentityBootcmd
	}
	files := []SeedFile{
		{Name: "meta-data", Content: []byte(meta)},
		{Name: "network-config", Content: []byte(network)},
		{Name: "user-data", Content: []byte(userData)},
	}
	if _, err := os.Stat(m.paths.Agent()); err == nil {
		files = append(files, SeedFile{Name: "bat-agent", Source: m.paths.Agent()})
	}
	return WriteSeedISO(filepath.Join(m.dir(v.ID), "seed.iso"), "cidata", files)
}

func (m *Manager) start(ctx context.Context, v *VM) error {
	m.setState(v, api.SandboxStarting, "")
	dir := m.dir(v.ID)
	cmdline := ""
	if v.Boot == BootKernel {
		iso, err := m.agentISO()
		if err != nil {
			return fmt.Errorf("prepare agent disk: %w", err)
		}
		if err := linkOrCopy(iso, filepath.Join(dir, "agent.iso")); err != nil {
			return fmt.Errorf("prepare agent disk: %w", err)
		}
		cmdline = m.kernelCmdline(v)
	} else if err := m.seed(v); err != nil {
		return fmt.Errorf("write seed: %w", err)
	}
	if err := createTap(v.Tap, v.IP, v.MAC); err != nil {
		return err
	}
	os.Remove(filepath.Join(dir, "api.sock"))
	os.Remove(filepath.Join(dir, "vsock.sock"))
	pid, err := launchHypervisor(m.paths, dir, v, cmdline)
	if err != nil {
		deleteTap(v.Tap, v.IP, v.MAC)
		return err
	}
	v.PID = pid
	m.save(v)
	go m.watch(v)
	if err := m.waitAgent(ctx, v, 4*time.Minute); err != nil {
		return fmt.Errorf("sandbox did not come up: %w (see %s)", err, filepath.Join(dir, "serial.log"))
	}
	m.setState(v, api.SandboxRunning, "")
	return nil
}

func launchHypervisor(p Paths, dir string, v *VM, cmdline string) (int, error) {
	args := []string{"--api-socket", "path=" + filepath.Join(dir, "api.sock")}
	extraDisk := filepath.Join(dir, "seed.iso")
	if v.Boot == BootKernel {
		args = append(args, "--kernel", filepath.Join(dir, "vmlinuz"), "--cmdline", cmdline)
		extraDisk = filepath.Join(dir, "agent.iso")
	} else {
		args = append(args, "--firmware", p.Firmware())
	}
	args = append(args,
		"--cpus", fmt.Sprintf("boot=%d", v.CPUs),
		"--memory", fmt.Sprintf("size=%dM", v.MemoryMB),
		"--disk", v.diskArg(dir), "path="+extraDisk+",readonly=on,image_type=raw",
		"--net", fmt.Sprintf("tap=%s,mac=%s", v.Tap, v.MAC),
		"--vsock", "cid=3,socket="+filepath.Join(dir, "vsock.sock"),
		"--rng", "src=/dev/urandom",
		"--serial", "file="+filepath.Join(dir, "serial.log"),
		"--console", "off",
	)
	logf, err := os.OpenFile(filepath.Join(dir, "hypervisor.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	defer logf.Close()
	cmd := exec.Command(p.Hypervisor(), args...)
	cmd.Stdout = logf
	cmd.Stderr = logf
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("start cloud-hypervisor: %w", err)
	}
	pid := cmd.Process.Pid
	exited := make(chan struct{})
	go func() {
		cmd.Wait()
		close(exited)
	}()
	apiSock := filepath.Join(dir, "api.sock")
	deadline := time.Now().Add(2 * time.Second)
	for !fileExists(apiSock) && time.Now().Before(deadline) {
		select {
		case <-exited:
			deadline = time.Now()
		case <-time.After(20 * time.Millisecond):
		}
	}
	select {
	case <-exited:
		b, _ := os.ReadFile(filepath.Join(dir, "hypervisor.log"))
		return 0, fmt.Errorf("cloud-hypervisor exited immediately: %s", strings.TrimSpace(string(b)))
	default:
	}
	return pid, nil
}

func (m *Manager) watch(v *VM) {
	for {
		time.Sleep(3 * time.Second)
		v.mu.Lock()
		pid := v.PID
		if pid == 0 {
			v.mu.Unlock()
			return
		}
		if m.alive(v) {
			v.mu.Unlock()
			continue
		}
		deleteTap(v.Tap, v.IP, v.MAC)
		v.PID = 0
		if v.State != api.SandboxDeleting {
			v.Desired = "stopped"
			m.setState(v, api.SandboxStopped, "")
		}
		v.mu.Unlock()
		return
	}
}

func DialVsock(dir string, port int, timeout time.Duration) (net.Conn, error) {
	c, err := net.DialTimeout("unix", filepath.Join(dir, "vsock.sock"), timeout)
	if err != nil {
		return nil, err
	}
	c.SetDeadline(time.Now().Add(timeout))
	if _, err := fmt.Fprintf(c, "CONNECT %d\n", port); err != nil {
		c.Close()
		return nil, err
	}
	r := bufio.NewReader(c)
	line, err := r.ReadString('\n')
	if err != nil {
		c.Close()
		return nil, err
	}
	if !strings.HasPrefix(line, "OK") {
		c.Close()
		return nil, fmt.Errorf("vsock: %s", strings.TrimSpace(line))
	}
	c.SetDeadline(time.Time{})
	if r.Buffered() > 0 {
		return &bufferedConn{Conn: c, r: r}, nil
	}
	return c, nil
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (b *bufferedConn) Read(p []byte) (int, error) { return b.r.Read(p) }

func (m *Manager) DialAgent(id string) (net.Conn, error) {
	v, err := m.get(id)
	if err != nil {
		return nil, err
	}
	if !m.alive(v) {
		return nil, fmt.Errorf("sandbox %s is not running", v.Name)
	}
	return DialVsock(m.dir(id), agentproto.VsockPort, 10*time.Second)
}

func (m *Manager) waitAgent(ctx context.Context, v *VM, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	dir := m.dir(v.ID)
	var lastErr error
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !m.alive(v) {
			return errors.New("the VM exited during boot")
		}
		c, err := DialVsock(dir, agentproto.VsockPort, 2*time.Second)
		if err == nil {
			_, err = agentproto.Ping(c, 3*time.Second)
			c.Close()
			if err == nil {
				return nil
			}
		}
		lastErr = err
		time.Sleep(100 * time.Millisecond)
	}
	if lastErr == nil {
		lastErr = errors.New("timeout")
	}
	return fmt.Errorf("agent unreachable: %v", lastErr)
}

func chAPI(dir, method, path string) error {
	client := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(dir, "api.sock"))
		}},
	}
	req, _ := http.NewRequest(method, "http://localhost/api/v1/"+path, nil)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(b)))
	}
	return nil
}

func (m *Manager) Stop(ctx context.Context, id string, force bool) (api.WorkerSandbox, error) {
	v, err := m.get(id)
	if err != nil {
		return api.WorkerSandbox{}, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.Desired = "stopped"
	if !m.alive(v) {
		deleteTap(v.Tap, v.IP, v.MAC)
		v.PID = 0
		m.setState(v, api.SandboxStopped, "")
		return v.snapshot(), nil
	}
	m.setState(v, api.SandboxStopping, "")
	m.halt(v, force)
	m.setState(v, api.SandboxStopped, "")
	return v.snapshot(), nil
}

func (m *Manager) halt(v *VM, force bool) {
	dir := m.dir(v.ID)
	if !force {
		if c, err := DialVsock(dir, agentproto.VsockPort, 3*time.Second); err == nil {
			agentproto.RunExec(c, agentproto.Exec{Cmd: []string{"systemctl", "poweroff"}, User: "root"}, agentproto.ExecIO{})
			c.Close()
		} else {
			chAPI(dir, http.MethodPut, "vm.power-button")
		}
		for i := 0; i < 600 && m.alive(v); i++ {
			time.Sleep(100 * time.Millisecond)
		}
	}
	if m.alive(v) {
		chAPI(dir, http.MethodPut, "vmm.shutdown")
		for i := 0; i < 50 && m.alive(v); i++ {
			time.Sleep(100 * time.Millisecond)
		}
	}
	if m.alive(v) {
		syscall.Kill(v.PID, syscall.SIGKILL)
		time.Sleep(500 * time.Millisecond)
	}
	deleteTap(v.Tap, v.IP, v.MAC)
	v.PID = 0
}

func (m *Manager) Delete(ctx context.Context, id string) error {
	v, err := m.get(id)
	if err != nil {
		if checkSandboxID(id) != nil {
			return err
		}
		dir := m.dir(id)
		if _, serr := os.Stat(dir); serr == nil {
			return os.RemoveAll(dir)
		}
		return nil
	}
	v.mu.Lock()
	v.State = api.SandboxDeleting
	if m.alive(v) {
		m.halt(v, true)
	}
	deleteTap(v.Tap, v.IP, v.MAC)
	v.mu.Unlock()
	m.mu.Lock()
	delete(m.vms, id)
	m.mu.Unlock()
	err = os.RemoveAll(m.dir(id))
	if m.onDelete != nil {
		m.onDelete()
	}
	return err
}

func (m *Manager) DiskUseMB() map[string]int {
	m.mu.Lock()
	ids := make([]string, 0, len(m.vms))
	for id := range m.vms {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	use := make(map[string]int, len(ids))
	for _, id := range ids {
		use[id] = allocatedMB(m.dir(id), "disk.qcow2", "disk.raw")
	}
	return use
}

func allocatedMB(dir string, names ...string) int {
	var bytes int64
	for _, name := range names {
		var st syscall.Stat_t
		if syscall.Stat(filepath.Join(dir, name), &st) == nil {
			bytes += st.Blocks * 512
		}
	}
	return int(bytes >> 20)
}
