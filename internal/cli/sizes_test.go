package cli

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/client"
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

func TestCtrlCWhileWaitingForANewSandboxSaysItKeepsStarting(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(api.Sandbox{ID: "sb1", Name: "mossy-oak", State: api.SandboxCreating})
	}))
	defer srv.Close()
	c, err := client.New(client.Config{URL: srv.URL, Token: "ent_test"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr := os.Stderr
	os.Stderr = w
	err = waitUntilRunning(ctx, c, api.Sandbox{ID: "sb1", Name: "mossy-oak"}, false)
	w.Close()
	os.Stderr = stderr
	out, _ := io.ReadAll(r)
	if err == nil || !strings.Contains(string(out), "mossy-oak keeps starting") || !strings.Contains(string(out), "ent rm mossy-oak") {
		t.Fatalf("err = %v, stderr:\n%s", err, out)
	}
}
