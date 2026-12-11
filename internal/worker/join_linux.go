package worker

import (
	"context"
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

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/client"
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

func downloadFile(ctx context.Context, url, dst string, mode os.FileMode) error {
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
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

func EnsureHostDeps(ctx context.Context, p Paths) error {
	versionFile := filepath.Join(p.Bin(), ".cloud-hypervisor-version")
	current, _ := os.ReadFile(versionFile)
	if _, err := os.Stat(p.Hypervisor()); err != nil || strings.TrimSpace(string(current)) != CloudHypervisorVer {
		fmt.Fprintf(os.Stderr, "downloading cloud-hypervisor %s\n", CloudHypervisorVer)
		if err := downloadFile(ctx, hypervisorURL(), p.Hypervisor(), 0o755); err != nil {
			return fmt.Errorf("download cloud-hypervisor: %w", err)
		}
		os.WriteFile(versionFile, []byte(CloudHypervisorVer), 0o644)
	}
	if _, err := os.Stat(p.Firmware()); err != nil {
		fmt.Fprintln(os.Stderr, "downloading UEFI firmware")
		if err := downloadFile(ctx, firmwareURL(), p.Firmware(), 0o644); err != nil {
			return fmt.Errorf("download firmware: %w", err)
		}
	}
	for _, bin := range []string{"qemu-img", "ip", "nft", "cp"} {
		if _, err := exec.LookPath(bin); err != nil {
			return fmt.Errorf("%s is required on the worker host (install qemu-utils, iproute2 and nftables)", bin)
		}
	}
	return nil
}

type JoinOptions struct {
	URL    string
	Token  string
	Name   string
	Group  string
	Root   string
	Subnet string
	NoUnit bool
}

func Join(ctx context.Context, opts JoinOptions) error {
	if os.Geteuid() != 0 {
		return errors.New("bat worker join must run as root")
	}
	p := Paths{Root: opts.Root}
	if _, err := os.Stat(p.Config()); err == nil {
		return fmt.Errorf("this server is already registered (%s exists); run 'bat worker leave' first to re-register", p.Config())
	}
	opts.URL = strings.TrimRight(opts.URL, "/")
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
	cfg := Config{URL: opts.URL, NodeID: resp.NodeID, NodeToken: resp.NodeToken, Name: resp.Name, Subnet: subnet}
	if err := SaveConfig(p, cfg); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "registered as %q (%s)\n", resp.Name, resp.NodeID)
	if opts.NoUnit {
		return nil
	}
	return InstallUnit(opts.Root)
}

func InstallUnit(root string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, _ = filepath.EvalSymlinks(exe)
	unit := fmt.Sprintf(`[Unit]
Description=båt worker
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=%s worker run --data %s
Restart=always
RestartSec=3
KillMode=process
LimitNOFILE=1048576
TasksMax=infinity

[Install]
WantedBy=multi-user.target
`, exe, root)
	if err := os.WriteFile(systemdUnitPath, []byte(unit), 0o644); err != nil {
		return err
	}
	if err := run("systemctl", "daemon-reload"); err != nil {
		return err
	}
	if err := run("systemctl", "enable", "--now", "bat-worker.service"); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "bat-worker service installed and started")
	return nil
}

func Leave(ctx context.Context, root string, purge bool) error {
	if os.Geteuid() != 0 {
		return errors.New("must run as root")
	}
	exec.Command("systemctl", "disable", "--now", "bat-worker.service").Run()
	os.Remove(systemdUnitPath)
	exec.Command("systemctl", "daemon-reload").Run()
	p := Paths{Root: root}
	m := NewManager(p, Network{}, nil)
	m.Load()
	for _, ws := range m.List() {
		m.Delete(ctx, ws.ID)
	}
	os.Remove(p.Config())
	exec.Command("ip", "link", "del", BridgeName).Run()
	exec.Command("nft", "delete", "table", "inet", "bat").Run()
	exec.Command("nft", "delete", "table", "ip", "batnat").Run()
	exec.Command("nft", "delete", "table", "bridge", "bat_guard").Run()
	if purge {
		return os.RemoveAll(root)
	}
	return nil
}
