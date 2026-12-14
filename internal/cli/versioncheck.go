package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/Askrike/ent/internal/client"
	"github.com/Askrike/ent/internal/version"
)

const versionCheckInterval = 24 * time.Hour

type versionCheck struct {
	CheckedAt time.Time `json:"checkedAt"`
	Server    string    `json:"server"`
}

var skipVersionCheck = map[string]bool{
	"ent server": true, "ent worker join": true, "ent worker run": true, "ent worker leave": true,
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

func warnIfOutdated(cmd *cobra.Command) {
	if version.Version == "dev" || versionCheckSkipped(cmd) {
		return
	}
	var last versionCheck
	if b, err := os.ReadFile(versionCheckPath()); err == nil {
		json.Unmarshal(b, &last)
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
	if b, err := json.Marshal(versionCheck{CheckedAt: time.Now(), Server: st.Version}); err == nil {
		os.WriteFile(versionCheckPath(), b, 0o600)
	}
	if outdated(st.Version) {
		fmt.Fprintf(os.Stderr, "%s this ent is %s but the server runs %s; run %s\n", yellow("!"), version.Version, st.Version, cyan("ent update"))
	}
}

func outdated(server string) bool {
	return server != "" && server != "dev" && version.Version != "dev" && server != version.Version
}
