package worker

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	diskfs "github.com/diskfs/go-diskfs"
	"github.com/diskfs/go-diskfs/disk"
	"github.com/diskfs/go-diskfs/filesystem"
	"github.com/diskfs/go-diskfs/filesystem/iso9660"
)

type SeedFile struct {
	Name    string
	Content []byte
	Source  string
}

func WriteSeedISO(path, label string, files []SeedFile) error {
	var size int64 = 1 << 20
	for _, f := range files {
		if f.Source != "" {
			st, err := os.Stat(f.Source)
			if err != nil {
				return err
			}
			size += st.Size()
		} else {
			size += int64(len(f.Content))
		}
		size += 64 << 10
	}
	size = (size/2048 + 1) * 2048
	os.Remove(path)
	tmp := path + ".tmp"
	os.Remove(tmp)
	workDir, err := os.MkdirTemp(filepath.Dir(path), "seed-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(workDir)
	d, err := diskfs.Create(tmp, size, diskfs.SectorSizeDefault)
	if err != nil {
		return err
	}
	d.LogicalBlocksize = 2048
	fs, err := d.CreateFilesystem(disk.FilesystemSpec{Partition: 0, FSType: filesystem.TypeISO9660, VolumeLabel: label, WorkDir: workDir})
	if err != nil {
		return err
	}
	for _, f := range files {
		rw, err := fs.OpenFile("/"+f.Name, os.O_CREATE|os.O_RDWR)
		if err != nil {
			return fmt.Errorf("seed %s: %w", f.Name, err)
		}
		if f.Source != "" {
			src, err := os.Open(f.Source)
			if err != nil {
				return err
			}
			_, err = io.Copy(rw, src)
			src.Close()
			if err != nil {
				return err
			}
		} else if _, err := rw.Write(f.Content); err != nil {
			return err
		}
	}
	iso, ok := fs.(*iso9660.FileSystem)
	if !ok {
		return errors.New("unexpected filesystem type")
	}
	if err := iso.Finalize(iso9660.FinalizeOptions{RockRidge: true, VolumeIdentifier: label}); err != nil {
		return err
	}
	if c, ok := d.Backend.(io.Closer); ok {
		c.Close()
	}
	return os.Rename(tmp, path)
}
