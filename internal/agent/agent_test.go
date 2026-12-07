package agent

import (
	"bytes"
	"net"
	"os/user"
	"strings"
	"testing"

	"github.com/anforsm/bat.dev/internal/agentproto"
)

func startAgent(t *testing.T) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go New().Serve(ln)
	return ln.Addr().String()
}

func currentUser(t *testing.T) string {
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	return u.Username
}

func TestExecStreamsOutputAndExitCode(t *testing.T) {
	addr := startAgent(t)
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var out, errOut bytes.Buffer
	code, err := agentproto.RunExec(conn, agentproto.Exec{Shell: "cat; echo oops >&2; exit 3", User: currentUser(t), Cwd: "/tmp"}, agentproto.ExecIO{
		Stdin:  strings.NewReader("hello from stdin\n"),
		Stdout: &out,
		Stderr: &errOut,
	})
	if err != nil {
		t.Fatal(err)
	}
	if code != 3 {
		t.Fatalf("exit code = %d, want 3", code)
	}
	if !strings.Contains(out.String(), "hello from stdin") {
		t.Fatalf("stdout = %q", out.String())
	}
	if !strings.Contains(errOut.String(), "oops") {
		t.Fatalf("stderr = %q", errOut.String())
	}
}

func TestExecTTY(t *testing.T) {
	addr := startAgent(t)
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var out bytes.Buffer
	code, err := agentproto.RunExec(conn, agentproto.Exec{Cmd: []string{"/bin/sh", "-c", "tty >/dev/null && stty size"}, User: currentUser(t), Cwd: "/tmp", TTY: true, Rows: 33, Cols: 101}, agentproto.ExecIO{Stdout: &out})
	if err != nil {
		t.Fatal(err)
	}
	if code != 0 || !strings.Contains(out.String(), "33 101") {
		t.Fatalf("code=%d out=%q", code, out.String())
	}
}

func TestTCPForward(t *testing.T) {
	addr := startAgent(t)
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		c, err := echo.Accept()
		if err != nil {
			return
		}
		buf := make([]byte, 5)
		c.Read(buf)
		c.Write(bytes.ToUpper(buf))
		c.Close()
	}()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ac, _, err := agentproto.Handshake(conn, agentproto.Request{Op: agentproto.OpTCP, Port: echo.Addr().(*net.TCPAddr).Port})
	if err != nil {
		t.Fatal(err)
	}
	ac.Write([]byte("hello"))
	buf := make([]byte, 5)
	if _, err := ac.Read(buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "HELLO" {
		t.Fatalf("got %q", buf)
	}
}

func TestMergeJSON(t *testing.T) {
	got := mergeJSON(map[string]any{"a": 1.0, "nested": map[string]any{"keep": true}}, map[string]any{"b": 2.0, "nested": map[string]any{"add": "x"}})
	nested := got["nested"].(map[string]any)
	if got["a"] != 1.0 || got["b"] != 2.0 || nested["keep"] != true || nested["add"] != "x" {
		t.Fatalf("unexpected merge: %v", got)
	}
}
