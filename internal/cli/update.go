package cli

import (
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
	"github.com/Askrike/ent/internal/version"
)

func updateCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "update",
		GroupID: "admin",
		Short:   "Update this ent binary to the version your server runs",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := client.LoadConfig()
			if err != nil {
				return err
			}
			if cfg.URL == "" {
				return client.ErrNotLoggedIn
			}
			exe, err := os.Executable()
			if err != nil {
				return err
			}
			exe, _ = filepath.EvalSymlinks(exe)
			var status api.Status
			if client.Public(cmd.Context(), cfg.URL, http.MethodGet, "/api/v1/status", nil, &status) == nil && status.Version != "" && status.Version == version.Version {
				success("%s is already %s, the version your server runs", exe, version.Version)
				return nil
			}
			url := fmt.Sprintf("%s/download/bat-%s-%s%s", cfg.URL, runtime.GOOS, runtime.GOARCH, executableSuffix)
			req, _ := http.NewRequestWithContext(cmd.Context(), http.MethodGet, url, nil)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return fmt.Errorf("download %s: %s", url, resp.Status)
			}
			if err := replaceBinary(exe, resp.Body); err != nil {
				return err
			}
			addEntAlias(exe)
			if status.Version != "" {
				success("updated %s (%s → %s)", exe, version.Version, status.Version)
				return nil
			}
			success("updated %s (was %s)", exe, version.Version)
			return nil
		},
	}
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
	tmp, err := os.CreateTemp(filepath.Dir(exe), ".bat-update-*")
	if errors.Is(err, fs.ErrPermission) {
		return replaceBinaryWithSudo(exe, body)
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
