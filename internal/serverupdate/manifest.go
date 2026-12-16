package serverupdate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"github.com/Askrike/ent/internal/release"
)

const (
	ManifestName   = "manifest.json"
	WebArchiveName = "ent-web.tar.gz"
)

type File struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type Manifest struct {
	Version    string `json:"version"`
	Commit     string `json:"commit"`
	CommitTime int64  `json:"commitTime"`
	Dist       []File `json:"dist"`
	Web        *File  `json:"web,omitempty"`
}

var safeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func describeFile(path string) (File, error) {
	f, err := os.Open(path)
	if err != nil {
		return File{}, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return File{}, err
	}
	return File{Name: filepath.Base(path), SHA256: hex.EncodeToString(h.Sum(nil)), Size: n}, nil
}

func Build(version, commit string, commitTime int64, distFiles []string, webArchive string) (Manifest, error) {
	m := Manifest{Version: version, Commit: commit, CommitTime: commitTime}
	for _, path := range distFiles {
		f, err := describeFile(path)
		if err != nil {
			return Manifest{}, err
		}
		m.Dist = append(m.Dist, f)
	}
	if webArchive != "" {
		f, err := describeFile(webArchive)
		if err != nil {
			return Manifest{}, err
		}
		f.Name = WebArchiveName
		m.Web = &f
	}
	return m, m.validate()
}

func (m Manifest) validate() error {
	if m.Version == "" || m.Commit == "" || m.CommitTime <= 0 {
		return errors.New("the manifest needs a version, a commit and a commit time")
	}
	if len(m.Dist) == 0 {
		return errors.New("the manifest lists no files")
	}
	seen := map[string]bool{}
	files := m.Dist
	if m.Web != nil {
		files = append(append([]File{}, files...), *m.Web)
	}
	for _, f := range files {
		if !safeName.MatchString(f.Name) {
			return fmt.Errorf("the manifest names an unsafe file %q", f.Name)
		}
		if seen[f.Name] {
			return fmt.Errorf("the manifest lists %s twice", f.Name)
		}
		seen[f.Name] = true
		if sum, err := hex.DecodeString(f.SHA256); err != nil || len(sum) != sha256.Size || f.Size < 0 {
			return fmt.Errorf("the manifest has a bad checksum or size for %s", f.Name)
		}
	}
	return nil
}

func Parse(data, signature []byte, publicKey string) (Manifest, error) {
	signed, err := release.VerifyWith(publicKey, ManifestName, data, signature)
	if err != nil {
		return Manifest{}, err
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, fmt.Errorf("read the manifest: %w", err)
	}
	if m.Version != signed {
		return Manifest{}, fmt.Errorf("the manifest says version %s but is signed for %s", m.Version, signed)
	}
	return m, m.validate()
}
