package agent

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/anforsm/bat.dev/internal/selfupdate"
)

const scopeProbeRetry = time.Minute

type scopeLauncher struct {
	mu         sync.Mutex
	checkedAt  time.Time
	systemdRun string
	setpriv    string
}

var sessionScopes scopeLauncher

func (s *scopeLauncher) available() (string, string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.systemdRun != "" {
		return s.systemdRun, s.setpriv, true
	}
	if !s.checkedAt.IsZero() && time.Since(s.checkedAt) < scopeProbeRetry {
		return "", "", false
	}
	s.checkedAt = time.Now()
	if os.Getuid() != 0 {
		return "", "", false
	}
	if st, err := os.Stat("/run/systemd/system"); err != nil || !st.IsDir() {
		return "", "", false
	}
	run, err := exec.LookPath("systemd-run")
	if err != nil {
		return "", "", false
	}
	priv, err := exec.LookPath("setpriv")
	if err != nil {
		return "", "", false
	}
	if exec.Command(run, scopeArgv("true")...).Run() != nil {
		return "", "", false
	}
	s.systemdRun, s.setpriv = run, priv
	return run, priv, true
}

func scopeArgv(argv ...string) []string {
	return append([]string{"--scope", "--quiet", "--collect", "--slice=" + selfupdate.SessionSlice, "--property=OOMPolicy=continue", "--"}, argv...)
}

func dropPrivileges(setpriv string, acc account) []string {
	args := []string{setpriv, "--reuid=" + strconv.FormatUint(uint64(acc.uid), 10), "--regid=" + strconv.FormatUint(uint64(acc.gid), 10)}
	if len(acc.gids) == 0 {
		args = append(args, "--clear-groups")
	} else {
		groups := make([]string, len(acc.gids))
		for i, g := range acc.gids {
			groups[i] = strconv.FormatUint(uint64(g), 10)
		}
		args = append(args, "--groups="+strings.Join(groups, ","))
	}
	return append(args, "--")
}

func scopedCommand(run, setpriv string, path string, args []string, acc account, agentUID uint32) []string {
	var argv []string
	if acc.uid != agentUID {
		argv = dropPrivileges(setpriv, acc)
	}
	argv = append(argv, path)
	argv = append(argv, args...)
	return append([]string{run}, scopeArgv(argv...)...)
}

func inSessionScope(cmd *exec.Cmd, acc account) bool {
	run, setpriv, ok := sessionScopes.available()
	if !ok {
		return false
	}
	cmd.Args = scopedCommand(run, setpriv, cmd.Path, cmd.Args[1:], acc, uint32(os.Getuid()))
	cmd.Path = run
	return true
}
