package selfupdate

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	AgentPath          = "/usr/local/bin/bat-agent"
	AgentUnit          = "bat-agent.service"
	LoadAgentPath      = "/usr/local/lib/bat/load-agent"
	SupersededSeedPath = "/var/lib/bat/superseded-seed-agent"
	SessionSlice       = "bat-sessions.slice"
	InstallCommand     = "install-update"
)

func Wanted(agentVersion, serverVersion string) bool {
	return serverVersion != "" && serverVersion != "dev" && agentVersion != serverVersion
}

const LoadAgentScript = `#!/bin/sh
set -e
[ -e /run/bat/agent-loaded ] && exit 0
mkdir -p /run/bat/seed
DEV="$(blkid -L batagent 2>/dev/null || true)"
if [ -z "$DEV" ]; then
  udevadm settle --timeout=10 2>/dev/null || true
  DEV="$(blkid -L batagent 2>/dev/null || blkid -L cidata 2>/dev/null || blkid -L CIDATA 2>/dev/null || true)"
fi
if [ -n "$DEV" ]; then
  mount -o ro "$DEV" /run/bat/seed 2>/dev/null || true
  SEED=/run/bat/seed/bat-agent
  if [ -f "$SEED" ] && ! cmp -s "$SEED" ` + AgentPath + `; then
    SUM="$(sha256sum "$SEED" | cut -d' ' -f1)"
    if [ ! -x ` + AgentPath + ` ] || [ "$SUM" != "$(cat ` + SupersededSeedPath + ` 2>/dev/null)" ]; then
      install -m 0755 "$SEED" ` + AgentPath + `.new
      mv ` + AgentPath + `.new ` + AgentPath + `
    fi
  fi
  umount /run/bat/seed 2>/dev/null || true
fi
ln -sf ` + AgentPath + ` /usr/local/bin/expose
test -x ` + AgentPath + `
touch /run/bat/agent-loaded
`

func EnsureLoadAgent(path string) (bool, error) {
	current, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	if bytes.Equal(current, []byte(LoadAgentScript)) {
		return false, nil
	}
	return true, writeExecutable(path, []byte(LoadAgentScript))
}

func writeExecutable(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o755); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func FileSum(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func InstallScript(version, sum string) string {
	dir := filepath.Dir(AgentPath)
	return fmt.Sprintf(`set -eu
tmp="$(mktemp %s/.bat-agent-update.XXXXXX)"
trap 'rm -f "$tmp"' EXIT
cat > "$tmp"
chmod 0755 "$tmp"
"$tmp" %s --version %s --sha256 %s "$tmp"
`, dir, InstallCommand, shellQuote(version), shellQuote(sum))
}

func shellQuote(v string) string {
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}
