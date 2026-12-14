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
)

type transferManifestData struct {
	Boot   string `json:"boot,omitempty"`
	ForkOf string `json:"forkOf,omitempty"`
	DiskGB int    `json:"diskGB"`
}

func writeResult(w io.Writer, payload any, err error) error {
	return agentproto.WriteJSONLine(w, resultMessage(0, payload, err))
}

func (m *Manager) Export(id string, w io.Writer) error {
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
	if err := checkStandaloneQcow2(filepath.Join(dir, transferDisk)); err != nil {
		return fail(err)
	}
	v.Disk, v.Base, v.Boot = transferDisk, "", manifest.Boot
	v.ForkOf = manifest.ForkOf
	if spec.From != "" {
		v.ForkOf = spec.From
	}
	v.DiskGB = max(v.DiskGB, manifest.DiskGB)
	m.setState(v, api.SandboxStopped, "")
	return v.snapshot(), nil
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
			if err := ensureRoom(dir, hdr.Size); err != nil {
				return manifest, err
			}
			if err := writeFileFrom(filepath.Join(dir, hdr.Name), tr); err != nil {
				return manifest, fmt.Errorf("receive disk: %w", err)
			}
		default:
			return manifest, fmt.Errorf("receive disk: unexpected file %q", hdr.Name)
		}
		seen[hdr.Name] = true
	}
	if !seen[transferManifest] || !seen[transferDisk] || manifest.Boot == BootKernel && !seen[transferKernel] {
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
	if info.FormatSpecific.Data.DataFile != "" {
		return errors.New("received disk refers to an external data file, which a transferred disk must not have")
	}
	return nil
}
