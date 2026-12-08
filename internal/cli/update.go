package cli

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"

	"github.com/spf13/cobra"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/client"
	"github.com/anforsm/bat.dev/internal/version"
)

func updateCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "update",
		GroupID: "admin",
		Short:   "Update this bat binary to the version your server runs",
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
			url := fmt.Sprintf("%s/download/bat-%s-%s", cfg.URL, runtime.GOOS, runtime.GOARCH)
			req, _ := http.NewRequestWithContext(cmd.Context(), http.MethodGet, url, nil)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return fmt.Errorf("download %s: %s", url, resp.Status)
			}
			tmp, err := os.CreateTemp(filepath.Dir(exe), ".bat-update-*")
			if err != nil {
				return fmt.Errorf("cannot write next to %s: %w", exe, err)
			}
			if _, err := io.Copy(tmp, resp.Body); err != nil {
				tmp.Close()
				os.Remove(tmp.Name())
				return err
			}
			tmp.Close()
			os.Chmod(tmp.Name(), 0o755)
			if err := os.Rename(tmp.Name(), exe); err != nil {
				os.Remove(tmp.Name())
				return err
			}
			var status api.Status
			if client.Public(cmd.Context(), cfg.URL, http.MethodGet, "/api/v1/status", nil, &status) == nil && status.Version != "" {
				success("updated %s (%s → %s)", exe, version.Version, status.Version)
				return nil
			}
			success("updated %s (was %s)", exe, version.Version)
			return nil
		},
	}
}
