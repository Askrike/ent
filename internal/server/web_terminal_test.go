package server

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
)

func TestWebTerminalSessionIsNamedPerUser(t *testing.T) {
	cases := map[string]string{
		"uAbc123":   "web-uAbc123",
		"u:1.2 'x'": "web-u-1-2--x-",
		"":          "web",
	}
	for id, want := range cases {
		if got := webTerminalSession(id); got != want {
			t.Errorf("webTerminalSession(%q) = %q, want %q", id, got, want)
		}
	}
}

func TestWebTerminalScriptAttachesToTheSameTmuxSession(t *testing.T) {
	script := webTerminalScript("web-u1", false)
	for _, want := range []string{
		"exec tmux -L ent-web start-server",
		"set-option -g history-limit 50000",
		"set-option -g mouse on",
		"set-option -g status off",
		"new-session -A -s 'web-u1'",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("script lacks %q:\n%s", want, script)
		}
	}
	if strings.Contains(script, "kill-session") {
		t.Errorf("reattaching must not end the shell:\n%s", script)
	}
	if fresh := webTerminalScript("web-u1", true); !strings.HasPrefix(fresh, "tmux -L ent-web kill-session -t '=web-u1' ") {
		t.Errorf("a fresh shell must end the old session first:\n%s", fresh)
	}
}

type ptyRun struct {
	t      *testing.T
	cmd    *exec.Cmd
	tty    *os.File
	mu     sync.Mutex
	output bytes.Buffer
	done   chan struct{}
}

func startWebTerminal(t *testing.T, env []string, fresh bool) *ptyRun {
	t.Helper()
	cmd := exec.Command("bash", "-c", webTerminalScript("web-test", fresh))
	cmd.Env = env
	tty, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 24, Cols: 80})
	if err != nil {
		t.Fatal(err)
	}
	run := &ptyRun{t: t, cmd: cmd, tty: tty, done: make(chan struct{})}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := tty.Read(buf)
			run.mu.Lock()
			run.output.Write(buf[:n])
			run.mu.Unlock()
			if err != nil {
				close(run.done)
				return
			}
		}
	}()
	return run
}

func (r *ptyRun) waitFor(text string) {
	r.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		seen := strings.Contains(r.output.String(), text)
		r.mu.Unlock()
		if seen {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.t.Fatalf("never saw %q in:\n%q", text, r.output.String())
}

func (r *ptyRun) hangUp() {
	syscall.Kill(-r.cmd.Process.Pid, syscall.SIGHUP)
	r.cmd.Wait()
	r.tty.Close()
}

func TestWebTerminalKeepsItsShellAcrossConnections(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	dir, err := os.MkdirTemp("", "tmx")
	if err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "TMUX_TMPDIR="+dir, "TERM=xterm-256color", "TMUX=")
	t.Cleanup(func() {
		kill := exec.Command("tmux", "-L", webTerminalSocket, "kill-server")
		kill.Env = env
		kill.Run()
		os.RemoveAll(dir)
	})

	first := startWebTerminal(t, env, false)
	first.tty.WriteString("export MARKER=kept; for i in $(seq 1 60); do echo scroll-line-$i; done\n")
	first.waitFor("scroll-line-60")
	first.hangUp()

	history := exec.Command("tmux", "-L", webTerminalSocket, "capture-pane", "-p", "-S", "-", "-t", "=web-test:")
	history.Env = env
	if out, err := history.Output(); err != nil || !strings.Contains(string(out), "scroll-line-1\n") {
		t.Fatalf("the shell's history is gone after the browser left (%v):\n%s", err, out)
	}

	capture := exec.Command("bash", "-c", webTerminalCaptureScript("web-test"))
	capture.Env = env
	out, err := capture.Output()
	if err != nil {
		t.Fatal(err)
	}
	text := trimTerminalText(string(out))
	if !strings.Contains(text, "scroll-line-1\n") || !strings.Contains(text, "scroll-line-60") {
		t.Fatalf("the captured text lacks the shell's history:\n%s", text)
	}
	if strings.HasSuffix(text, "\n") || strings.Contains(text, " \n") {
		t.Fatalf("the captured text keeps the blank padding of the screen:\n%q", text)
	}

	second := startWebTerminal(t, env, false)
	second.waitFor("scroll-line-60")
	second.tty.WriteString("echo marker-is-$MARKER\n")
	second.waitFor("marker-is-kept")
	second.hangUp()

	third := startWebTerminal(t, env, true)
	third.tty.WriteString("echo marker-is-${MARKER:-gone}\n")
	third.waitFor("marker-is-gone")
	third.hangUp()
}

func TestWebTerminalCaptureJoinsWrappedLinesOfTheCallersSession(t *testing.T) {
	script := webTerminalCaptureScript("web-u1")
	for _, want := range []string{"tmux -L ent-web capture-pane -p -J -S -5000 -t '=web-u1:'", "|| true"} {
		if !strings.Contains(script, want) {
			t.Errorf("script lacks %q:\n%s", want, script)
		}
	}
}

func TestTrimTerminalTextDropsScreenPadding(t *testing.T) {
	got := trimTerminalText("$ ls   \nfile  \n$ \n\n\n")
	if got != "$ ls\nfile\n$" {
		t.Errorf("trimTerminalText = %q", got)
	}
}
