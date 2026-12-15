package worker

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNetworkdLeavesTheBridgeUnmanaged(t *testing.T) {
	dir := t.TempDir()
	changed, err := writeNetworkdUnmanagedBridge(dir)
	if err != nil || !changed {
		t.Fatalf("first write: changed=%v err=%v", changed, err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "00-ent0-unmanaged.network"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "[Match]\nName=ent0\n\n[Link]\nUnmanaged=yes\n"; string(got) != want {
		t.Fatalf("unit = %q, want %q", got, want)
	}
	changed, err = writeNetworkdUnmanagedBridge(dir)
	if err != nil || changed {
		t.Fatalf("second write: changed=%v err=%v", changed, err)
	}
}

func TestNetworkdSkippedWithoutConfigDir(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "absent")
	changed, err := writeNetworkdUnmanagedBridge(missing)
	if err != nil || changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("created %s", missing)
	}
}
