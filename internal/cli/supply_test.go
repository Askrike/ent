package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"errors"
	"github.com/Askrike/ent/internal/release"
	"github.com/Askrike/ent/internal/version"
)

func TestJoinTokenSources(t *testing.T) {
	t.Setenv("ENT_JOIN_TOKEN", " entjoin_env ")
	if got, _ := joinToken("", strings.NewReader("")); got != "entjoin_env" {
		t.Fatalf("from the environment: %q", got)
	}
	if got, _ := joinToken("entjoin_flag", strings.NewReader("")); got != "entjoin_flag" {
		t.Fatalf("from --token: %q", got)
	}
	if got, _ := joinToken("-", strings.NewReader("entjoin_stdin\n")); got != "entjoin_stdin" {
		t.Fatalf("from stdin: %q", got)
	}
	if _, err := joinToken("-", strings.NewReader("")); err == nil {
		t.Fatal("an empty stdin gave a token")
	}
	t.Setenv("ENT_JOIN_TOKEN", "")
	if got, _ := joinToken("", strings.NewReader("")); got != "" {
		t.Fatalf("no token anywhere gave %q", got)
	}
}

func useWorkerFiles(t *testing.T) (config, unit string) {
	t.Helper()
	dir := t.TempDir()
	savedConfig, savedUnit := workerConfigPath, workerUnitPath
	t.Cleanup(func() { workerConfigPath, workerUnitPath = savedConfig, savedUnit })
	workerConfigPath = filepath.Join(dir, "worker.json")
	workerUnitPath = filepath.Join(dir, "ent-worker.service")
	return workerConfigPath, workerUnitPath
}

func TestAutoUpdateStaysOffForRootAndWorkers(t *testing.T) {
	config, unit := useWorkerFiles(t)
	exe := filepath.Join(t.TempDir(), "ent")
	os.WriteFile(exe, []byte("bin"), 0o755)
	if reason := autoUpdateBlocked(exe, 1000); reason != "" {
		t.Fatalf("a plain user's CLI may not update itself: %s", reason)
	}
	if autoUpdateBlocked(exe, 0) == "" {
		t.Fatal("root may update itself in the background")
	}
	os.WriteFile(unit, []byte("[Service]\nExecStart="+exe+" worker run --data /var/lib/ent\n"), 0o644)
	if !runsWorkerService(exe) || autoUpdateBlocked(exe, 1000) == "" {
		t.Fatal("the worker service's binary may update itself in the background")
	}
	if runsWorkerService(filepath.Join(t.TempDir(), "other")) {
		t.Fatal("another binary counted as the worker's")
	}
	os.Remove(unit)
	os.WriteFile(config, []byte("{}"), 0o600)
	if autoUpdateBlocked(exe, 1000) == "" {
		t.Fatal("a worker server may update itself in the background")
	}
}

func TestFetchVerifiedBinaryChecksTheReleaseSignature(t *testing.T) {
	saved := release.PublicKey
	t.Cleanup(func() { release.PublicKey = saved })
	seed, pub, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	priv, _ := release.ParsePrivateKey(seed)
	files := map[string][]byte{"/download/ent-linux-amd64": []byte("new binary")}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(b)
	}))
	defer srv.Close()
	ctx := context.Background()

	release.PublicKey = ""
	if b, err := fetchVerifiedBinary(ctx, srv.URL, "ent-linux-amd64"); err != nil || string(b) != "new binary" {
		t.Fatalf("a dev build could not update: %q, %v", b, err)
	}

	release.PublicKey = pub
	if _, err := fetchVerifiedBinary(ctx, srv.URL, "ent-linux-amd64"); err == nil {
		t.Fatal("a release build installed an unsigned binary")
	}
	files["/download/ent-linux-amd64.sig"] = release.Sign(priv, "ent-linux-amd64", "v1.2.3", []byte("other binary"))
	if _, err := fetchVerifiedBinary(ctx, srv.URL, "ent-linux-amd64"); err == nil {
		t.Fatal("a release build installed a binary whose signature is for other bytes")
	}
	files["/download/ent-linux-amd64.sig"] = release.Sign(priv, "ent-linux-amd64", "v1.2.3", []byte("new binary"))
	if b, err := fetchVerifiedBinary(ctx, srv.URL, "ent-linux-amd64"); err != nil || string(b) != "new binary" {
		t.Fatalf("a signed binary was refused: %v", err)
	}
	savedVersion := version.Version
	t.Cleanup(func() { version.Version = savedVersion })
	version.Version = "v2.0.0"
	if _, err := fetchVerifiedBinary(ctx, srv.URL, "ent-linux-amd64"); !errors.Is(err, release.ErrDowngrade) {
		t.Fatalf("a release build installed an older signed release: %v", err)
	}
}

func TestSignReleaseFiles(t *testing.T) {
	seed, pub, _ := release.GenerateKey()
	file := filepath.Join(t.TempDir(), "ent-linux-arm64")
	os.WriteFile(file, []byte("binary"), 0o755)
	savedVersion := version.Version
	t.Cleanup(func() { version.Version = savedVersion })
	version.Version = "dev"
	if err := signReleaseFiles(seed, pub, []string{file}); err == nil {
		t.Fatal("signed a build without a release version")
	}
	version.Version = "v1.2.3"
	_, otherPub, _ := release.GenerateKey()
	if err := signReleaseFiles(seed, otherPub, []string{file}); err == nil {
		t.Fatal("signed with a key that does not match the built-in public key")
	}
	if err := signReleaseFiles(seed, pub, []string{file}); err != nil {
		t.Fatal(err)
	}
	sig, err := os.ReadFile(file + ".sig")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := release.VerifyWith(pub, "ent-linux-arm64", []byte("binary"), sig); err != nil {
		t.Fatal(err)
	}
}
