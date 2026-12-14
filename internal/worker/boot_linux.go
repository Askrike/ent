package worker

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const BootKernel = "kernel"

var agentISOMu sync.Mutex

func KernelFor(base string) string {
	return strings.TrimSuffix(base, filepath.Ext(base)) + ".vmlinuz"
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func linkOrCopy(src, dst string) error {
	tmp := dst + ".tmp"
	os.Remove(tmp)
	if err := os.Link(src, tmp); err != nil {
		if err := copyFile(src, tmp); err != nil {
			os.Remove(tmp)
			return err
		}
	}
	return os.Rename(tmp, dst)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func (m *Manager) kernelCmdline(v *VM) string {
	params := []string{
		"root=/dev/vda1", "rw", "rootfstype=ext4",
		"console=ttyS0", "quiet", "loglevel=4",
		"net.ifnames=0", "cloud-init=disabled", "plymouth.enable=0",
		fmt.Sprintf("bat.ip=%s/%d", v.IP, m.net.Prefix),
		"bat.gw=" + m.net.Gateway.String(),
		"bat.dns=1.1.1.1,8.8.8.8",
		"bat.hostname=" + v.Name,
	}
	if v.ForkOf != "" {
		params = append(params, "bat.instance="+v.ID)
	}
	return strings.Join(params, " ")
}

func (m *Manager) agentISO() (string, error) {
	agentISOMu.Lock()
	defer agentISOMu.Unlock()
	f, err := os.Open(m.paths.Agent())
	if err != nil {
		return "", fmt.Errorf("bat-agent binary missing: %w", err)
	}
	h := sha256.New()
	_, err = io.Copy(h, f)
	f.Close()
	if err != nil {
		return "", err
	}
	sum := hex.EncodeToString(h.Sum(nil))[:12]
	path := filepath.Join(m.paths.Images(), "agent-"+sum+".iso")
	if fileExists(path) {
		return path, nil
	}
	if err := WriteSeedISO(path, "batagent", []SeedFile{{Name: "bat-agent", Source: m.paths.Agent()}}); err != nil {
		return "", err
	}
	old, _ := filepath.Glob(filepath.Join(m.paths.Images(), "agent-*.iso"))
	for _, o := range old {
		if o != path {
			os.Remove(o)
		}
	}
	return path, nil
}

func ExtractKernel(raw, dst string) error {
	out, err := exec.Command("losetup", "--read-only", "--partscan", "--show", "--find", raw).Output()
	if err != nil {
		return fmt.Errorf("losetup: %w", err)
	}
	loop := strings.TrimSpace(string(out))
	defer exec.Command("losetup", "--detach", loop).Run()
	var parts []string
	for i := 0; i < 50 && len(parts) == 0; i++ {
		parts, _ = filepath.Glob(loop + "p*")
		if len(parts) == 0 {
			time.Sleep(100 * time.Millisecond)
		}
	}
	mnt, err := os.MkdirTemp(filepath.Dir(dst), "kernel-")
	if err != nil {
		return err
	}
	defer os.Remove(mnt)
	for _, part := range parts {
		if exec.Command("mount", "-o", "ro", part, mnt).Run() != nil {
			continue
		}
		found := ""
		for _, candidate := range []string{"vmlinuz", "boot/vmlinuz"} {
			if resolved, err := resolveInside(mnt, candidate); err == nil {
				found = resolved
				break
			}
		}
		var cerr error
		if found != "" {
			cerr = copyFile(found, dst)
		}
		exec.Command("umount", mnt).Run()
		if found != "" {
			return cerr
		}
	}
	return errors.New("no kernel found in the image")
}

func resolveInside(root, rel string) (string, error) {
	path := filepath.Join(root, rel)
	for i := 0; i < 8; i++ {
		st, err := os.Lstat(path)
		if err != nil {
			return "", err
		}
		if st.Mode()&os.ModeSymlink == 0 {
			if !st.Mode().IsRegular() {
				return "", errors.New("not a regular file")
			}
			return path, nil
		}
		target, err := os.Readlink(path)
		if err != nil {
			return "", err
		}
		if filepath.IsAbs(target) {
			path = filepath.Join(root, strings.TrimPrefix(target, "/boot"))
			if !fileExists(path) {
				path = filepath.Join(root, target)
			}
		} else {
			path = filepath.Join(filepath.Dir(path), target)
		}
	}
	return "", errors.New("too many symlinks")
}
