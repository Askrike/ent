package memtemp

import (
	"os"
	"testing"
)

const memoryFilesystem = "/dev/shm"

func Main(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	dir, err := os.MkdirTemp(memoryFilesystem, "ent-")
	if err != nil {
		return m.Run()
	}
	defer os.RemoveAll(dir)
	os.Setenv("TMPDIR", dir)
	return m.Run()
}
