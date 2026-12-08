package worker

import (
	"bytes"
	"errors"
	"fmt"
	"io"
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
  - [cloud-init-per, instance, bat-fork-identity, sh, -c, "rm -f /etc/ssh/ssh_host_* /var/lib/dbus/machine-id && od -An -N16 -tx1 /dev/urandom | tr -d ' \\n' > /etc/machine-id && ssh-keygen -A"]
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
	if m.alive(src) {
		thaw, err := freezeRoot(srcDir)
		if err != nil {
			return fmt.Errorf("could not pause writes on %s to copy its disk: %w", src.Name, err)
		}
		defer thaw()
	}
	out, err := exec.Command("cp", "--reflink=auto", "--sparse=always", filepath.Join(srcDir, src.Disk), filepath.Join(dstDir, src.Disk)).CombinedOutput()
	if err != nil {
		return fmt.Errorf("copy disk: %v: %s", err, strings.TrimSpace(string(out)))
	}
	v.Disk, v.Base, v.Boot, v.ForkOf = src.Disk, src.Base, src.Boot, src.ID
	v.DiskGB = max(v.DiskGB, src.DiskGB)
	return nil
}

func freezeRoot(dir string) (thaw func(), err error) {
	conn, err := DialVsock(dir, agentproto.VsockPort, 5*time.Second)
	if err != nil {
		return nil, err
	}
	release, hold := io.Pipe()
	signal := &lineWatcher{want: freezeSignal, seen: make(chan struct{})}
	var stderr bytes.Buffer
	exited := make(chan error, 1)
	go func() {
		code, err := agentproto.RunExec(conn, agentproto.Exec{
			Cmd:  []string{"bash", "-c", fmt.Sprintf("sync && fsfreeze -f / || exit 1; echo %s; read -r -t %d _; fsfreeze -u /", freezeSignal, freezeLimitSeconds)},
			User: "root",
		}, agentproto.ExecIO{Stdin: release, Stdout: signal, Stderr: &stderr})
		if err == nil && code != 0 {
			err = fmt.Errorf("fsfreeze exited with %d: %s", code, strings.TrimSpace(stderr.String()))
		}
		exited <- err
	}()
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
		return finish, nil
	case err := <-exited:
		conn.Close()
		if err == nil {
			err = errors.New("the filesystem was not frozen")
		}
		return nil, err
	case <-time.After(2 * time.Minute):
		finish()
		return nil, errors.New("timed out flushing the disk")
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
