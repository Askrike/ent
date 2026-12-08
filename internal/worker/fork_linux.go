package worker

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/anforsm/bat.dev/internal/agentproto"
)

const (
	freezeLimitSeconds = 600
	freezeSignal       = "frozen"
)

const forkIdentityBootcmd = `bootcmd:
  - [cloud-init-per, instance, bat-fork-identity, sh, -c, "rm -f /etc/ssh/ssh_host_* /var/lib/dbus/machine-id /home/*/.config/*/Singleton* /home/*/.claude/sessions/*.json && od -An -N16 -tx1 /dev/urandom | tr -d ' \\n' > /etc/machine-id && ssh-keygen -A"]
`

func (m *Manager) copyDiskFrom(v *VM, sourceID string) error {
	src, err := m.get(sourceID)
	if err != nil {
		return err
	}
	src.mu.Lock()
	defer src.mu.Unlock()
	if src.Disk == "" {
		return fmt.Errorf("%s has no disk to fork", src.Name)
	}
	srcDir, dstDir := m.dir(src.ID), m.dir(v.ID)
	if src.Boot == BootKernel {
		if err := linkOrCopy(filepath.Join(srcDir, "vmlinuz"), filepath.Join(dstDir, "vmlinuz")); err != nil {
			return err
		}
	}
	held := func() bool { return true }
	if m.alive(src) {
		freeze, err := freezeRoot(srcDir)
		if err != nil {
			return fmt.Errorf("could not pause writes on %s to copy its disk: %w", src.Name, err)
		}
		defer freeze.thaw()
		held = freeze.held
	}
	dst := filepath.Join(dstDir, src.Disk)
	out, err := exec.Command("cp", "--reflink=auto", "--sparse=always", filepath.Join(srcDir, src.Disk), dst).CombinedOutput()
	if err != nil {
		os.Remove(dst)
		return fmt.Errorf("copy disk: %v: %s", err, strings.TrimSpace(string(out)))
	}
	if !held() {
		os.Remove(dst)
		return fmt.Errorf("%s resumed writing before its disk was copied (a sandbox stays paused for at most %d minutes); try again", src.Name, freezeLimitSeconds/60)
	}
	v.Disk, v.Base, v.Boot, v.ForkOf = src.Disk, src.Base, src.Boot, src.ID
	v.DiskGB = max(v.DiskGB, src.DiskGB)
	return nil
}

type frozenRoot struct {
	thaw func()
	held func() bool
}

const freezeMarker = "/run/bat-fork-freeze"

func freezeScript(token, marker string, limitSeconds int) string {
	return fmt.Sprintf(`marker=%[4]s
echo %[1]s > "$marker"
trap 'fsfreeze -u / 2>/dev/null; rm -f "$marker"' EXIT HUP INT TERM
setsid -f sh -c 'sleep %[2]d; [ "$(cat %[4]s 2>/dev/null)" = %[1]s ] && fsfreeze -u / 2>/dev/null' </dev/null >/dev/null 2>&1
sync && fsfreeze -f / || exit 1
echo %[3]s
read -r -t %[2]d _ <&0 &
wait $!`, token, limitSeconds, freezeSignal, marker)
}

func freezeRoot(dir string) (frozenRoot, error) {
	conn, err := DialVsock(dir, agentproto.VsockPort, 5*time.Second)
	if err != nil {
		return frozenRoot{}, err
	}
	release, hold := io.Pipe()
	signal := &lineWatcher{want: freezeSignal, seen: make(chan struct{})}
	var stderr bytes.Buffer
	exited := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		code, err := agentproto.RunExec(conn, agentproto.Exec{
			Cmd:  []string{"bash", "-c", freezeScript(freezeToken(), freezeMarker, freezeLimitSeconds)},
			User: "root",
		}, agentproto.ExecIO{Stdin: release, Stdout: signal, Stderr: &stderr})
		if err == nil && code != 0 {
			err = fmt.Errorf("fsfreeze exited with %d: %s", code, strings.TrimSpace(stderr.String()))
		}
		exited <- err
	}()
	held := func() bool {
		select {
		case <-done:
			return false
		default:
			return true
		}
	}
	finish := func() {
		hold.Close()
		select {
		case <-exited:
		case <-time.After(30 * time.Second):
		}
		conn.Close()
	}
	select {
	case <-signal.seen:
		return frozenRoot{thaw: finish, held: held}, nil
	case err := <-exited:
		conn.Close()
		if err == nil {
			err = errors.New("the filesystem was not frozen")
		}
		return frozenRoot{}, err
	case <-time.After(2 * time.Minute):
		finish()
		return frozenRoot{}, errors.New("timed out flushing the disk")
	}
}

type lineWatcher struct {
	want string
	seen chan struct{}
	buf  strings.Builder
	once sync.Once
}

func (l *lineWatcher) Write(p []byte) (int, error) {
	l.buf.Write(p)
	if strings.Contains(l.buf.String(), l.want) {
		l.once.Do(func() { close(l.seen) })
	}
	return len(p), nil
}

func freezeToken() string {
	b := make([]byte, 12)
	rand.Read(b)
	return hex.EncodeToString(b)
}
