package cli

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Askrike/ent/internal/release"
	"github.com/Askrike/ent/internal/serverupdate"
)

const updatePublicKeyEnv = "ENT_UPDATE_PUBLIC_KEY"

type serverUpdateOptions struct {
	channel   string
	repo      string
	from      string
	publicKey string
	dir       string
	bin       string
	unit      string
	healthURL string
	force     bool
	check     bool
	timer     string
	noTimer   bool
}

func (o serverUpdateOptions) source() serverupdate.Source {
	if o.from != "" {
		return serverupdate.Source{BaseURL: o.from}
	}
	return serverupdate.GitHubSource(o.repo, o.channel)
}

func (o serverUpdateOptions) key() (string, error) {
	for _, k := range []string{o.publicKey, os.Getenv(updatePublicKeyEnv), release.PublicKey} {
		if strings.TrimSpace(k) != "" {
			return strings.TrimSpace(k), nil
		}
	}
	return "", errors.New("this build has no release public key, and ent only installs signed updates: pass --public-key or set " + updatePublicKeyEnv)
}

func (o serverUpdateOptions) timerArgs(key string) []string {
	args := []string{"server", "update", "--public-key", key, "--dir", o.dir, "--bin", o.bin, "--unit", o.unit}
	if o.from != "" {
		args = append(args, "--from", o.from)
	} else {
		args = append(args, "--channel", o.channel, "--repo", o.repo)
	}
	if o.healthURL != "" {
		args = append(args, "--health-url", o.healthURL)
	}
	return args
}

func serverUpdateCmd() *cobra.Command {
	o := serverUpdateOptions{}
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Download the newest signed build of ent and switch this server to it",
		Long: `Download the newest signed build of ent, check its signature, install it next to the
running one and restart the control plane. If the server does not come back up, the
previous version is put back.

Use --install-timer to have this server check for updates on its own.`,
		Example: "  sudo ent server update\n  sudo ent server update --channel edge --install-timer 5m\n  sudo ent server update --check",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if o.noTimer {
				return serverupdate.RemoveTimer()
			}
			key, err := o.key()
			if err != nil {
				return err
			}
			if o.timer != "" {
				every, err := time.ParseDuration(o.timer)
				if err != nil || every < time.Minute {
					return errors.New("--install-timer takes an interval of at least 1m, such as 5m or 1h")
				}
				exe, err := os.Executable()
				if err != nil {
					return err
				}
				if o.bin != "" {
					exe = o.bin
				}
				if err := serverupdate.InstallTimer(exe, o.timerArgs(key), every); err != nil {
					return err
				}
				fmt.Printf("This server now checks for updates every %s (systemctl list-timers %s).\n", every, serverupdate.TimerName)
				return nil
			}
			return runServerUpdate(cmd, o, key)
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.channel, "channel", "stable", "stable for tagged releases, or edge for every build of main")
	f.StringVar(&o.repo, "repo", "Askrike/ent", "GitHub repository whose releases hold the builds")
	f.StringVar(&o.from, "from", "", "base URL of a build instead of a GitHub release, such as a mirror")
	f.StringVar(&o.publicKey, "public-key", "", "release public key that builds must be signed with (default: env "+updatePublicKeyEnv+", then the key built into this binary)")
	f.StringVar(&o.dir, "dir", "/opt/ent", "directory the server runs from; it gets dist/ and web/")
	f.StringVar(&o.bin, "bin", "/usr/local/bin/ent", "where to install the ent binary; empty to leave it")
	f.StringVar(&o.unit, "unit", "ent-server", "systemd unit to restart; empty to skip the restart")
	f.StringVar(&o.healthURL, "health-url", "", "URL that must answer 200 after the restart, such as https://ent.example.com/healthz")
	f.BoolVar(&o.force, "force", false, "install even if the build is not newer than the running one")
	f.BoolVar(&o.check, "check", false, "only say whether an update is available")
	f.StringVar(&o.timer, "install-timer", "", "instead of updating now, install a systemd timer that updates this server at this interval, such as 5m")
	f.BoolVar(&o.noTimer, "remove-timer", false, "remove the timer that --install-timer added")
	return cmd
}

func runServerUpdate(cmd *cobra.Command, o serverUpdateOptions, key string) error {
	ctx := cmd.Context()
	unlock, err := serverupdate.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	src := o.source()
	m, err := src.Manifest(ctx, key)
	if err != nil {
		return err
	}
	current, haveCurrent := serverupdate.ReadDeployed(o.dir)
	if err := serverupdate.Newer(m, current, haveCurrent); err != nil && !o.force {
		if errors.Is(err, serverupdate.ErrUpToDate) {
			fmt.Printf("Up to date: %s (%s).\n", m.Version, current.Commit)
			return nil
		}
		return err
	}
	if o.check {
		fmt.Printf("Update available: %s (%s).\n", m.Version, m.Commit)
		return nil
	}
	in := serverupdate.Installer{Dir: o.dir, BinPath: o.bin, Unit: o.unit, Arch: runtime.GOARCH, HealthURL: o.healthURL, Log: cmd.OutOrStdout()}
	return in.Install(ctx, src, m)
}
