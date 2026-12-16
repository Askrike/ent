package serverupdate

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	maxManifestBytes = 1 << 20
	maxFileBytes     = 1 << 30
	maxWebFiles      = 20000
)

type Source struct {
	BaseURL string
	Client  *http.Client
}

func GitHubSource(repo, channel string) Source {
	if channel == "" || channel == "stable" {
		return Source{BaseURL: "https://github.com/" + repo + "/releases/latest/download"}
	}
	return Source{BaseURL: "https://github.com/" + repo + "/releases/download/" + channel}
}

func (s Source) open(ctx context.Context, name string) (io.ReadCloser, error) {
	url := strings.TrimRight(s.BaseURL, "/") + "/" + name
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Minute}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("download %s: %s", url, resp.Status)
	}
	return resp.Body, nil
}

func (s Source) fetchSmall(ctx context.Context, name string) ([]byte, error) {
	body, err := s.open(ctx, name)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	b, err := io.ReadAll(io.LimitReader(body, maxManifestBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxManifestBytes {
		return nil, fmt.Errorf("%s is too large", name)
	}
	return b, nil
}

func (s Source) Manifest(ctx context.Context, publicKey string) (Manifest, error) {
	data, err := s.fetchSmall(ctx, ManifestName)
	if err != nil {
		return Manifest{}, err
	}
	sig, err := s.fetchSmall(ctx, ManifestName+".sig")
	if err != nil {
		return Manifest{}, fmt.Errorf("the update has no signature: %w", err)
	}
	return Parse(data, sig, publicKey)
}

func (s Source) download(ctx context.Context, f File, dest string, mode os.FileMode) error {
	body, err := s.open(ctx, f.Name)
	if err != nil {
		return err
	}
	defer body.Close()
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), io.LimitReader(body, maxFileBytes+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("download %s: %w", f.Name, err)
	}
	if n != f.Size || hex.EncodeToString(h.Sum(nil)) != f.SHA256 {
		return fmt.Errorf("%s does not match the signed manifest", f.Name)
	}
	return nil
}

type Deployed struct {
	Commit string
	Time   int64
}

func ReadDeployed(dir string) (Deployed, bool) {
	b, err := os.ReadFile(filepath.Join(dir, "deployed-commit"))
	if err != nil {
		return Deployed{}, false
	}
	fields := strings.Fields(string(b))
	if len(fields) != 2 {
		return Deployed{}, false
	}
	t, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil {
		return Deployed{}, false
	}
	return Deployed{Commit: fields[0], Time: t}, true
}

func writeDeployed(dir string, m Manifest) error {
	return os.WriteFile(filepath.Join(dir, "deployed-commit"), []byte(fmt.Sprintf("%s %d\n", shortCommit(m.Commit), m.CommitTime)), 0o644)
}

func shortCommit(c string) string {
	if len(c) > 8 {
		return c[:8]
	}
	return c
}

var ErrUpToDate = errors.New("already up to date")

func Newer(m Manifest, current Deployed, haveCurrent bool) error {
	if !haveCurrent {
		return nil
	}
	if strings.HasPrefix(m.Commit, current.Commit) || strings.HasPrefix(current.Commit, m.Commit) {
		return ErrUpToDate
	}
	if m.CommitTime <= current.Time {
		return fmt.Errorf("refusing to install %s: this server already runs newer %s (use --force to roll back on purpose)", shortCommit(m.Commit), current.Commit)
	}
	return nil
}

type Installer struct {
	Dir       string
	BinPath   string
	Unit      string
	Arch      string
	HealthURL string
	Log       io.Writer
}

func (in Installer) logf(format string, args ...any) {
	if in.Log != nil {
		fmt.Fprintf(in.Log, format+"\n", args...)
	}
}

func (in Installer) Install(ctx context.Context, src Source, m Manifest) error {
	binary := "ent-linux-" + in.Arch
	if !m.has(binary) {
		return fmt.Errorf("the update has no %s", binary)
	}
	stage := in.Dir + ".new"
	if err := os.RemoveAll(stage); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(stage, "dist"), 0o755); err != nil {
		return err
	}
	for _, f := range m.Dist {
		mode := os.FileMode(0o755)
		if strings.HasSuffix(f.Name, ".sig") || strings.HasSuffix(f.Name, ".txt") {
			mode = 0o644
		}
		in.logf("downloading %s", f.Name)
		if err := src.download(ctx, f, filepath.Join(stage, "dist", f.Name), mode); err != nil {
			return err
		}
	}
	if m.Web != nil {
		in.logf("downloading the dashboard")
		archive := filepath.Join(stage, WebArchiveName)
		if err := src.download(ctx, *m.Web, archive, 0o644); err != nil {
			return err
		}
		if err := extractTarGz(archive, stage); err != nil {
			return fmt.Errorf("unpack the dashboard: %w", err)
		}
		os.Remove(archive)
		in.logf("installing the dashboard's packages")
		if err := run(ctx, filepath.Join(stage, "web"), "pnpm", "install", "--frozen-lockfile", "--prod=false", "--config.package-import-method=copy"); err != nil {
			return err
		}
	}
	if err := writeDeployed(stage, m); err != nil {
		return err
	}
	previous := in.Dir + ".old"
	if err := os.RemoveAll(previous); err != nil {
		return err
	}
	hadPrevious := false
	if _, err := os.Stat(in.Dir); err == nil {
		if err := os.Rename(in.Dir, previous); err != nil {
			return err
		}
		hadPrevious = true
	}
	if err := os.Rename(stage, in.Dir); err != nil {
		if hadPrevious {
			os.Rename(previous, in.Dir)
		}
		return err
	}
	if err := in.installBinary(in.Dir); err != nil {
		return err
	}
	in.logf("installed %s (%s)", m.Version, shortCommit(m.Commit))
	if in.Unit == "" {
		return nil
	}
	err := in.restart(ctx)
	if err == nil || !hadPrevious {
		return err
	}
	in.logf("%s did not come back up (%v); rolling back", in.Unit, err)
	if rerr := in.rollback(ctx, previous); rerr != nil {
		return fmt.Errorf("%w; rolling back failed too: %v", err, rerr)
	}
	return fmt.Errorf("rolled back to the previous version: %w", err)
}

func (in Installer) rollback(ctx context.Context, previous string) error {
	failed := in.Dir + ".failed"
	if err := os.RemoveAll(failed); err != nil {
		return err
	}
	if err := os.Rename(in.Dir, failed); err != nil {
		return err
	}
	if err := os.Rename(previous, in.Dir); err != nil {
		return err
	}
	if err := in.installBinary(in.Dir); err != nil {
		return err
	}
	return in.restart(ctx)
}

func (m Manifest) has(name string) bool {
	for _, f := range m.Dist {
		if f.Name == name {
			return true
		}
	}
	return false
}

func (in Installer) installBinary(dir string) error {
	if in.BinPath == "" {
		return nil
	}
	src, err := os.Open(filepath.Join(dir, "dist", "ent-linux-"+in.Arch))
	if err != nil {
		return err
	}
	defer src.Close()
	tmp := in.BinPath + ".new"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, src)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, in.BinPath)
}

func (in Installer) restart(ctx context.Context) error {
	in.logf("restarting %s", in.Unit)
	if err := run(ctx, "", "systemctl", "restart", in.Unit); err != nil {
		return err
	}
	deadline := time.Now().Add(60 * time.Second)
	stable := 0
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
		if exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", in.Unit).Run() == nil {
			stable++
			if stable >= 5 && in.healthy(ctx) {
				return nil
			}
		} else {
			stable = 0
		}
	}
	return fmt.Errorf("%s is not running", in.Unit)
}

func (in Installer) healthy(ctx context.Context) bool {
	if in.HealthURL == "" {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, in.HealthURL, nil)
	if err != nil {
		return false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func run(ctx context.Context, dir, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(lastLines(string(out), 20)))
	}
	return nil
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func extractTarGz(archive, dest string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	root, err := filepath.Abs(dest)
	if err != nil {
		return err
	}
	count := 0
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		count++
		if count > maxWebFiles {
			return errors.New("the archive has too many files")
		}
		name := filepath.Clean(hdr.Name)
		if name == "." || filepath.IsAbs(name) || name == ".." || strings.HasPrefix(name, ".."+string(filepath.Separator)) {
			return fmt.Errorf("the archive has an unsafe path %q", hdr.Name)
		}
		target := filepath.Join(root, name)
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(0o644)
			if hdr.Mode&0o111 != 0 {
				mode = 0o755
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			_, err = io.Copy(out, io.LimitReader(tr, maxFileBytes))
			if cerr := out.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
		case tar.TypeXGlobalHeader:
		default:
			return fmt.Errorf("the archive has an unsupported entry %q", hdr.Name)
		}
	}
}
