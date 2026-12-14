package worker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/api"
)

func sumOf(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func TestDownloadFileChecksTheSHA256(t *testing.T) {
	payload := []byte("cloud-hypervisor")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(payload) }))
	defer srv.Close()
	dst := filepath.Join(t.TempDir(), "bin", "cloud-hypervisor")
	err := downloadFile(context.Background(), srv.URL, dst, 0o755, sumOf([]byte("something else")))
	if !errors.Is(err, errBadChecksum) {
		t.Fatalf("want a checksum error, got %v", err)
	}
	if _, err := os.Stat(dst); err == nil {
		t.Fatal("a file with the wrong checksum was installed")
	}
	if _, err := os.Stat(dst + ".tmp"); err == nil {
		t.Fatal("the rejected download was left behind")
	}
	if err := downloadFile(context.Background(), srv.URL, dst, 0o755, ""); err == nil {
		t.Fatal("downloaded without a checksum")
	}
	if err := downloadFile(context.Background(), srv.URL, dst, 0o755, sumOf(payload)); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dst); string(b) != string(payload) {
		t.Fatalf("installed %q", b)
	}
}

func TestEnsurePinnedFileReplacesTamperedFiles(t *testing.T) {
	payload := []byte("firmware")
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Write(payload)
	}))
	defer srv.Close()
	dst := filepath.Join(t.TempDir(), "CLOUDHV.fd")
	os.WriteFile(dst, []byte("tampered"), 0o644)
	if err := ensurePinnedFile(context.Background(), "firmware", srv.URL, dst, 0o644, sumOf(payload)); err != nil {
		t.Fatal(err)
	}
	if err := ensurePinnedFile(context.Background(), "firmware", srv.URL, dst, 0o644, sumOf(payload)); err != nil {
		t.Fatal(err)
	}
	if hits != 1 {
		t.Fatalf("downloaded %d times, want once", hits)
	}
	if b, _ := os.ReadFile(dst); string(b) != string(payload) {
		t.Fatalf("file holds %q", b)
	}
}

func TestSignedUbuntuSHA256(t *testing.T) {
	sums, sig := ubuntuSumsFixture(t)
	served := map[string][]byte{"/noble/current/SHA256SUMS": sums, "/noble/current/SHA256SUMS.gpg": sig}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := served[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(b)
	}))
	defer srv.Close()
	got, err := signedUbuntuSHA256(context.Background(), srv.URL+"/noble/current/noble-server-cloudimg-arm64.img")
	if err != nil || got != "50e24e1fb79e89116e939d90aa7738f7af48c442fa1bc2510131e0b39c50348e" {
		t.Fatalf("got %q, %v", got, err)
	}
	served["/noble/current/SHA256SUMS"] = []byte(strings.Replace(string(sums), "50e24e1f", "60e24e1f", 1))
	if _, err := signedUbuntuSHA256(context.Background(), srv.URL+"/noble/current/noble-server-cloudimg-arm64.img"); err == nil {
		t.Fatal("accepted a SHA256SUMS whose signature does not match")
	}
}

func TestCustomCloudImageNeedsASHA256(t *testing.T) {
	t.Setenv("BAT_CLOUD_IMAGE_URL", "")
	src, err := cloudImage()
	if err != nil || !strings.HasPrefix(src.URL, ubuntuCloudImageDir) || src.SHA256 != "" {
		t.Fatalf("default image %+v, %v", src, err)
	}
	t.Setenv("BAT_CLOUD_IMAGE_URL", "https://mirror.example.com/noble.img")
	t.Setenv("BAT_CLOUD_IMAGE_SHA256", "")
	if _, err := cloudImage(); err == nil {
		t.Fatal("a custom image URL was accepted without BAT_CLOUD_IMAGE_SHA256")
	}
	sum := sumOf([]byte("image"))
	t.Setenv("BAT_CLOUD_IMAGE_SHA256", strings.ToUpper(sum))
	src, err = cloudImage()
	if err != nil || src.SHA256 != sum {
		t.Fatalf("custom image %+v, %v", src, err)
	}
}

func TestCachedCloudImageMustMatchItsStamp(t *testing.T) {
	img := filepath.Join(t.TempDir(), "noble.img")
	os.WriteFile(img, []byte("image"), 0o600)
	src := cloudImageSource{URL: "https://mirror.example.com/noble.img", SHA256: sumOf([]byte("image"))}
	if cachedCloudImageMatches(img, src) {
		t.Fatal("an image without a stamp counted as verified")
	}
	os.WriteFile(img+".verified", []byte(`{"url":"https://mirror.example.com/noble.img","sha256":"`+src.SHA256+`"}`), 0o600)
	if !cachedCloudImageMatches(img, src) {
		t.Fatal("a verified image was not reused")
	}
	if cachedCloudImageMatches(img, cloudImageSource{URL: "https://other.example.com/noble.img"}) {
		t.Fatal("an image from another URL was reused")
	}
	os.WriteFile(img, []byte("changed"), 0o600)
	if cachedCloudImageMatches(img, src) {
		t.Fatal("a changed image was reused")
	}
}

func TestSandboxResourcesAreBoundedByTheHost(t *testing.T) {
	limits := hostLimits{CPUs: 8, MemoryMB: 16384, DiskGB: 500}
	ok := []api.SandboxSpec{{}, {CPUs: 8, MemoryMB: 16384, DiskGB: 500}, {CPUs: 2, MemoryMB: 4096, DiskGB: 20}}
	for _, spec := range ok {
		if err := checkSandboxResources(spec, limits); err != nil {
			t.Errorf("%+v: %v", spec, err)
		}
	}
	bad := []api.SandboxSpec{{CPUs: 9}, {MemoryMB: 16385}, {DiskGB: 501}, {CPUs: -1}, {MemoryMB: -1}, {DiskGB: -1}, {CPUs: 1 << 30}}
	for _, spec := range bad {
		if err := checkSandboxResources(spec, limits); err == nil {
			t.Errorf("%+v was accepted", spec)
		}
	}
	if err := checkSandboxResources(api.SandboxSpec{CPUs: 4, MemoryMB: 4096}, hostLimits{}); err != nil {
		t.Errorf("unknown limits rejected a sandbox: %v", err)
	}
}

func TestCurrentHostLimits(t *testing.T) {
	limits := currentHostLimits(t.TempDir())
	if limits.CPUs < 1 || limits.MemoryMB < 1 || limits.DiskGB < 1 || limits.DiskGB > maxSandboxDiskGB {
		t.Fatalf("limits %+v", limits)
	}
	m := &Manager{paths: Paths{Root: t.TempDir()}, vms: map[string]*VM{}}
	if _, err := m.reserve(api.SandboxSpec{ID: "sbhuge", CPUs: limits.CPUs + 1}); err == nil {
		t.Fatal("reserve accepted more vCPUs than the host has")
	}
}
