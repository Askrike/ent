package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/spf13/cobra"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/client"
	"github.com/Askrike/ent/internal/release"
	"github.com/Askrike/ent/internal/version"
)

func updateCmd() *cobra.Command {
	var background bool
	cmd := &cobra.Command{
		Use:     "update",
		GroupID: "admin",
		Short:   "Update this ent binary to the version your server runs",
		Long: "Update this ent binary to the version your server runs.\n" +
			"ent also does this by itself in the background when it notices the server runs a newer version, " +
			"except as root and on worker servers, where only this command updates it. " +
			"Set ENT_AUTO_UPDATE=0 to turn that off and only get a reminder.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if background {
				runBackgroundUpdate(cmd.Context())
				return nil
			}
			exe, from, to, err := selfUpdate(cmd.Context(), false)
			if err != nil {
				return err
			}
			if to == "" {
				success("%s is already %s, the version your server runs", exe, from)
				return nil
			}
			success("updated %s (%s → %s)", exe, from, to)
			if runsWorkerService(exe) {
				fmt.Fprintf(os.Stderr, "%s the worker service runs this binary; restart it with %s\n", yellow("!"), cyan("sudo systemctl restart bat-worker"))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&background, "background", false, "update quietly and record the result for the next command")
	cmd.Flags().MarkHidden("background")
	return cmd
}

func selfUpdate(ctx context.Context, noSudo bool) (exe, from, to string, err error) {
	cfg, err := client.LoadConfig()
	if err != nil {
		return "", "", "", err
	}
	if cfg.URL == "" {
		return "", "", "", client.ErrNotLoggedIn
	}
	exe, err = os.Executable()
	if err != nil {
		return "", "", "", err
	}
	exe, _ = filepath.EvalSymlinks(exe)
	from = version.Version
	var status api.Status
	if client.Public(ctx, cfg.URL, http.MethodGet, "/api/v1/status", nil, &status) == nil && status.Version != "" && status.Version == version.Version {
		return exe, from, "", nil
	}
	binary, err := fetchVerifiedBinary(ctx, cfg.URL, fmt.Sprintf("bat-%s-%s%s", runtime.GOOS, runtime.GOARCH, executableSuffix))
	if err != nil {
		return exe, from, "", err
	}
	if noSudo {
		err = replaceBinaryInPlace(exe, bytes.NewReader(binary))
	} else {
		err = replaceBinary(exe, bytes.NewReader(binary))
	}
	if err != nil {
		return exe, from, "", err
	}
	addEntAlias(exe)
	to = status.Version
	if to == "" {
		to = "the server's version"
	}
	return exe, from, to, nil
}

const maxBinarySize = 512 << 20

func fetchVerifiedBinary(ctx context.Context, server, name string) ([]byte, error) {
	url := server + "/download/" + name
	binary, err := downloadRelease(ctx, url, maxBinarySize)
	if err != nil {
		return nil, err
	}
	if !release.Enabled() {
		return binary, nil
	}
	sig, err := downloadRelease(ctx, url+release.SignatureSuffix, 4<<10)
	if err != nil {
		return nil, fmt.Errorf("this ent only installs signed releases, and the signature could not be downloaded: %w", err)
	}
	signed, err := release.Verify(name, binary, sig)
	if err != nil {
		return nil, fmt.Errorf("refusing to install %s: %w", url, err)
	}
	if err := release.CheckNotOlder(signed, version.Version); err != nil {
		return nil, err
	}
	return binary, nil
}

func downloadRelease(ctx context.Context, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: %s", url, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", url, err)
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("download %s: larger than %d bytes", url, limit)
	}
	return b, nil
}

func addEntAlias(exe string) {
	if runtime.GOOS == "windows" || filepath.Base(exe) != "bat" {
		return
	}
	alias := filepath.Join(filepath.Dir(exe), "ent")
	if _, err := os.Lstat(alias); errors.Is(err, fs.ErrNotExist) {
		os.Symlink("bat", alias)
	}
}

func replaceBinary(exe string, body io.Reader) error {
	_, err := os.Stat(filepath.Dir(exe))
	if err == nil && !dirWritable(filepath.Dir(exe)) {
		return replaceBinaryWithSudo(exe, body)
	}
	return replaceBinaryInPlace(exe, body)
}

func dirWritable(dir string) bool {
	probe, err := os.CreateTemp(dir, ".bat-probe-*")
	if err != nil {
		return false
	}
	probe.Close()
	os.Remove(probe.Name())
	return true
}

func replaceBinaryInPlace(exe string, body io.Reader) error {
	tmp, err := os.CreateTemp(filepath.Dir(exe), ".bat-update-*")
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("cannot write next to %s: run ent update as a user who can", exe)
	}
	if err != nil {
		return fmt.Errorf("cannot write next to %s: %w", exe, err)
	}
	if err := writeExecutable(tmp, body); err != nil {
		return err
	}
	if err := swapBinary(tmp.Name(), exe); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

func replaceBinaryWithSudo(exe string, body io.Reader) error {
	sudo, err := exec.LookPath("sudo")
	if err != nil {
		return fmt.Errorf("cannot write next to %s: run ent update as a user who can", exe)
	}
	tmp, err := os.CreateTemp("", "bat-update-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := writeExecutable(tmp, body); err != nil {
		return err
	}
	install := exec.Command(sudo, "-n", "install", "-m", "0755", tmp.Name(), exe)
	if out, err := install.CombinedOutput(); err != nil {
		return fmt.Errorf("cannot write %s, and sudo -n install failed: %s", exe, out)
	}
	return nil
}

func writeExecutable(tmp *os.File, body io.Reader) error {
	_, err := io.Copy(tmp, body)
	tmp.Close()
	if err == nil {
		err = os.Chmod(tmp.Name(), 0o755)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}
