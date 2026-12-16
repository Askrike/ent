package serverupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Askrike/ent/internal/release"
)

type build struct {
	dir     string
	key     string
	signKey string
}

func newBuild(t *testing.T, version string, commitTime int64, files map[string]string) build {
	t.Helper()
	seed, pub, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	var paths []string
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	m, err := Build(version, "abcdef1234567890", commitTime, paths, "")
	if err != nil {
		t.Fatal(err)
	}
	b := build{dir: dir, key: pub, signKey: seed}
	b.writeManifest(t, m, version)
	return b
}

func (b build) writeManifest(t *testing.T, m Manifest, signedVersion string) {
	t.Helper()
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	priv, err := release.ParsePrivateKey(b.signKey)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(b.dir, ManifestName), data, 0o644)
	os.WriteFile(filepath.Join(b.dir, ManifestName+".sig"), release.Sign(priv, ManifestName, signedVersion, data), 0o644)
}

func (b build) serve(t *testing.T) Source {
	srv := httptest.NewServer(http.FileServer(http.Dir(b.dir)))
	t.Cleanup(srv.Close)
	return Source{BaseURL: srv.URL}
}

func TestManifestMustBeSignedWithTheKey(t *testing.T) {
	b := newBuild(t, "v1.2.3", 100, map[string]string{"ent-linux-amd64": "new"})
	src := b.serve(t)
	if _, err := src.Manifest(context.Background(), b.key); err != nil {
		t.Fatalf("good manifest rejected: %v", err)
	}
	_, other, _ := release.GenerateKey()
	if _, err := src.Manifest(context.Background(), other); !errors.Is(err, release.ErrUnsigned) {
		t.Fatalf("manifest signed with another key accepted: %v", err)
	}
}

func TestManifestVersionMustMatchSignature(t *testing.T) {
	b := newBuild(t, "v1.2.3", 100, map[string]string{"ent-linux-amd64": "new"})
	m, _ := Build("v1.2.3", "abc", 100, []string{filepath.Join(b.dir, "ent-linux-amd64")}, "")
	b.writeManifest(t, m, "v9.9.9")
	if _, err := b.serve(t).Manifest(context.Background(), b.key); err == nil {
		t.Fatal("manifest signed for another version accepted")
	}
}

func TestManifestRejectsUnsafeNames(t *testing.T) {
	m := Manifest{Version: "v1", Commit: "c", CommitTime: 1, Dist: []File{{Name: "../evil", SHA256: strings.Repeat("0", 64)}}}
	if err := m.validate(); err == nil {
		t.Fatal("path traversal in a file name accepted")
	}
}

func TestNewer(t *testing.T) {
	m := Manifest{Commit: "abcdef1234", CommitTime: 200}
	if err := Newer(m, Deployed{}, false); err != nil {
		t.Fatalf("fresh install refused: %v", err)
	}
	if err := Newer(m, Deployed{Commit: "abcdef12", Time: 200}, true); !errors.Is(err, ErrUpToDate) {
		t.Fatalf("same commit: %v", err)
	}
	if err := Newer(m, Deployed{Commit: "99999999", Time: 300}, true); err == nil || errors.Is(err, ErrUpToDate) {
		t.Fatalf("older build not refused: %v", err)
	}
	if err := Newer(m, Deployed{Commit: "99999999", Time: 100}, true); err != nil {
		t.Fatalf("newer build refused: %v", err)
	}
}

func TestInstallSwapsDirectoryAndBinary(t *testing.T) {
	b := newBuild(t, "v1.2.3", 100, map[string]string{"ent-linux-amd64": "new binary", "ent-agent-linux-amd64": "agent"})
	src := b.serve(t)
	m, err := src.Manifest(context.Background(), b.key)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	dir := filepath.Join(root, "ent")
	os.MkdirAll(filepath.Join(dir, "dist"), 0o755)
	os.WriteFile(filepath.Join(dir, "dist", "ent-linux-amd64"), []byte("old binary"), 0o755)
	bin := filepath.Join(root, "bin-ent")
	in := Installer{Dir: dir, BinPath: bin, Arch: "amd64"}
	if err := in.Install(context.Background(), src, m); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(bin); string(got) != "new binary" {
		t.Fatalf("binary is %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "dist", "ent-agent-linux-amd64")); string(got) != "agent" {
		t.Fatalf("agent is %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(dir+".old", "dist", "ent-linux-amd64")); string(got) != "old binary" {
		t.Fatalf("previous build not kept: %q", got)
	}
	d, ok := ReadDeployed(dir)
	if !ok || d.Commit != "abcdef12" || d.Time != 100 {
		t.Fatalf("deployed-commit is %+v %v", d, ok)
	}
}

func TestInstallRejectsTamperedFile(t *testing.T) {
	b := newBuild(t, "v1.2.3", 100, map[string]string{"ent-linux-amd64": "new binary"})
	src := b.serve(t)
	m, _ := src.Manifest(context.Background(), b.key)
	os.WriteFile(filepath.Join(b.dir, "ent-linux-amd64"), []byte("evil binary"), 0o644)
	root := t.TempDir()
	in := Installer{Dir: filepath.Join(root, "ent"), BinPath: filepath.Join(root, "bin-ent"), Arch: "amd64"}
	if err := in.Install(context.Background(), src, m); err == nil {
		t.Fatal("tampered binary installed")
	}
	if _, err := os.Stat(filepath.Join(root, "bin-ent")); !os.IsNotExist(err) {
		t.Fatal("binary written despite the bad checksum")
	}
}

func tarGz(t *testing.T, entries map[string]string) string {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range entries {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg})
		tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	p := filepath.Join(t.TempDir(), "a.tar.gz")
	os.WriteFile(p, buf.Bytes(), 0o644)
	return p
}

func TestExtractRejectsEscapingPaths(t *testing.T) {
	dest := t.TempDir()
	if err := extractTarGz(tarGz(t, map[string]string{"web/../../escape": "x"}), dest); err == nil {
		t.Fatal("escaping path extracted")
	}
	if err := extractTarGz(tarGz(t, map[string]string{"web/server.ts": "ok"}), dest); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dest, "web", "server.ts")); string(got) != "ok" {
		t.Fatalf("extracted %q", got)
	}
}

func TestServiceUnitQuotesArguments(t *testing.T) {
	unit := ServiceUnit("/usr/local/bin/ent", []string{"server", "update", "--public-key", "abc+/="})
	if !strings.Contains(unit, "ExecStart=/usr/local/bin/ent server update --public-key abc+/=\n") {
		t.Fatal(unit)
	}
	if got := systemdQuote("a b$%"); got != `"a b$$%%"` {
		t.Fatal(got)
	}
}

func TestTimerSettingsComeFromItsServiceUnit(t *testing.T) {
	unit := ServiceUnit("/usr/local/bin/ent", []string{"server", "update", "--channel", "edge", "--from", "https://mirror.example.com/ent builds", "--public-key=abc+/=", "--health-url", "https://x"})
	channel, from, key := unitSettings(unit)
	if channel != "edge" || from != "https://mirror.example.com/ent builds" || key != "abc+/=" {
		t.Fatalf("got %q %q %q from %s", channel, from, key, unit)
	}
	if channel, from, key := unitSettings(ServiceUnit("/usr/local/bin/ent", []string{"server", "update"})); channel != "" || from != "" || key != "" {
		t.Fatalf("defaults %q %q %q", channel, from, key)
	}
}
