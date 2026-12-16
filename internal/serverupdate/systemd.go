//go:build !windows

package serverupdate

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

const (
	TimerName   = "ent-update.timer"
	serviceName = "ent-update.service"
	unitDir     = "/etc/systemd/system/"
	lockPath    = "/var/lock/ent-deploy.lock"
)

func Lock() (func(), error) {
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("take the update lock (run as root): %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("another update or deploy is running on this server")
	}
	return func() { f.Close() }, nil
}

func systemdQuote(arg string) string {
	if arg != "" && !strings.ContainsAny(arg, " \t\"'\\$%;") {
		return arg
	}
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `$$`, `%`, `%%`)
	return `"` + r.Replace(arg) + `"`
}

func ServiceUnit(exe string, args []string) string {
	quoted := []string{systemdQuote(exe)}
	for _, a := range args {
		quoted = append(quoted, systemdQuote(a))
	}
	return "[Unit]\nDescription=Update ent to the newest signed build\nAfter=network-online.target\nWants=network-online.target\n\n[Service]\nType=oneshot\nExecStart=" + strings.Join(quoted, " ") + "\n"
}

func TimerUnit(every time.Duration) string {
	return fmt.Sprintf("[Unit]\nDescription=Check for ent updates every %s\n\n[Timer]\nOnBootSec=2min\nOnUnitInactiveSec=%ds\nRandomizedDelaySec=30\n\n[Install]\nWantedBy=timers.target\n", every, int(every.Seconds()))
}

func InstallTimer(exe string, args []string, every time.Duration) error {
	if err := os.WriteFile(unitDir+serviceName, []byte(ServiceUnit(exe, args)), 0o644); err != nil {
		return fmt.Errorf("write %s (run as root): %w", serviceName, err)
	}
	if err := os.WriteFile(unitDir+TimerName, []byte(TimerUnit(every)), 0o644); err != nil {
		return err
	}
	if err := systemctl("daemon-reload"); err != nil {
		return err
	}
	return systemctl("enable", "--now", TimerName)
}

func RemoveTimer() error {
	systemctl("disable", "--now", TimerName)
	for _, name := range []string{TimerName, serviceName} {
		if err := os.Remove(unitDir + name); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return systemctl("daemon-reload")
}

func systemctl(args ...string) error {
	out, err := exec.Command("systemctl", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func TimerInstalled() bool {
	_, err := os.Stat(unitDir + TimerName)
	return err == nil
}

func TimerSettings() (channel, from, publicKey string) {
	b, err := os.ReadFile(unitDir + serviceName)
	if err != nil {
		return "", "", ""
	}
	return unitSettings(string(b))
}

func StartUpdate() error {
	if out, err := exec.Command("systemctl", "start", "--no-block", serviceName).CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl start %s: %v: %s", serviceName, err, strings.TrimSpace(string(out)))
	}
	return nil
}
