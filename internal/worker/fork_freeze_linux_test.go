package worker

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

type fakeFreeze struct {
	dir    string
	log    string
	marker string
}

func newFakeFreeze(t *testing.T) fakeFreeze {
	dir := t.TempDir()
	f := fakeFreeze{dir: dir, log: filepath.Join(dir, "calls"), marker: filepath.Join(dir, "marker")}
	script := "#!/bin/sh\necho \"$*\" >> " + f.log + "\n"
	if err := os.WriteFile(filepath.Join(dir, "fsfreeze"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f fakeFreeze) start(t *testing.T, token string, limit int) (*exec.Cmd, func()) {
	t.Helper()
	cmd := exec.Command("bash", "-c", freezeScript(token, f.marker, limit))
	cmd.Env = append(os.Environ(), "PATH="+f.dir+":"+os.Getenv("PATH"))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 64)
	n, _ := stdout.Read(buf)
	if !strings.Contains(string(buf[:n]), freezeSignal) {
		t.Fatalf("script did not report the freeze: %q", buf[:n])
	}
	return cmd, func() { stdin.Close() }
}

func (f fakeFreeze) calls() []string {
	b, _ := os.ReadFile(f.log)
	return strings.Fields(strings.ReplaceAll(string(b), "\n", " | "))
}

func (f fakeFreeze) thaws() int {
	b, _ := os.ReadFile(f.log)
	return strings.Count(string(b), "-u /")
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting: %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestFreezeThawsWhenReleased(t *testing.T) {
	f := newFakeFreeze(t)
	cmd, release := f.start(t, "a1", 30)
	release()
	cmd.Wait()
	if f.thaws() != 1 {
		t.Fatalf("calls %v", f.calls())
	}
	if _, err := os.Stat(f.marker); !os.IsNotExist(err) {
		t.Fatal("marker left behind")
	}
}

func TestFreezeThawsOnHangup(t *testing.T) {
	f := newFakeFreeze(t)
	cmd, _ := f.start(t, "a1", 30)
	start := time.Now()
	syscall.Kill(-cmd.Process.Pid, syscall.SIGHUP)
	waitFor(t, "thaw after hangup", func() bool { return f.thaws() >= 1 })
	syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	cmd.Wait()
	if waited := time.Since(start); waited > 3*time.Second {
		t.Fatalf("thawed %s after the hangup; the agent kills the script 5 s after hanging up", waited)
	}
}

func TestWatchdogThawsAfterAKill(t *testing.T) {
	f := newFakeFreeze(t)
	cmd, _ := f.start(t, "a1", 1)
	syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	cmd.Wait()
	if f.thaws() != 0 {
		t.Fatalf("thawed before the watchdog: %v", f.calls())
	}
	waitFor(t, "watchdog thaw", func() bool { return f.thaws() == 1 })
}

func TestStaleWatchdogLeavesANewerFreezeAlone(t *testing.T) {
	f := newFakeFreeze(t)
	first, release := f.start(t, "first", 1)
	release()
	first.Wait()
	second, releaseSecond := f.start(t, "second", 30)
	time.Sleep(1500 * time.Millisecond)
	if got := f.thaws(); got != 1 {
		t.Fatalf("the first freeze's watchdog thawed the second freeze: %v", f.calls())
	}
	releaseSecond()
	second.Wait()
	if f.thaws() != 2 {
		t.Fatalf("calls %v", f.calls())
	}
}
