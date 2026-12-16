package worker

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/release"
)

const (
	selfUpdateInterval   = 30 * time.Minute
	selfUpdateRetryAfter = 6 * time.Hour
	selfUpdateUnit       = "ent-worker-update"
)

var errUnverifiedWorkerBinary = errors.New("the control plane's worker binary is not verified")

func (p Paths) UpdateDir() string          { return filepath.Join(p.Root, "update") }
func (p Paths) StagedWorker() string       { return filepath.Join(p.UpdateDir(), "ent") }
func (p Paths) FailedWorkerUpdate() string { return filepath.Join(p.UpdateDir(), "failed") }

type failedUpdate struct {
	Sum string
	At  time.Time
}

func (f failedUpdate) String() string {
	return f.Sum + " " + strconv.FormatInt(f.At.Unix(), 10)
}

func parseFailedUpdate(s string) (failedUpdate, bool) {
	sum, at, ok := strings.Cut(strings.TrimSpace(s), " ")
	if !ok || sum == "" {
		return failedUpdate{}, false
	}
	unix, err := strconv.ParseInt(at, 10, 64)
	if err != nil {
		return failedUpdate{}, false
	}
	return failedUpdate{Sum: sum, At: time.Unix(unix, 0)}, true
}

func readFailedUpdate(p Paths) (failedUpdate, bool) {
	b, err := os.ReadFile(p.FailedWorkerUpdate())
	if err != nil {
		return failedUpdate{}, false
	}
	return parseFailedUpdate(string(b))
}

func recordFailedUpdate(p Paths, sum string, at time.Time) error {
	if err := os.MkdirAll(p.UpdateDir(), 0o700); err != nil {
		return err
	}
	return os.WriteFile(p.FailedWorkerUpdate(), []byte(failedUpdate{Sum: sum, At: at}.String()+"\n"), 0o600)
}

func wantSelfUpdate(ownVersion, ownSum, offeredSum string, failed failedUpdate, haveFailed bool, now time.Time) bool {
	if ownVersion == "" || ownVersion == "dev" || ownSum == "" || offeredSum == "" || ownSum == offeredSum {
		return false
	}
	return !haveFailed || failed.Sum != offeredSum || now.Sub(failed.At) >= selfUpdateRetryAfter
}

func verifyWorkerBinary(publicKey, name string, data, sig []byte, secureURL bool) error {
	if strings.TrimSpace(publicKey) != "" {
		if len(sig) == 0 {
			return fmt.Errorf("%w: %s has no signature, and this worker only installs signed builds", errUnverifiedWorkerBinary, name)
		}
		if _, err := release.VerifyWith(publicKey, name, data, sig); err != nil {
			return fmt.Errorf("%w: %v", errUnverifiedWorkerBinary, err)
		}
		return nil
	}
	if !secureURL {
		return fmt.Errorf("%w: it came over plain http and this build has no release key to check it with", errUnverifiedWorkerBinary)
	}
	return nil
}
