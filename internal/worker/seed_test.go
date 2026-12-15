package worker

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	diskfs "github.com/diskfs/go-diskfs"
)

func TestWriteSeedISO(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "agent")
	os.WriteFile(src, []byte("binary"), 0o755)
	path := filepath.Join(dir, "seed.iso")
	err := WriteSeedISO(path, "cidata", []SeedFile{
		{Name: "meta-data", Content: []byte("instance-id: x\n")},
		{Name: "network-config", Content: []byte("version: 2\n")},
		{Name: "ent-agent", Source: src},
	})
	if err != nil {
		t.Fatal(err)
	}
	d, err := diskfs.Open(path, diskfs.WithOpenMode(diskfs.ReadOnly))
	if err != nil {
		t.Fatal(err)
	}
	fs, err := d.GetFilesystem(0)
	if err != nil {
		t.Fatal(err)
	}
	if label := strings.TrimRight(fs.Label(), "\x00 "); label != "cidata" {
		t.Fatalf("label = %q", label)
	}
	for _, want := range []string{"meta-data", "network-config", "ent-agent"} {
		f, err := fs.OpenFile("/"+want, os.O_RDONLY)
		if err != nil {
			t.Errorf("open %s: %v", want, err)
			continue
		}
		b, _ := io.ReadAll(f)
		if len(b) == 0 {
			t.Errorf("%s is empty", want)
		}
	}
}
