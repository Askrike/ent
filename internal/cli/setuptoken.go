package cli

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"regexp"
	"sync"

	"github.com/creack/pty"
	"golang.org/x/term"
)

var claudeTokenRe = regexp.MustCompile(`sk-ant-oat[0-9A-Za-z_\-]{20,}`)

var ansiEscapeRe = regexp.MustCompile("\x1b\\[[0-9;?]*[a-zA-Z]|\x1b\\][^\x07]*\x07")

func runSetupToken() (string, error) {
	path, err := exec.LookPath("claude")
	if err != nil {
		return "", errors.New("claude is not installed on this machine")
	}
	cmd := exec.Command(path, "setup-token")
	ptmx, err := pty.Start(cmd)
	if err != nil {
		return "", err
	}
	defer ptmx.Close()
	if size, err := pty.GetsizeFull(os.Stdin); err == nil {
		pty.Setsize(ptmx, size)
	}
	if state, err := term.MakeRaw(int(os.Stdin.Fd())); err == nil {
		defer term.Restore(int(os.Stdin.Fd()), state)
	}
	go io.Copy(ptmx, os.Stdin)
	var mu sync.Mutex
	var buf bytes.Buffer
	io.Copy(io.MultiWriter(os.Stdout, writerFunc(func(p []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		return buf.Write(p)
	})), ptmx)
	cmd.Wait()
	mu.Lock()
	defer mu.Unlock()
	clean := ansiEscapeRe.ReplaceAll(buf.Bytes(), nil)
	clean = bytes.ReplaceAll(clean, []byte("\r\n"), nil)
	clean = bytes.ReplaceAll(clean, []byte("\n"), nil)
	matches := claudeTokenRe.FindAll(clean, -1)
	if len(matches) == 0 {
		return "", errors.New("could not find a token in the output of 'claude setup-token'")
	}
	return string(matches[len(matches)-1]), nil
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }
