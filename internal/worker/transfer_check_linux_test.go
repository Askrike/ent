package worker

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestCheckStandaloneQcow2RejectsBackingFiles(t *testing.T) {
	if _, err := exec.LookPath("qemu-img"); err != nil {
		t.Skip("qemu-img is not installed")
	}
	dir := t.TempDir()
	secret := filepath.Join(dir, "host-secret")
	if err := os.WriteFile(secret, []byte("hunter2"), 0o600); err != nil {
		t.Fatal(err)
	}
	standalone := filepath.Join(dir, "standalone.qcow2")
	if out, err := exec.Command("qemu-img", "create", "-q", "-f", "qcow2", standalone, "1M").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if err := checkStandaloneQcow2(standalone); err != nil {
		t.Fatalf("standalone disk rejected: %v", err)
	}
	backed := filepath.Join(dir, "backed.qcow2")
	if out, err := exec.Command("qemu-img", "create", "-q", "-f", "qcow2", "-F", "raw", "-b", secret, backed, "1M").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if checkStandaloneQcow2(backed) == nil {
		t.Fatal("disk with a backing file was accepted")
	}
	raw := filepath.Join(dir, "raw.img")
	if err := os.WriteFile(raw, make([]byte, 4096), 0o600); err != nil {
		t.Fatal(err)
	}
	if checkStandaloneQcow2(raw) == nil {
		t.Fatal("raw file was accepted as qcow2")
	}
}

func TestCheckQcow2InfoRejectsDataFile(t *testing.T) {
	if checkQcow2Info([]byte(`{"format":"qcow2","format-specific":{"data":{"data-file":"/dev/sda"}}}`)) == nil {
		t.Fatal("external data file was accepted")
	}
	if checkQcow2Info([]byte(`{"format":"raw"}`)) == nil {
		t.Fatal("raw format was accepted")
	}
}
