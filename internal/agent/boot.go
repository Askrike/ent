package agent

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/anforsm/bat.dev/internal/metadata"
)

const networkUnit = "/run/systemd/network/10-bat.network"

type BootParams struct {
	Address  string
	Gateway  string
	DNS      []string
	Hostname string
	Instance string
}

const instanceFile = "/var/lib/bat/instance"

func ParseBootParams(cmdline string) (BootParams, error) {
	var p BootParams
	for _, field := range strings.Fields(cmdline) {
		key, value, ok := strings.Cut(field, "=")
		if !ok {
			continue
		}
		switch key {
		case "bat.ip":
			p.Address = value
		case "bat.gw":
			p.Gateway = value
		case "bat.dns":
			p.DNS = strings.Split(value, ",")
		case "bat.hostname":
			p.Hostname = value
		case "bat.instance":
			p.Instance = value
		}
	}
	if p.Address == "" {
		return p, errors.New("bat.ip is missing from the kernel command line")
	}
	if _, _, err := net.ParseCIDR(p.Address); err != nil {
		return p, fmt.Errorf("bat.ip: %w", err)
	}
	if p.Gateway != "" && net.ParseIP(p.Gateway) == nil {
		return p, fmt.Errorf("bat.gw: invalid address %q", p.Gateway)
	}
	return p, nil
}

func (p BootParams) NetworkUnit() string {
	var b strings.Builder
	b.WriteString("[Match]\nName=eth0\n\n[Network]\n")
	fmt.Fprintf(&b, "Address=%s\n", p.Address)
	if p.Gateway != "" {
		fmt.Fprintf(&b, "Gateway=%s\n", p.Gateway)
	}
	for _, d := range p.DNS {
		if net.ParseIP(d) != nil {
			fmt.Fprintf(&b, "DNS=%s\n", d)
		}
	}
	b.WriteString("LinkLocalAddressing=no\nIPv6AcceptRA=no\n")
	return b.String()
}

func Init() error {
	raw, err := os.ReadFile("/proc/cmdline")
	if err != nil {
		return err
	}
	p, err := ParseBootParams(string(raw))
	if err != nil {
		return err
	}
	LinkAgentCommands()
	if err := os.MkdirAll(filepath.Dir(networkUnit), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(networkUnit, []byte(p.NetworkUnit()), 0o644); err != nil {
		return err
	}
	if p.Hostname != "" {
		if err := setHostname(p.Hostname); err != nil {
			return err
		}
		releaseChromeLocksFromOtherHosts("/", p.Hostname)
	}
	if p.Instance != "" {
		return takeOverIdentity("/", p.Instance)
	}
	return nil
}

const agentBinary = "/usr/local/bin/bat-agent"

var agentCommands = []string{"/usr/local/bin/expose", "/usr/local/bin/share", "/usr/local/bin/bat-android"}

func LinkAgentCommands() {
	for _, link := range agentCommands {
		if target, err := os.Readlink(link); err == nil && target == agentBinary {
			continue
		}
		os.Remove(link)
		os.Symlink(agentBinary, link)
	}
}

func takeOverIdentity(root, instance string) error {
	file := filepath.Join(root, instanceFile)
	if cur, _ := os.ReadFile(file); strings.TrimSpace(string(cur)) == instance {
		return nil
	}
	for _, pattern := range []string{"etc/ssh/ssh_host_*", "home/*/.config/*/Singleton*", "home/*/.claude/sessions/*.json"} {
		stale, _ := filepath.Glob(filepath.Join(root, pattern))
		for _, f := range stale {
			os.Remove(f)
		}
	}
	os.Remove(filepath.Join(root, "var/lib/dbus/machine-id"))
	os.Remove(filepath.Join(root, "etc/machine-id"))
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(root, "etc/machine-id"), []byte(hex.EncodeToString(id)+"\n"), 0o444); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return os.WriteFile(file, []byte(instance+"\n"), 0o644)
}

func followSandboxName(name string) error {
	if name == "" {
		return nil
	}
	previous, err := os.Hostname()
	if err == nil && previous == name {
		return nil
	}
	if err := setHostname(name); err != nil {
		return err
	}
	moveChromeLocksToHost("/", previous, name)
	return nil
}

const chromeLockPattern = "home/*/.config/*/SingletonLock"

func chromeLockOwner(lock string) (host, pid string, ok bool) {
	target, err := os.Readlink(lock)
	if err != nil {
		return "", "", false
	}
	i := strings.LastIndex(target, "-")
	if i <= 0 {
		return "", "", false
	}
	return target[:i], target[i+1:], true
}

func moveChromeLocksToHost(root, from, to string) {
	if from == "" {
		return
	}
	locks, _ := filepath.Glob(filepath.Join(root, chromeLockPattern))
	for _, lock := range locks {
		host, pid, ok := chromeLockOwner(lock)
		if !ok || host != from {
			continue
		}
		var uid, gid = -1, -1
		if fi, err := os.Lstat(lock); err == nil {
			if st, ok := fi.Sys().(*syscall.Stat_t); ok {
				uid, gid = int(st.Uid), int(st.Gid)
			}
		}
		tmp := lock + ".bat-rename"
		os.Remove(tmp)
		if os.Symlink(to+"-"+pid, tmp) != nil {
			continue
		}
		os.Lchown(tmp, uid, gid)
		if os.Rename(tmp, lock) != nil {
			os.Remove(tmp)
		}
	}
}

func releaseChromeLocksFromOtherHosts(root, host string) {
	locks, _ := filepath.Glob(filepath.Join(root, chromeLockPattern))
	for _, lock := range locks {
		owner, _, ok := chromeLockOwner(lock)
		if !ok || owner == host {
			continue
		}
		dir := filepath.Dir(lock)
		for _, name := range []string{"SingletonLock", "SingletonCookie", "SingletonSocket"} {
			os.Remove(filepath.Join(dir, name))
		}
	}
}

func setHostname(name string) error {
	if err := os.WriteFile("/proc/sys/kernel/hostname", []byte(name), 0o644); err != nil {
		return err
	}
	if cur, _ := os.ReadFile("/etc/hostname"); strings.TrimSpace(string(cur)) != name {
		if err := os.WriteFile("/etc/hostname", []byte(name+"\n"), 0o644); err != nil {
			return err
		}
	}
	hosts, _ := os.ReadFile("/etc/hosts")
	updated := hostsWithName(hosts, name)
	if !bytes.Equal(hosts, updated) {
		return os.WriteFile("/etc/hosts", updated, 0o644)
	}
	return nil
}

func hostsWithName(hosts []byte, name string) []byte {
	want := "127.0.1.1 " + name
	var lines []string
	inserted := false
	for _, line := range strings.Split(strings.TrimRight(string(hosts), "\n"), "\n") {
		if strings.HasPrefix(line, "127.0.1.1") || line == "" && len(lines) == 0 {
			continue
		}
		lines = append(lines, line)
		if !inserted && strings.HasPrefix(line, "127.0.0.1") {
			lines = append(lines, want)
			inserted = true
		}
	}
	if !inserted {
		lines = append([]string{"127.0.0.1 localhost", want}, lines...)
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

func EnsureSSHHostKeys() {
	if _, err := os.Stat("/etc/ssh/ssh_host_ed25519_key"); err == nil {
		return
	}
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		return
	}
	exec.Command("ssh-keygen", "-A").Run()
}

func WaitForNetwork(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := metadata.Gateway(); err == nil {
			if c, err := net.DialTimeout("tcp", "github.com:443", 3*time.Second); err == nil {
				c.Close()
				return true
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	return false
}
