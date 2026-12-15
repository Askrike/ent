package worker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkerUnitIsHardenedButKeepsVMsAlive(t *testing.T) {
	unit := workerUnit("/usr/local/bin/ent", "/var/lib/ent")
	for _, want := range []string{
		"ExecStart=/usr/local/bin/ent worker run --data /var/lib/ent\n",
		"KillMode=process\n",
		"ExecStartPre=+/bin/sh -c 'echo 1 > /proc/sys/net/ipv4/ip_forward; : >> /run/xtables.lock'\n",
		"OOMScoreAdjust=-900\n",
		"NoNewPrivileges=yes\n",
		"ProtectSystem=strict\n",
		"ReadWritePaths=/var/lib/ent\n",
		"ProtectHome=yes\n",
		"PrivateTmp=yes\n",
		"ProtectKernelTunables=yes\n",
		"ProtectKernelModules=yes\n",
		"ProtectControlGroups=yes\n",
		"RestrictSUIDSGID=yes\n",
		"LockPersonality=yes\n",
		"SystemCallArchitectures=native\n",
		"DevicePolicy=closed\n",
		"DeviceAllow=/dev/kvm rw\n",
		"DeviceAllow=/dev/net/tun rw\n",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit misses %q", strings.TrimSpace(want))
		}
	}
	var caps string
	for _, line := range strings.Split(unit, "\n") {
		if v, ok := strings.CutPrefix(line, "CapabilityBoundingSet="); ok {
			caps = v
		}
	}
	for _, forbidden := range []string{"CAP_SYS_ADMIN", "CAP_SYS_MODULE", "CAP_SYS_PTRACE", "CAP_SETUID", "CAP_SYS_RAWIO"} {
		if strings.Contains(caps, forbidden) {
			t.Errorf("worker keeps %s", forbidden)
		}
	}
	if !strings.Contains(caps, "CAP_NET_ADMIN") || !strings.Contains(caps, "CAP_KILL") || !strings.Contains(caps, "CAP_CHOWN") {
		t.Errorf("worker lost a capability it needs: %s", caps)
	}
	if !strings.Contains(workerUnit("/usr/local/bin/ent", "/home/me/ent"), "ProtectHome=read-only\n") {
		t.Error("a data dir under /home would be hidden from the worker")
	}
}

func TestInstalledFilesEnableForwardingAndSlice(t *testing.T) {
	files := installedFiles("/usr/local/bin/ent", "/var/lib/ent")
	if files[sysctlPath] != "net.ipv4.ip_forward = 1\n" {
		t.Errorf("sysctl %q", files[sysctlPath])
	}
	if !strings.Contains(files[vmSliceUnitPath], "[Slice]\nCPUWeight=50\n") {
		t.Errorf("slice %q", files[vmSliceUnitPath])
	}
	if files[systemdUnitPath] != workerUnit("/usr/local/bin/ent", "/var/lib/ent") {
		t.Error("unit differs")
	}
}

func TestUnitManagedElsewhereWhenItIsASymlink(t *testing.T) {
	dir := t.TempDir()
	owned := filepath.Join(dir, "ent-worker.service")
	if err := os.WriteFile(owned, []byte("[Unit]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if unitManagedElsewhere(owned) {
		t.Error("a unit the installer wrote counts as managed elsewhere")
	}
	linked := filepath.Join(dir, "linked.service")
	if err := os.Symlink(owned, linked); err != nil {
		t.Fatal(err)
	}
	if !unitManagedElsewhere(linked) {
		t.Error("a symlinked unit, as NixOS installs it, would be rewritten by the worker")
	}
	if unitManagedElsewhere(filepath.Join(dir, "missing.service")) {
		t.Error("a missing unit counts as managed elsewhere")
	}
}

func TestWriteUnitsWritesServiceAndSlice(t *testing.T) {
	dir := t.TempDir()
	if err := WriteUnits("/var/lib/ent", dir); err != nil {
		t.Fatal(err)
	}
	service, err := os.ReadFile(filepath.Join(dir, "ent-worker.service"))
	if err != nil || !strings.Contains(string(service), "worker run --data /var/lib/ent\n") {
		t.Errorf("service %q %v", service, err)
	}
	slice, err := os.ReadFile(filepath.Join(dir, vmSlice))
	if err != nil || !strings.Contains(string(slice), "[Slice]\n") {
		t.Errorf("slice %q %v", slice, err)
	}
}
