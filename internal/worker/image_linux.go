package worker

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Askrike/ent/internal/api"
)

//go:embed image/provision.sh
var provisionScript string

func ImageVersion() string {
	sum := sha256.Sum256([]byte(provisionScript))
	return hex.EncodeToString(sum[:6])
}

type ImageBuilder struct {
	paths  Paths
	net    Network
	notify func(api.ImageStatus)
	inUse  func() map[string]bool
	mu     sync.Mutex
	status api.ImageStatus
	busy   bool
}

type imageMeta struct {
	Version string    `json:"version"`
	BuiltAt time.Time `json:"builtAt"`
}

func NewImageBuilder(p Paths, n Network, notify func(api.ImageStatus)) *ImageBuilder {
	b := &ImageBuilder{paths: p, net: n, notify: notify}
	b.status = b.diskStatus()
	return b
}

func (b *ImageBuilder) diskStatus() api.ImageStatus {
	if _, err := os.Stat(b.paths.BaseImage()); err != nil {
		return api.ImageStatus{State: api.ImageMissing}
	}
	st := api.ImageStatus{State: api.ImageReady, Progress: 100}
	var meta imageMeta
	if raw, err := os.ReadFile(b.paths.BaseImageMeta()); err == nil && json.Unmarshal(raw, &meta) == nil {
		t := meta.BuiltAt
		st.BuiltAt = &t
		st.Version = meta.Version
	}
	return st
}

func (b *ImageBuilder) Status() api.ImageStatus {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.status
}

func (b *ImageBuilder) set(st api.ImageStatus) {
	b.mu.Lock()
	b.status = st
	b.mu.Unlock()
	if b.notify != nil {
		b.notify(st)
	}
}

func (b *ImageBuilder) progress(step string, pct int) {
	b.set(api.ImageStatus{State: api.ImageBuilding, Step: step, Progress: pct})
}

func (b *ImageBuilder) Ensure(ctx context.Context) {
	st := b.Status()
	if st.State == api.ImageReady && (st.Version == ImageVersion() || os.Getenv("BAT_AUTO_REBUILD_IMAGE") == "0") {
		return
	}
	b.Rebuild(ctx)
}

func (b *ImageBuilder) Rebuild(ctx context.Context) bool {
	b.mu.Lock()
	if b.busy {
		b.mu.Unlock()
		return false
	}
	b.busy = true
	b.mu.Unlock()
	go func() {
		defer func() {
			b.mu.Lock()
			b.busy = false
			b.mu.Unlock()
		}()
		if err := b.build(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "image build failed: %v\n", err)
			prev := b.diskStatus()
			if prev.State == api.ImageReady {
				prev.Error = "rebuild failed: " + err.Error()
				b.set(prev)
				return
			}
			b.set(api.ImageStatus{State: api.ImageError, Error: err.Error()})
		}
	}()
	return true
}

func cloudImageURL() string {
	arch := runtime.GOARCH
	if v := os.Getenv("BAT_CLOUD_IMAGE_URL"); v != "" {
		return v
	}
	return fmt.Sprintf("https://cloud-images.ubuntu.com/noble/current/noble-server-cloudimg-%s.img", arch)
}

func (b *ImageBuilder) build(ctx context.Context) error {
	cacheDir := filepath.Join(b.paths.Images(), "cache")
	buildDir := filepath.Join(b.paths.Images(), "build")
	stopUnit(builderUnit)
	killProcessesUsing(buildDir)
	os.RemoveAll(buildDir)
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(buildDir, 0o700); err != nil {
		return err
	}
	cloudImg := filepath.Join(cacheDir, "noble-"+runtime.GOARCH+".img")
	if st, err := os.Stat(cloudImg); err != nil || time.Since(st.ModTime()) > 14*24*time.Hour {
		if err := b.download(ctx, cloudImageURL(), cloudImg); err != nil {
			return fmt.Errorf("download Ubuntu cloud image: %w", err)
		}
	}
	b.progress("Converting disk image", 12)
	disk := filepath.Join(buildDir, "disk.raw")
	if out, err := exec.CommandContext(ctx, "qemu-img", "convert", "-f", "qcow2", "-O", "raw", cloudImg, disk).CombinedOutput(); err != nil {
		return fmt.Errorf("qemu-img convert: %v: %s", err, strings.TrimSpace(string(out)))
	}
	if err := growFile(disk, ImageBaseSizeGB<<30); err != nil {
		return err
	}
	kernelDisk := filepath.Join(buildDir, kernelDiskName)
	if err := createKernelDisk(kernelDisk); err != nil {
		return err
	}
	b.progress("Booting builder VM", 15)
	if err := b.provision(ctx, buildDir); err != nil {
		return err
	}
	b.progress("Saving image", 99)
	versioned := filepath.Join(b.paths.Images(), fmt.Sprintf("base-%d.raw", time.Now().Unix()))
	if err := readKernelDisk(kernelDisk, KernelFor(versioned)); err != nil {
		fmt.Fprintf(os.Stderr, "could not read the kernel the builder exported, sandboxes will boot through firmware: %v\n", err)
		os.Remove(KernelFor(versioned))
	}
	if err := shareReadOnly(disk); err != nil {
		return err
	}
	if err := os.Rename(disk, versioned); err != nil {
		return err
	}
	if err := swapSymlink(filepath.Base(versioned), b.paths.BaseImage()); err != nil {
		return err
	}
	meta, _ := json.Marshal(imageMeta{Version: ImageVersion(), BuiltAt: time.Now().UTC()})
	os.WriteFile(b.paths.BaseImageMeta(), meta, 0o600)
	os.RemoveAll(buildDir)
	b.set(b.diskStatus())
	if b.inUse != nil {
		b.GC(b.inUse())
	}
	return nil
}

func swapSymlink(target, link string) error {
	tmp := link + ".new"
	os.Remove(tmp)
	if err := os.Symlink(target, tmp); err != nil {
		return err
	}
	return os.Rename(tmp, link)
}

func (b *ImageBuilder) MigrateLegacy() error {
	st, err := os.Lstat(b.paths.BaseImage())
	if err != nil || st.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	versioned := filepath.Join(b.paths.Images(), fmt.Sprintf("base-%d.raw", st.ModTime().Unix()))
	if err := os.Rename(b.paths.BaseImage(), versioned); err != nil {
		return err
	}
	return swapSymlink(filepath.Base(versioned), b.paths.BaseImage())
}

func (b *ImageBuilder) GC(inUse map[string]bool) {
	current, _ := filepath.EvalSymlinks(b.paths.BaseImage())
	matches, _ := filepath.Glob(filepath.Join(b.paths.Images(), "base-*.raw"))
	for _, f := range matches {
		if f == current || inUse[f] {
			continue
		}
		os.Remove(f)
		os.Remove(KernelFor(f))
	}
	kernels, _ := filepath.Glob(filepath.Join(b.paths.Images(), "base-*.vmlinuz"))
	for _, k := range kernels {
		if !fileExists(strings.TrimSuffix(k, ".vmlinuz") + ".raw") {
			os.Remove(k)
		}
	}
}

func (b *ImageBuilder) download(ctx context.Context, url, dst string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	tmp := dst + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	total := resp.ContentLength
	var done int64
	buf := make([]byte, 1<<20)
	last := time.Time{}
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				return werr
			}
			done += int64(n)
			if total > 0 && time.Since(last) > time.Second {
				last = time.Now()
				b.progress(fmt.Sprintf("Downloading Ubuntu 24.04 (%d/%d MB)", done>>20, total>>20), int(done*10/total))
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			return rerr
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

var (
	stepRe = regexp.MustCompile(`BAT_STEP (\d+)/(\d+) (.+)`)
	ansiRe = regexp.MustCompile("\x1b\\[[0-9;?]*[a-zA-Z]")
)

func (b *ImageBuilder) provision(ctx context.Context, dir string) error {
	userData := "#cloud-config\nhostname: bat-image\nwrite_files:\n  - path: /var/lib/bat-build/provision.sh\n    permissions: '0755'\n    encoding: b64\n    content: " +
		base64.StdEncoding.EncodeToString([]byte(provisionScript)) +
		"\n  - path: /var/lib/bat-build/export-kernel.sh\n    permissions: '0755'\n    encoding: b64\n    content: " +
		base64.StdEncoding.EncodeToString([]byte(exportKernelScript)) +
		"\nruncmd:\n  - [bash, -c, \"if /var/lib/bat-build/provision.sh > /var/log/bat-build.log 2>&1; then /var/lib/bat-build/export-kernel.sh > /dev/ttyS0 2>&1; echo BAT_PROVISION_OK > /dev/ttyS0; else { echo BAT_LOG_BEGIN; tail -n 60 /var/log/bat-build.log; echo BAT_PROVISION_FAILED; } > /dev/ttyS0; fi; sync; poweroff\"]\n"
	ip := b.net.Nth(b.net.Size() - 3)
	mac := macAddress("builder")
	network := fmt.Sprintf("version: 2\nethernets:\n  primary:\n    match:\n      macaddress: \"%s\"\n    set-name: eth0\n    addresses: [%s/%d]\n    routes:\n      - to: default\n        via: %s\n    nameservers:\n      addresses: [1.1.1.1, 8.8.8.8]\n", mac, ip, b.net.Prefix, b.net.Gateway)
	if err := WriteSeedISO(filepath.Join(dir, "seed.iso"), "cidata", []SeedFile{
		{Name: "meta-data", Content: []byte("instance-id: bat-builder-" + strconv.FormatInt(time.Now().Unix(), 10) + "\nlocal-hostname: bat-image\n")},
		{Name: "user-data", Content: []byte(userData)},
		{Name: "network-config", Content: []byte(network)},
	}); err != nil {
		return err
	}
	cpus := runtime.NumCPU()
	if cpus > 8 {
		cpus = 8
	}
	total, _ := memInfo()
	mem := 6144
	if total/1024/2 < mem {
		mem = total / 1024 / 2
	}
	v := &VM{ID: "builder", Name: "bat-image", CPUs: cpus, MemoryMB: mem, IP: ip.String(), MAC: mac, Tap: tapName("builder"), Disk: "disk.raw"}
	if err := prepareVMMDir(dir, vmmBuilderUID, "disk.raw", kernelDiskName); err != nil {
		return err
	}
	if err := createTap(v.Tap, v.IP, v.MAC, vmmBuilderUID); err != nil {
		return err
	}
	defer deleteTap(v.Tap, v.IP, v.MAC)
	pid, err := startVMM(b.paths, vmmSpec{
		Unit: builderUnit, Title: "ent image builder", Dir: dir, UID: vmmBuilderUID, CPUs: cpus, MemoryMB: mem,
		Args: hypervisorArgs(b.paths, dir, v, "", []string{kernelDiskArg(dir)}, landlockABI() >= landlockMinABI),
	})
	if err != nil {
		return err
	}
	defer stopUnit(builderUnit)
	var mu sync.Mutex
	var tail []string
	ok, failed := false, false
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		drainSerial(dir, pid, func(line string) {
			line = ansiRe.ReplaceAllString(strings.TrimRight(line, "\r"), "")
			mu.Lock()
			defer mu.Unlock()
			tail = append(tail, line)
			if len(tail) > 60 {
				tail = tail[1:]
			}
			if m := stepRe.FindStringSubmatch(line); m != nil {
				n, _ := strconv.Atoi(m[1])
				t, _ := strconv.Atoi(m[2])
				if t > 0 {
					b.progress(m[3], 15+n*83/t)
				}
			}
			switch {
			case strings.Contains(line, "BAT_PROVISION_OK"):
				ok = true
			case strings.Contains(line, "BAT_LOG_BEGIN"):
				tail = nil
			case strings.Contains(line, "BAT_PROVISION_FAILED"):
				failed = true
			}
		})
	}()
	result := func() (bool, bool, string) {
		mu.Lock()
		defer mu.Unlock()
		return ok, failed, strings.Join(tail, "\n")
	}
	deadline := time.Now().Add(90 * time.Minute)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, failed, log := result(); failed {
			return fmt.Errorf("provisioning failed:\n%s", log)
		}
		if !pidAlive(pid, dir) {
			select {
			case <-drained:
			case <-time.After(10 * time.Second):
			}
			ok, failed, log := result()
			if failed {
				return fmt.Errorf("provisioning failed:\n%s", log)
			}
			if ok {
				return nil
			}
			return fmt.Errorf("builder VM stopped before provisioning finished:\n%s", log)
		}
		time.Sleep(2 * time.Second)
	}
	return errors.New("image build timed out after 90 minutes")
}

func processRunning(pid int) bool {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	fields := strings.Fields(string(b))
	return len(fields) > 2 && fields[2] != "Z"
}

func killProcessesUsing(dir string) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return
	}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		cmdline, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
		if err == nil && strings.Contains(string(cmdline), dir) {
			syscall.Kill(pid, syscall.SIGKILL)
		}
	}
	time.Sleep(500 * time.Millisecond)
}
