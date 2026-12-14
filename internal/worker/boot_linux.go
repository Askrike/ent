package worker

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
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
	if err := shareReadOnly(path); err != nil {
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

const (
	kernelDiskName   = "kernel.raw"
	kernelDiskSerial = "batkernel"
	kernelDiskHeader = 4096
	kernelDiskMax    = 128 << 20
	kernelDiskMagic  = "BATKERNEL1"
)

const exportKernelScript = `#!/bin/sh
set -eu
disk=/dev/disk/by-id/virtio-` + kernelDiskSerial + `
kernel=$(readlink -f /boot/vmlinuz)
if [ ! -b "$disk" ] || [ ! -f "$kernel" ]; then
  echo "BAT_KERNEL_SKIPPED disk=$disk kernel=$kernel"
  exit 0
fi
size=$(stat -c %s "$kernel")
sum=$(sha256sum "$kernel" | cut -d' ' -f1)
printf '` + kernelDiskMagic + ` %s %s\n' "$size" "$sum" | dd of="$disk" bs=` + "4096" + ` count=1 conv=sync status=none
dd if="$kernel" of="$disk" bs=4096 seek=1 status=none
sync
echo "BAT_KERNEL_EXPORTED $kernel $size"
`

func kernelDiskArg(dir string) string {
	return "path=" + filepath.Join(dir, kernelDiskName) + ",image_type=raw,serial=" + kernelDiskSerial
}

func createKernelDisk(path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if err := f.Truncate(kernelDiskHeader + kernelDiskMax); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func parseKernelHeader(hdr []byte) (int64, string, error) {
	end := bytes.IndexByte(hdr, '\n')
	if end < 0 {
		return 0, "", errors.New("the builder did not export a kernel")
	}
	fields := strings.Fields(string(hdr[:end]))
	if len(fields) != 3 || fields[0] != kernelDiskMagic {
		return 0, "", errors.New("the builder did not export a kernel")
	}
	size, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || size <= 0 || size > kernelDiskMax {
		return 0, "", fmt.Errorf("exported kernel has an invalid size %q", fields[1])
	}
	if sum, err := hex.DecodeString(fields[2]); err != nil || len(sum) != sha256.Size {
		return 0, "", errors.New("exported kernel has an invalid checksum")
	}
	return size, fields[2], nil
}

func readKernelDisk(src, dst string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	hdr := make([]byte, kernelDiskHeader)
	if _, err := io.ReadFull(f, hdr); err != nil {
		return err
	}
	size, want, err := parseKernelHeader(hdr)
	if err != nil {
		return err
	}
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), io.NewSectionReader(f, kernelDiskHeader, size))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if n != size {
		return fmt.Errorf("exported kernel is truncated: %d of %d bytes", n, size)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return errors.New("exported kernel does not match its checksum")
	}
	if err := shareReadOnly(tmp); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}
