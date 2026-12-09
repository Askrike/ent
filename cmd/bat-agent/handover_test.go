package main

import (
	"bytes"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/anforsm/bat.dev/internal/agentproto"
)

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func freeAddr(t *testing.T) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

func runShell(addr, account, script string, out *lockedBuffer) (int, error) {
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		return -1, err
	}
	defer conn.Close()
	return agentproto.RunExec(conn, agentproto.Exec{Shell: script, User: account, Cwd: "/"}, agentproto.ExecIO{Stdout: out, Stderr: out})
}

func servingPID(t *testing.T, addr, account string) int {
	t.Helper()
	var out lockedBuffer
	if _, err := runShell(addr, account, "echo $PPID", &out); err != nil {
		return 0
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(out.String()))
	return pid
}

func TestHandoverKeepsOpenStreamsAndMovesNewOnesToTheNewAgent(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the agent")
	}
	me, err := user.Current()
	if err != nil {
		t.Skip(err)
	}
	dir, err := os.MkdirTemp("/tmp", "bah")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	bin := filepath.Join(dir, "bat-agent")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	addr := freeAddr(t)
	logPath := filepath.Join(dir, "agent.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close()
	logs := func() string {
		b, _ := os.ReadFile(logPath)
		return string(b)
	}
	old := exec.Command(bin, "serve", "--tcp", addr)
	old.Env = append(os.Environ(), "BAT_AGENT_DRAIN_DIR="+filepath.Join(dir, "drain"), "INVOCATION_ID=")
	old.Stdout, old.Stderr = logFile, logFile
	if err := old.Start(); err != nil {
		t.Fatal(err)
	}
	newPID := 0
	defer func() {
		old.Process.Kill()
		if newPID > 0 {
			syscall.Kill(newPID, syscall.SIGKILL)
		}
	}()
	deadline := time.Now().Add(10 * time.Second)
	for servingPID(t, addr, me.Username) != old.Process.Pid {
		if time.Now().After(deadline) {
			t.Fatalf("the agent never served\n%s", logs())
		}
		time.Sleep(50 * time.Millisecond)
	}

	var stream lockedBuffer
	streamDone := make(chan error, 1)
	go func() {
		code, err := runShell(addr, me.Username, "for i in $(seq 1 8); do echo tick $i; sleep 0.5; done", &stream)
		if err == nil && code != 0 {
			err = exec.ErrNotFound
		}
		streamDone <- err
	}()
	for !strings.Contains(stream.String(), "tick 1") {
		time.Sleep(20 * time.Millisecond)
	}
	if err := old.Process.Signal(syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}

	deadline = time.Now().Add(10 * time.Second)
	for {
		if pid := servingPID(t, addr, me.Username); pid != 0 && pid != old.Process.Pid {
			newPID = pid
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("new connections never reached a new agent\n%s", logs())
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !strings.Contains(stream.String(), "tick 8") {
		select {
		case <-streamDone:
			t.Fatalf("the open stream ended early:\n%s", stream.String())
		default:
		}
	}

	select {
	case err := <-streamDone:
		if err != nil {
			t.Fatalf("open stream failed during the handover: %v\n%s", err, stream.String())
		}
	case <-time.After(15 * time.Second):
		t.Fatal("open stream did not finish")
	}
	for i := 1; i <= 8; i++ {
		if !strings.Contains(stream.String(), "tick "+strconv.Itoa(i)+"\n") {
			t.Fatalf("stream lost output, missing tick %d:\n%s", i, stream.String())
		}
	}

	exited := make(chan error, 1)
	go func() { exited <- old.Wait() }()
	select {
	case err := <-exited:
		if err != nil {
			t.Fatalf("old agent exited with %v\n%s", err, logs())
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("old agent kept running after its streams ended\n%s", logs())
	}
	if pid := servingPID(t, addr, me.Username); pid != newPID {
		t.Fatalf("after the old agent exited, pid %d answered instead of %d", pid, newPID)
	}
}
