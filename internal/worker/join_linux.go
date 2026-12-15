package worker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/client"
)

func hypervisorURL() string {
	asset := "cloud-hypervisor-static"
	if runtime.GOARCH == "arm64" {
		asset = "cloud-hypervisor-static-aarch64"
	}
	return fmt.Sprintf("https://github.com/cloud-hypervisor/cloud-hypervisor/releases/download/%s/%s", CloudHypervisorVer, asset)
}

func firmwareURL() string {
	asset := "CLOUDHV.fd"
	if runtime.GOARCH == "arm64" {
		asset = "CLOUDHV_EFI.fd"
	}
	return fmt.Sprintf("https://github.com/cloud-hypervisor/edk2/releases/download/%s/%s", FirmwareTag, asset)
}

func pinnedSHA256(table map[string]map[string]string, version, arch string) (string, error) {
	sum := table[version][arch]
	if !validSHA256(sum) {
		return "", fmt.Errorf("no pinned sha256 for %s on %s", version, arch)
	}
	return sum, nil
}

func downloadFile(ctx context.Context, url, dst string, mode os.FileMode, wantSHA256 string) error {
	if !validSHA256(wantSHA256) {
		return fmt.Errorf("refusing to download %s without a sha256 to check", url)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: 10 * time.Minute}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	tmp := dst + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(f, h), resp.Body); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := checkSHA256(hex.EncodeToString(h.Sum(nil)), wantSHA256); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("%s: %w", url, err)
	}
	return os.Rename(tmp, dst)
}

func ensurePinnedFile(ctx context.Context, what, url, dst string, mode os.FileMode, wantSHA256 string) error {
	if have, err := sha256File(dst); err == nil && checkSHA256(have, wantSHA256) == nil {
		return nil
	}
	fmt.Fprintf(os.Stderr, "downloading %s\n", what)
	if err := downloadFile(ctx, url, dst, mode, wantSHA256); err != nil {
		return fmt.Errorf("download %s: %w", what, err)
	}
	return nil
}

func EnsureHostDeps(ctx context.Context, p Paths) error {
	hvSum, err := pinnedSHA256(cloudHypervisorSHA256, CloudHypervisorVer, runtime.GOARCH)
	if err != nil {
		return err
	}
	fwSum, err := pinnedSHA256(firmwareSHA256, FirmwareTag, runtime.GOARCH)
	if err != nil {
		return err
	}
	if err := ensurePinnedFile(ctx, "cloud-hypervisor "+CloudHypervisorVer, hypervisorURL(), p.Hypervisor(), 0o755, hvSum); err != nil {
		return err
	}
	if err := ensurePinnedFile(ctx, "UEFI firmware "+FirmwareTag, firmwareURL(), p.Firmware(), 0o644, fwSum); err != nil {
		return err
	}
	for _, bin := range []string{"qemu-img", "ip", "nft", "cp", "systemd-run", "systemctl", "setpriv"} {
		if _, err := exec.LookPath(bin); err != nil {
			return fmt.Errorf("%s is required on the worker host (install qemu-utils, iproute2, nftables, util-linux and systemd)", bin)
		}
	}
	return nil
}

type JoinOptions struct {
	URL          string
	Token        string
	Name         string
	Group        string
	Root         string
	Subnet       string
	NoUnit       bool
	InsecureHTTP bool
}

func Join(ctx context.Context, opts JoinOptions) error {
	if os.Geteuid() != 0 {
		return errors.New("ent worker join must run as root")
	}
	p := Paths{Root: opts.Root}
	if _, err := os.Stat(p.Config()); err == nil {
		return fmt.Errorf("this server is already registered (%s exists); run 'ent worker leave' first to re-register", p.Config())
	}
	opts.URL = strings.TrimRight(opts.URL, "/")
	if err := CheckControlPlaneURL(opts.URL, opts.InsecureHTTP); err != nil {
		return err
	}
	if err := os.MkdirAll(p.Root, 0o700); err != nil {
		return err
	}
	if err := EnsureHostDeps(ctx, p); err != nil {
		return err
	}
	info := nodeInfo(p)
	if !info.KVM {
		return errors.New("/dev/kvm is not usable on this server; enable hardware virtualization first")
	}
	var resp api.RegisterResponse
	if err := client.Public(ctx, opts.URL, http.MethodPost, "/api/v1/workers/register", api.RegisterRequest{Token: opts.Token, Name: opts.Name, Group: opts.Group, Info: info}, &resp); err != nil {
		return fmt.Errorf("register with %s: %w", opts.URL, err)
	}
	subnet := opts.Subnet
	if subnet == "" {
		subnet = DefaultSubnet
	}
	if _, err := ParseNetwork(subnet); err != nil {
		return err
	}
	cfg := Config{URL: opts.URL, NodeID: resp.NodeID, NodeToken: resp.NodeToken, Name: resp.Name, Subnet: subnet, InsecureHTTP: opts.InsecureHTTP}
	if err := SaveConfig(p, cfg); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "registered as %q (%s)\n", resp.Name, resp.NodeID)
	if opts.NoUnit {
		return nil
	}
	return InstallUnit(opts.Root)
}

const (
	vmSliceUnitPath = "/etc/systemd/system/" + vmSlice
	sysctlPath      = "/etc/sysctl.d/99-ent-worker.conf"
	sysctlContent   = "net.ipv4.ip_forward = 1\n"
)

func workerUnit(exe, root string) string {
	return fmt.Sprintf(`[Unit]
Description=ent worker
After=network-online.target
Wants=network-online.target

[Service]
ExecStartPre=+/bin/sh -c 'echo 1 > /proc/sys/net/ipv4/ip_forward; : >> /run/xtables.lock'
ExecStart=%[1]s worker run --data %[2]s
Restart=always
RestartSec=3
KillMode=process
LimitNOFILE=1048576
TasksMax=infinity
OOMScoreAdjust=-900
NoNewPrivileges=yes
CapabilityBoundingSet=CAP_NET_ADMIN CAP_NET_RAW CAP_CHOWN CAP_FOWNER CAP_DAC_OVERRIDE CAP_DAC_READ_SEARCH CAP_KILL
AmbientCapabilities=
ProtectSystem=strict
ReadWritePaths=%[2]s
ReadWritePaths=-/run/xtables.lock
ProtectHome=%[3]s
PrivateTmp=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
ProtectClock=yes
ProtectHostname=yes
RestrictSUIDSGID=yes
RestrictRealtime=yes
RestrictNamespaces=yes
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK
LockPersonality=yes
MemoryDenyWriteExecute=yes
SystemCallArchitectures=native
DevicePolicy=closed
DeviceAllow=/dev/kvm rw
DeviceAllow=/dev/net/tun rw

[Install]
WantedBy=multi-user.target
`, exe, root, homeProtection(root))
}

func sliceUnit() string {
	return `[Unit]
Description=ent sandboxes
Before=slices.target

[Slice]
CPUWeight=50
`
}

func installedFiles(exe, root string) map[string]string {
	files := map[string]string{
		systemdUnitPath: workerUnit(exe, root),
		vmSliceUnitPath: sliceUnit(),
		sysctlPath:      sysctlContent,
	}
	if st, err := os.Stat(networkdConfigDir); err == nil && st.IsDir() {
		files[networkdUnmanagedPath(networkdConfigDir)] = networkdUnmanagedBridge()
	}
	return files
}

func workerExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

func InstallUnit(root string) error {
	if os.Geteuid() != 0 {
		return errors.New("must run as root")
	}
	if unitManagedElsewhere(systemdUnitPath) {
		if err := run("systemctl", "restart", "ent-worker.service"); err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "ent-worker service is managed by the system configuration; restarted it")
		return nil
	}
	exe, err := workerExecutable()
	if err != nil {
		return err
	}
	for path, content := range installedFiles(exe, root) {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return err
		}
	}
	if err := os.WriteFile(ipForwardPath, []byte("1"), 0o644); err != nil {
		return fmt.Errorf("enable ip forwarding: %w", err)
	}
	if _, err := exec.LookPath("networkctl"); err == nil {
		_ = run("networkctl", "reload")
	}
	if err := run("systemctl", "daemon-reload"); err != nil {
		return err
	}
	if err := run("systemctl", "enable", "ent-worker.service"); err != nil {
		return err
	}
	if err := run("systemctl", "restart", "ent-worker.service"); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "ent-worker service installed and started")
	return nil
}

func WriteUnits(root, dir string) error {
	exe, err := workerExecutable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	units := map[string]string{
		filepath.Base(systemdUnitPath): workerUnit(exe, root),
		vmSlice:                        sliceUnit(),
	}
	for name, content := range units {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func runningAsWorkerService() bool {
	if os.Getenv("INVOCATION_ID") == "" {
		return false
	}
	b, err := os.ReadFile("/proc/self/cgroup")
	return err == nil && strings.Contains(string(b), "/ent-worker.service")
}

func unitFilesOutdated(exe, root string) bool {
	for path, want := range installedFiles(exe, root) {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			return true
		}
	}
	return false
}

func unitManagedElsewhere(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.Mode()&os.ModeSymlink != 0
}

func refreshUnit(root string) {
	if !runningAsWorkerService() || unitManagedElsewhere(systemdUnitPath) {
		return
	}
	exe, err := workerExecutable()
	if err != nil || !unitFilesOutdated(exe, root) {
		return
	}
	fmt.Fprintln(os.Stderr, "the ent-worker service definition is out of date; reinstalling it and restarting")
	exec.Command("systemctl", "reset-failed", "ent-worker-install.service").Run()
	if err := run("systemd-run", "--quiet", "--collect", "--unit=ent-worker-install", exe, "worker", "install-unit", "--data", root); err != nil {
		fmt.Fprintf(os.Stderr, "could not reinstall the service: %v\n", err)
	}
}

func Leave(ctx context.Context, root string, purge bool) error {
	if os.Geteuid() != 0 {
		return errors.New("must run as root")
	}
	exec.Command("systemctl", "disable", "--now", "ent-worker.service").Run()
	os.Remove(systemdUnitPath)
	os.Remove(vmSliceUnitPath)
	os.Remove(sysctlPath)
	os.Remove(networkdUnmanagedPath(networkdConfigDir))
	exec.Command("systemctl", "daemon-reload").Run()
	p := Paths{Root: root}
	m := NewManager(p, Network{}, nil)
	m.Load()
	for _, ws := range m.List() {
		m.Delete(ctx, ws.ID)
	}
	os.Remove(p.Config())
	exec.Command("ip", "link", "del", BridgeName).Run()
	exec.Command("nft", "delete", "table", "inet", "ent").Run()
	exec.Command("nft", "delete", "table", "ip", "entnat").Run()
	exec.Command("nft", "delete", "table", "bridge", "ent_guard").Run()
	if purge {
		return os.RemoveAll(root)
	}
	return nil
}
