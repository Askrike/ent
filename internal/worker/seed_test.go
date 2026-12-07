package worker

import (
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
	err := WriteSeedISO(path, []SeedFile{
		{Name: "meta-data", Content: []byte("instance-id: x\n")},
		{Name: "network-config", Content: []byte("version: 2\n")},
		{Name: "bat-agent", Source: src},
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
	entries, err := fs.ReadDir("/")
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, e := range entries {
		names[e.Name()] = true
	}
	for _, want := range []string{"meta-data", "network-config", "bat-agent"} {
		if !names[want] {
			t.Errorf("missing %s in %v", want, names)
		}
	}
}
