package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Askrike/ent/internal/client"
	"github.com/Askrike/ent/internal/version"
)

const versionCheckInterval = 6 * time.Hour

type versionCheck struct {
	CheckedAt   time.Time `json:"checkedAt"`
	Server      string    `json:"server"`
	Updated     string    `json:"updated,omitempty"`
	UpdateError string    `json:"updateError,omitempty"`
}

var skipVersionCheck = map[string]bool{
	"ent server": true, "ent worker join": true, "ent worker run": true, "ent worker install-unit": true, "ent worker leave": true,
	"ent mcp": true, "ent update": true, "ent version": true, "ent login": true, "ent logout": true,
	"ent help": true, "ent completion": true, "ent __complete": true, "ent __completeNoDesc": true,
}

func versionCheckPath() string {
	return filepath.Join(filepath.Dir(client.ConfigPath()), "version-check.json")
}

func versionCheckSkipped(cmd *cobra.Command) bool {
	for c := cmd; c != nil; c = c.Parent() {
		if skipVersionCheck[c.CommandPath()] {
			return true
		}
	}
	return false
}

func loadVersionCheck() versionCheck {
	var last versionCheck
	if b, err := os.ReadFile(versionCheckPath()); err == nil {
		json.Unmarshal(b, &last)
	}
	return last
}

func saveVersionCheck(check versionCheck) {
	if b, err := json.Marshal(check); err == nil {
		os.WriteFile(versionCheckPath(), b, 0o600)
	}
}

func autoUpdateEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("ENT_AUTO_UPDATE"))) {
	case "0", "off", "false", "no":
		return false
	}
	return true
}

func warnIfOutdated(cmd *cobra.Command) {
	if version.Version == "dev" || versionCheckSkipped(cmd) {
		return
	}
	last := loadVersionCheck()
	if last.Updated != "" || last.UpdateError != "" {
		if last.Updated == version.Version {
			fmt.Fprintf(os.Stderr, "%s ent updated itself to %s\n", green("✓"), version.Version)
		} else if last.UpdateError != "" {
			fmt.Fprintf(os.Stderr, "%s ent could not update itself (%s); run %s\n", yellow("!"), last.UpdateError, cyan("ent update"))
		}
		last.Updated, last.UpdateError = "", ""
		saveVersionCheck(last)
	}
	if time.Since(last.CheckedAt) < versionCheckInterval {
		return
	}
	c, err := mustClient()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), 2*time.Second)
	defer cancel()
	st, err := c.Status(ctx)
	if err != nil {
		return
	}
	saveVersionCheck(versionCheck{CheckedAt: time.Now(), Server: st.Version})
	if !outdated(st.Version) {
		return
	}
	if autoUpdateEnabled() && startBackgroundUpdate() == nil {
		fmt.Fprintf(os.Stderr, "%s updating ent from %s to %s in the background\n", dim("↻"), version.Version, st.Version)
		return
	}
	fmt.Fprintf(os.Stderr, "%s this ent is %s but the server runs %s; run %s\n", yellow("!"), version.Version, st.Version, cyan("ent update"))
}

func startBackgroundUpdate() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, _ = filepath.EvalSymlinks(exe)
	if !dirWritable(filepath.Dir(exe)) {
		return errors.New("the ent binary is not writable by this user")
	}
	child := exec.Command(exe, "update", "--background")
	detach(child)
	if err := child.Start(); err != nil {
		return err
	}
	return child.Process.Release()
}

func runBackgroundUpdate(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	_, _, to, err := selfUpdate(ctx, true)
	check := loadVersionCheck()
	if err != nil {
		check.UpdateError = err.Error()
	} else if to != "" {
		check.Updated = to
	}
	saveVersionCheck(check)
}

func outdated(server string) bool {
	return server != "" && server != "dev" && version.Version != "dev" && server != version.Version
}
