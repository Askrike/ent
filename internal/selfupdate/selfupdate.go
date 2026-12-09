package selfupdate

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const (
	AgentPath             = "/usr/local/bin/bat-agent"
	AgentUnit             = "bat-agent.service"
	LoadAgentPath         = "/usr/local/lib/bat/load-agent"
	SupersededSeedPath    = "/var/lib/bat/superseded-seed-agent"
	SessionSlice          = "bat-sessions.slice"
	SignalHandoverCommand = "signal-handover"
	InstallCommand        = "install-update"
)

var (
	HandoverReadyPath = "/run/bat/agent-handover-ready"
	UnitPath          = "/etc/systemd/system/" + AgentUnit
	UnitDropInPath    = "/etc/systemd/system/" + AgentUnit + ".d/10-handover.conf"
)

const UnitDropIn = `[Service]
NotifyAccess=all
ExecReload=/usr/local/bin/bat-agent signal-handover $MAINPID
`

func EnsureUnitDropIn() (bool, error) {
	if _, err := os.Stat(UnitPath); err != nil {
		return false, err
	}
	if current, err := os.ReadFile(UnitDropInPath); err == nil && bytes.Equal(current, []byte(UnitDropIn)) {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(UnitDropInPath), 0o755); err != nil {
		return false, err
	}
	if err := writeFileAtomic(UnitDropInPath, []byte(UnitDropIn), 0o644); err != nil {
		return false, err
	}
	if out, err := exec.Command("systemctl", "daemon-reload").CombinedOutput(); err != nil {
		return true, fmt.Errorf("systemctl daemon-reload: %v: %s", err, bytes.TrimSpace(out))
	}
	return true, nil
}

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
	return writeFileAtomic(path, data, 0o755)
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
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

func InstallScript(version, sum string, handover bool) string {
	flag := ""
	if handover {
		flag = " --handover"
	}
	dir := filepath.Dir(AgentPath)
	return fmt.Sprintf(`set -eu
tmp="$(mktemp %s/.bat-agent-update.XXXXXX)"
trap 'rm -f "$tmp"' EXIT
cat > "$tmp"
chmod 0755 "$tmp"
"$tmp" %s --version %s --sha256 %s%s "$tmp"
`, dir, InstallCommand, shellQuote(version), shellQuote(sum), flag)
}

func shellQuote(v string) string {
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

func MarkHandoverReady(pid int) error {
	if err := os.MkdirAll(filepath.Dir(HandoverReadyPath), 0o755); err != nil {
		return err
	}
	return writeFileAtomic(HandoverReadyPath, []byte(strconv.Itoa(pid)+"\n"), 0o644)
}

func HandoverReady(pid int) bool {
	b, err := os.ReadFile(HandoverReadyPath)
	if err != nil {
		return false
	}
	marked, err := strconv.Atoi(strings.TrimSpace(string(b)))
	return err == nil && pid > 0 && marked == pid
}

func SignalHandover(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: bat-agent %s <main-pid>", SignalHandoverCommand)
	}
	pid, err := strconv.Atoi(args[0])
	if err != nil {
		return fmt.Errorf("main pid %q: %w", args[0], err)
	}
	if !HandoverReady(pid) {
		return fmt.Errorf("the running agent (pid %d) cannot hand over; restart it instead", pid)
	}
	return syscall.Kill(pid, syscall.SIGHUP)
}
