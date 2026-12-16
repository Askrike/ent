package worker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Askrike/ent/internal/release"
	"github.com/Askrike/ent/internal/selfupdate"
	"github.com/Askrike/ent/internal/version"
)

const (
	workerServiceName    = "ent-worker.service"
	workerHealthyFor     = 30 * time.Second
	workerSignatureLimit = 64 << 10
)

var selfUpdateMu sync.Mutex

func (w *Worker) selfUpdateLoop(ctx context.Context) {
	t := time.NewTicker(selfUpdateInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			w.checkSelfUpdate(ctx)
		}
	}
}

func (w *Worker) checkSelfUpdate(ctx context.Context) {
	if !selfUpdateMu.TryLock() {
		return
	}
	defer selfUpdateMu.Unlock()
	if version.Version == "dev" || !runningAsWorkerService() || unitManagedElsewhere(systemdUnitPath) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if _, err := w.selfUpdate(ctx, false); err != nil {
		w.log.Warn("could not update this worker to the control plane's build", "err", err)
	}
}

func (w *Worker) updateNow(ctx context.Context) (bool, error) {
	switch {
	case version.Version == "dev":
		return false, errors.New("this worker runs a development build, which does not update itself")
	case !runningAsWorkerService():
		return false, errors.New("this worker does not run as the ent-worker service, so it cannot restart itself; update it by hand")
	case unitManagedElsewhere(systemdUnitPath):
		return false, errors.New("this worker's service is managed outside ent (for example by NixOS); update it there")
	}
	if !selfUpdateMu.TryLock() {
		return false, errors.New("this worker is already checking for an update; try again in a minute")
	}
	defer selfUpdateMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	return w.selfUpdate(ctx, true)
}

func (w *Worker) selfUpdate(ctx context.Context, force bool) (bool, error) {
	exe, err := workerExecutable()
	if err != nil {
		return false, err
	}
	name := "ent-linux-" + nodeInfo(w.paths).Arch
	url := w.cfg.URL + "/download/" + name
	if _, err := downloadBinary(ctx, http.DefaultClient, url, w.paths.StagedWorker()); err != nil {
		return false, err
	}
	own, err := selfupdate.FileSum(exe)
	if err != nil {
		return false, err
	}
	offered, err := selfupdate.FileSum(w.paths.StagedWorker())
	if err != nil {
		return false, err
	}
	failed, haveFailed := readFailedUpdate(w.paths)
	if force {
		haveFailed = false
	}
	if !wantSelfUpdate(version.Version, own, offered, failed, haveFailed, time.Now()) {
		return false, nil
	}
	data, err := os.ReadFile(w.paths.StagedWorker())
	if err != nil {
		return false, err
	}
	var sig []byte
	if release.Enabled() {
		if sig, err = fetchSignature(ctx, url+release.SignatureSuffix); err != nil {
			return false, err
		}
	}
	if err := verifyWorkerBinary(release.PublicKey, name, data, sig, CheckControlPlaneURL(w.cfg.URL, false) == nil); err != nil {
		return false, err
	}
	w.log.Info("the control plane runs another build; updating this worker, its sandboxes keep running", "sha256", offered)
	exec.Command("systemctl", "reset-failed", selfUpdateUnit+".service").Run()
	return true, run("systemd-run", "--quiet", "--collect", "--unit="+selfUpdateUnit, exe, "worker", "install-update", "--data", w.paths.Root, "--sha256", offered)
}

func fetchSignature(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: %s", url, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, workerSignatureLimit))
}

func InstallUpdate(root, sum string) error {
	if os.Geteuid() != 0 {
		return errors.New("must run as root")
	}
	p := Paths{Root: root}
	staged := p.StagedWorker()
	got, err := selfupdate.FileSum(staged)
	if err != nil {
		return err
	}
	if sum == "" || got != sum {
		return fmt.Errorf("%s changed since it was checked", staged)
	}
	target, err := workerExecutable()
	if err != nil {
		return err
	}
	if err := copyExecutable(target, target+".old"); err != nil {
		return fmt.Errorf("keep the current build: %w", err)
	}
	if err := copyExecutable(staged, target+".new"); err != nil {
		return err
	}
	if err := os.Rename(target+".new", target); err != nil {
		return err
	}
	if err := restartWorkerService(); err == nil && serviceStayedUp(workerServiceState, workerHealthyFor, time.Second, time.Sleep) {
		os.Remove(p.FailedWorkerUpdate())
		fmt.Fprintf(os.Stderr, "ent-worker now runs %s\n", sum)
		return nil
	}
	recordFailedUpdate(p, sum, time.Now())
	if err := os.Rename(target+".old", target); err != nil {
		return fmt.Errorf("the new build did not stay up, and restoring the old one failed: %w", err)
	}
	restartWorkerService()
	return fmt.Errorf("the new build did not stay up; restored the old one and will not retry %s for %s", sum, selfUpdateRetryAfter)
}

func copyExecutable(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, dst)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

func restartWorkerService() error {
	return run("systemctl", "restart", workerServiceName)
}

func workerServiceState() (bool, int) {
	active := exec.Command("systemctl", "is-active", "--quiet", workerServiceName).Run() == nil
	out, _ := exec.Command("systemctl", "show", "-p", "NRestarts", "--value", workerServiceName).Output()
	restarts, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	return active, restarts
}

func serviceStayedUp(state func() (bool, int), healthyFor, every time.Duration, sleep func(time.Duration)) bool {
	_, startRestarts := state()
	for waited := time.Duration(0); waited < healthyFor; waited += every {
		sleep(every)
		active, restarts := state()
		if !active || restarts != startRestarts {
			return false
		}
	}
	return true
}
