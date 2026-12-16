package worker

import (
	"archive/tar"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
)

const (
	transferManifest = "manifest.json"
	transferKernel   = "vmlinuz"
	transferDisk     = "disk.qcow2"
	exportFile       = "export.qcow2"
	sparseSuffix     = ".sparse"
	layerDiskQcow2   = "disk.qcow2" + sparseSuffix
	layerDiskRaw     = "disk.raw" + sparseSuffix
	layerBase        = "base.raw" + sparseSuffix
	importedBase     = "base-imported-"
)

type transferManifestData struct {
	Boot   string `json:"boot,omitempty"`
	ForkOf string `json:"forkOf,omitempty"`
	DiskGB int    `json:"diskGB"`
	Layers bool   `json:"layers,omitempty"`

	BaseHash string `json:"-"`
}

func writeResult(w io.Writer, payload any, err error) error {
	return agentproto.WriteJSONLine(w, resultMessage(0, payload, err))
}

func (m *Manager) Export(id string, w io.Writer) error {
	return m.export(id, false, w)
}

func (m *Manager) ExportLayers(id string, w io.Writer) error {
	return m.export(id, true, w)
}

func (m *Manager) export(id string, layers bool, w io.Writer) error {
	v, err := m.get(id)
	if err != nil {
		return writeResult(w, nil, err)
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if m.alive(v) {
		return writeResult(w, nil, fmt.Errorf("%s is running; stop it before moving it", v.Name))
	}
	if v.Disk == "" {
		return writeResult(w, nil, fmt.Errorf("%s has no disk", v.Name))
	}
	dir := m.dir(v.ID)
	if layers {
		return m.exportLayers(v, dir, w)
	}
	flat := filepath.Join(dir, exportFile)
	defer os.Remove(flat)
	if out, err := exec.Command("qemu-img", "convert", "-f", diskFormat(v.Disk), "-O", "qcow2", filepath.Join(dir, v.Disk), flat).CombinedOutput(); err != nil {
		return writeResult(w, nil, fmt.Errorf("flatten disk: %v: %s", err, strings.TrimSpace(string(out))))
	}
	if err := writeResult(w, nil, nil); err != nil {
		return err
	}
	manifest, _ := json.Marshal(transferManifestData{Boot: v.Boot, ForkOf: v.ForkOf, DiskGB: v.DiskGB})
	tw := tar.NewWriter(w)
	if err := tw.WriteHeader(&tar.Header{Name: transferManifest, Mode: 0o600, Size: int64(len(manifest))}); err != nil {
		return err
	}
	if _, err := tw.Write(manifest); err != nil {
		return err
	}
	files := []struct{ name, path string }{{transferDisk, flat}}
	if v.Boot == BootKernel {
		files = append([]struct{ name, path string }{{transferKernel, filepath.Join(dir, transferKernel)}}, files...)
	}
	for _, f := range files {
		if err := addTarFile(tw, f.name, f.path); err != nil {
			return err
		}
	}
	return tw.Close()
}

func (m *Manager) exportLayers(v *VM, dir string, w io.Writer) error {
	type layer struct {
		name string
		file *sparseFile
	}
	var layers []layer
	defer func() {
		for _, l := range layers {
			l.file.Close()
		}
	}()
	add := func(name, path string) error {
		f, err := openSparse(path)
		if err != nil {
			return err
		}
		layers = append(layers, layer{name, f})
		return nil
	}
	diskName := layerDiskRaw
	if diskFormat(v.Disk) == "qcow2" {
		diskName = layerDiskQcow2
	}
	err := add(diskName, filepath.Join(dir, v.Disk))
	if err == nil && v.Base != "" && v.Disk == "disk.qcow2" {
		err = add(layerBase, v.Base)
	}
	if err != nil {
		return writeResult(w, nil, fmt.Errorf("read disk: %w", err))
	}
	if err := writeResult(w, nil, nil); err != nil {
		return err
	}
	manifest, _ := json.Marshal(transferManifestData{Boot: v.Boot, ForkOf: v.ForkOf, DiskGB: v.DiskGB, Layers: true})
	tw := tar.NewWriter(w)
	if err := tw.WriteHeader(&tar.Header{Name: transferManifest, Mode: 0o600, Size: int64(len(manifest))}); err != nil {
		return err
	}
	if _, err := tw.Write(manifest); err != nil {
		return err
	}
	if v.Boot == BootKernel {
		if err := addTarFile(tw, transferKernel, filepath.Join(dir, transferKernel)); err != nil {
			return err
		}
	}
	for _, l := range layers {
		if err := tw.WriteHeader(&tar.Header{Name: l.name, Mode: 0o600, Size: l.file.encodedSize()}); err != nil {
			return err
		}
		if _, err := l.file.WriteTo(tw); err != nil {
			return err
		}
	}
	return tw.Close()
}

func addTarFile(tw *tar.Writer, name, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: st.Size()}); err != nil {
		return err
	}
	_, err = io.Copy(tw, f)
	return err
}

func (m *Manager) Import(spec api.SandboxSpec, r io.Reader, w io.Writer) error {
	ws, err := m.importDisk(spec, r)
	return writeResult(w, ws, err)
}

func (m *Manager) importDisk(spec api.SandboxSpec, r io.Reader) (api.WorkerSandbox, error) {
	spec.NoBoot = true
	v, err := m.reserve(spec)
	if err != nil {
		return api.WorkerSandbox{}, err
	}
	dir := m.dir(v.ID)
	fail := func(err error) (api.WorkerSandbox, error) {
		m.release(v.ID)
		os.RemoveAll(dir)
		return api.WorkerSandbox{}, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fail(err)
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	m.setState(v, api.SandboxCreating, "")
	manifest, err := receiveFiles(dir, r)
	if err != nil {
		return fail(err)
	}
	if spec.Restore {
		if err := checkRestored(manifest, spec); err != nil {
			return fail(err)
		}
		manifest.ForkOf = ""
		if err := fitsDisk(receivedDisk(dir), spec.DiskGB); err != nil {
			return fail(err)
		}
	}
	disk, base, err := m.settleLayers(dir, manifest)
	if err != nil {
		return fail(err)
	}
	v.Disk, v.Base, v.Boot = disk, base, manifest.Boot
	v.ForkOf = manifest.ForkOf
	if spec.From != "" {
		v.ForkOf = spec.From
	}
	v.DiskGB = max(v.DiskGB, manifest.DiskGB)
	m.setState(v, api.SandboxStopped, "")
	return v.snapshot(), nil
}

func (m *Manager) settleLayers(dir string, manifest transferManifestData) (string, string, error) {
	if !manifest.Layers {
		return transferDisk, "", checkStandaloneQcow2(filepath.Join(dir, transferDisk))
	}
	if manifest.BaseHash == "" {
		if fileExists(filepath.Join(dir, "disk.raw")) {
			return "disk.raw", "", nil
		}
		return transferDisk, "", checkStandaloneQcow2(filepath.Join(dir, transferDisk))
	}
	overlay := filepath.Join(dir, transferDisk)
	out, err := exec.Command("qemu-img", "info", "--output=json", "-f", "qcow2", "-U", overlay).Output()
	if err != nil {
		return "", "", fmt.Errorf("received disk is not a valid qcow2 image: %w", err)
	}
	if err := checkOverlayInfo(out); err != nil {
		return "", "", err
	}
	base, err := m.adoptBase(filepath.Join(dir, strings.TrimSuffix(layerBase, sparseSuffix)), manifest.BaseHash)
	if err != nil {
		return "", "", err
	}
	if out, err := exec.Command("qemu-img", "rebase", "-u", "-f", "qcow2", "-F", "raw", "-b", base, overlay).CombinedOutput(); err != nil {
		return "", "", fmt.Errorf("point the disk at its base image: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return transferDisk, base, nil
}

func (m *Manager) adoptBase(received, hash string) (string, error) {
	m.baseMu.Lock()
	defer m.baseMu.Unlock()
	if local := m.baseWithHash(hash); local != "" {
		os.Remove(received)
		return local, nil
	}
	adopted := filepath.Join(m.paths.Images(), importedBase+hash[:16]+".raw")
	if err := os.Rename(received, adopted); err != nil {
		return "", fmt.Errorf("keep the base image: %w", err)
	}
	os.WriteFile(adopted+hashSuffix, []byte(hash), 0o600)
	return adopted, nil
}

const hashSuffix = ".sha256"

func (m *Manager) baseWithHash(hash string) string {
	bases, _ := filepath.Glob(filepath.Join(m.paths.Images(), "base-*.raw"))
	for _, b := range bases {
		known, err := os.ReadFile(b + hashSuffix)
		if err != nil {
			sum, herr := contentHash(b)
			if herr != nil {
				continue
			}
			os.WriteFile(b+hashSuffix, []byte(sum), 0o600)
			known = []byte(sum)
		}
		if strings.TrimSpace(string(known)) == hash {
			return b
		}
	}
	return ""
}

func checkRestored(manifest transferManifestData, spec api.SandboxSpec) error {
	if !manifest.Layers {
		return errors.New("the backup holds no disk layers")
	}
	if manifest.DiskGB > spec.DiskGB {
		return fmt.Errorf("the backup's disk is %d GB, more than the %d GB the sandbox gets", manifest.DiskGB, spec.DiskGB)
	}
	if manifest.Boot != "" && manifest.Boot != BootKernel {
		return fmt.Errorf("the backup boots with %q, which this worker does not know", manifest.Boot)
	}
	return nil
}

func receivedDisk(dir string) string {
	if raw := filepath.Join(dir, "disk.raw"); fileExists(raw) {
		return raw
	}
	return filepath.Join(dir, transferDisk)
}

func fitsDisk(path string, diskGB int) error {
	out, err := exec.Command("qemu-img", "info", "--output=json", "-f", diskFormat(path), "-U", path).Output()
	if err != nil {
		return fmt.Errorf("read the restored disk: %w", err)
	}
	var info struct {
		VirtualSize int64 `json:"virtual-size"`
	}
	if err := json.Unmarshal(out, &info); err != nil {
		return fmt.Errorf("read the restored disk: %w", err)
	}
	if info.VirtualSize > int64(diskGB)<<30 {
		return fmt.Errorf("the backup's disk is %d GB, more than the %d GB the sandbox gets", (info.VirtualSize+1<<30-1)>>30, diskGB)
	}
	return nil
}

func receiveFiles(dir string, r io.Reader) (transferManifestData, error) {
	var manifest transferManifestData
	seen := map[string]bool{}
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return manifest, fmt.Errorf("receive disk: %w", err)
		}
		switch hdr.Name {
		case transferManifest:
			if err := json.NewDecoder(io.LimitReader(tr, 1<<20)).Decode(&manifest); err != nil {
				return manifest, fmt.Errorf("receive disk: %w", err)
			}
		case transferKernel, transferDisk:
			if hdr.Name == transferDisk && manifest.Layers {
				return manifest, fmt.Errorf("receive disk: unexpected file %q", hdr.Name)
			}
			if err := ensureRoom(dir, hdr.Size); err != nil {
				return manifest, err
			}
			if err := writeFileFrom(filepath.Join(dir, hdr.Name), tr); err != nil {
				return manifest, fmt.Errorf("receive disk: %w", err)
			}
		case layerDiskQcow2, layerDiskRaw, layerBase:
			if !manifest.Layers || seen[layerDiskQcow2] && hdr.Name == layerDiskRaw || seen[layerDiskRaw] && hdr.Name == layerDiskQcow2 {
				return manifest, fmt.Errorf("receive disk: unexpected file %q", hdr.Name)
			}
			room := func(n int64) error { return ensureRoom(dir, n) }
			sum, err := receiveSparse(filepath.Join(dir, strings.TrimSuffix(hdr.Name, sparseSuffix)), tr, room)
			if err != nil {
				return manifest, fmt.Errorf("receive disk: %w", err)
			}
			if hdr.Name == layerBase {
				manifest.BaseHash = sum
			}
		default:
			return manifest, fmt.Errorf("receive disk: unexpected file %q", hdr.Name)
		}
		seen[hdr.Name] = true
	}
	hasDisk := seen[transferDisk]
	if manifest.Layers {
		hasDisk = seen[layerDiskQcow2] || seen[layerDiskRaw] && !seen[layerBase]
	}
	if !seen[transferManifest] || !hasDisk || manifest.Boot == BootKernel && !seen[transferKernel] {
		return manifest, errors.New("receive disk: the transfer ended early")
	}
	return manifest, nil
}

func ensureRoom(dir string, size int64) error {
	totalGB, freeGB := diskGB(dir)
	totalKB, _ := memInfo()
	spare := int64(reserveOrDefault(totalKB/1024, totalGB).DiskGB)
	if int64(freeGB) < size>>30+spare {
		return fmt.Errorf("this worker has %d GB disk free and the disk needs %d GB plus %d GB to spare", freeGB, size>>30, spare)
	}
	return nil
}

func writeFileFrom(path string, r io.Reader) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func diskFormat(disk string) string {
	if strings.HasSuffix(disk, ".qcow2") {
		return "qcow2"
	}
	return "raw"
}

type qcow2Info struct {
	Format          string `json:"format"`
	BackingFilename string `json:"backing-filename"`
	FullBacking     string `json:"full-backing-filename"`
	BackingFormat   string `json:"backing-filename-format"`
	FormatSpecific  struct {
		Data struct {
			DataFile string `json:"data-file"`
		} `json:"data"`
	} `json:"format-specific"`
}

func checkStandaloneQcow2(path string) error {
	out, err := exec.Command("qemu-img", "info", "--output=json", "-f", "qcow2", "-U", path).Output()
	if err != nil {
		return fmt.Errorf("received disk is not a valid qcow2 image: %w", err)
	}
	return checkQcow2Info(out)
}

func checkQcow2Info(out []byte) error {
	var info qcow2Info
	if err := json.Unmarshal(out, &info); err != nil {
		return fmt.Errorf("read qcow2 info: %w", err)
	}
	if info.Format != "qcow2" {
		return fmt.Errorf("received disk has format %q, want qcow2", info.Format)
	}
	if info.BackingFilename != "" || info.FullBacking != "" {
		return errors.New("received disk refers to a backing file, which a transferred disk must not have")
	}
	return checkNoDataFile(info)
}

func checkOverlayInfo(out []byte) error {
	var info qcow2Info
	if err := json.Unmarshal(out, &info); err != nil {
		return fmt.Errorf("read qcow2 info: %w", err)
	}
	if info.Format != "qcow2" {
		return fmt.Errorf("received disk has format %q, want qcow2", info.Format)
	}
	if info.BackingFormat != "" && info.BackingFormat != "raw" {
		return fmt.Errorf("received disk sits on a %q base, want raw", info.BackingFormat)
	}
	return checkNoDataFile(info)
}

func checkNoDataFile(info qcow2Info) error {
	if info.FormatSpecific.Data.DataFile != "" {
		return errors.New("received disk refers to an external data file, which a transferred disk must not have")
	}
	return nil
}
