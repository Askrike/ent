package cli

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/api"
)

func TestSizesShowAPriceColumnOnlyWhenTheServerPricesSizes(t *testing.T) {
	unpriced := captureStdout(t, func() {
		printSizes([]api.Size{{Name: "small", CPUs: 2, MemoryMB: 4096, DiskGB: 30}, {Name: "medium", CPUs: 4, MemoryMB: 8192, DiskGB: 50, Default: true}})
	})
	if strings.Contains(strings.ToLower(unpriced), "price") || !strings.Contains(unpriced, "(default)") {
		t.Fatalf("unpriced table:\n%s", unpriced)
	}
	priced := captureStdout(t, func() {
		printSizes([]api.Size{{Name: "small", CPUs: 2, MemoryMB: 4096, DiskGB: 25, Price: "$0.050/h"}})
	})
	if !strings.Contains(strings.ToLower(priced), "price") || !strings.Contains(priced, "$0.050/h") || !strings.Contains(priced, "25 GB") {
		t.Fatalf("priced table:\n%s", priced)
	}
}

func captureStdout(t *testing.T, print func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = w
	print()
	w.Close()
	os.Stdout = stdout
	out, _ := io.ReadAll(r)
	return string(out)
}
