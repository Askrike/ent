package secretredact

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const (
	maxRedactedFile = 32 << 20
	ShimMarker      = "ent-agent redact-run"
	pipeDrainDelay  = 2 * time.Second
)

var textFileExtensions = map[string]bool{
	".yml": true, ".yaml": true, ".md": true, ".txt": true, ".log": true,
	".json": true, ".html": true, ".htm": true, ".csv": true, ".xml": true,
}

type FileScrubber struct {
	Dirs []string
	seen map[string]fileStamp
}

type fileStamp struct {
	mod  time.Time
	size int64
}

func (f *FileScrubber) Scrub(r *Redactor) {
	if r.Empty() {
		return
	}
	if f.seen == nil {
		f.seen = map[string]fileStamp{}
	}
	for _, dir := range f.Dirs {
		filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !textFileExtensions[strings.ToLower(filepath.Ext(path))] {
				return nil
			}
			info, err := d.Info()
			if err != nil || !info.Mode().IsRegular() || info.Size() > maxRedactedFile {
				return nil
			}
			stamp := fileStamp{mod: info.ModTime(), size: info.Size()}
			if f.seen[path] == stamp {
				return nil
			}
			if scrubbed, ok := scrubFile(path, info.Mode().Perm(), r); ok {
				stamp = scrubbed
			}
			f.seen[path] = stamp
			return nil
		})
	}
}

var linkedFile = regexp.MustCompile(`\]\(([^()\s"\\]+)\)`)

func (f *FileScrubber) ScrubLinked(text []byte, r *Redactor) {
	if r.Empty() {
		return
	}
	for _, m := range linkedFile.FindAllSubmatch(text, -1) {
		path, _, _ := strings.Cut(string(m[1]), "#")
		if !textFileExtensions[strings.ToLower(filepath.Ext(path))] {
			continue
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxRedactedFile {
			continue
		}
		scrubFile(path, info.Mode().Perm(), r)
	}
}

func scrubFile(path string, perm os.FileMode, r *Redactor) (fileStamp, bool) {
	b, err := os.ReadFile(path)
	if err != nil || !r.Contains(string(b)) {
		return fileStamp{}, false
	}
	if os.WriteFile(path, []byte(r.String(string(b))), perm) != nil {
		return fileStamp{}, false
	}
	info, err := os.Stat(path)
	if err != nil {
		return fileStamp{}, false
	}
	return fileStamp{mod: info.ModTime(), size: info.Size()}, true
}

type Source func() []string

func CollectTyped() []string {
	return Collect(Dir())
}

func ProxyMCP(out io.Writer, server io.Reader, secrets Source, files *FileScrubber) error {
	rd := bufio.NewReaderSize(server, 1<<20)
	for {
		line, err := rd.ReadBytes('\n')
		if len(line) > 0 {
			r := New(secrets())
			if files != nil {
				files.Scrub(r)
				files.ScrubLinked(line, r)
			}
			if _, werr := out.Write(r.JSONLine(line)); werr != nil {
				return werr
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func ServeMCP(command string, args []string, fileDirs []string, beforeExit func()) error {
	cmd := exec.Command(command, args...)
	cmd.Stdin = os.Stdin
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		beforeExit()
		return err
	}
	if err := cmd.Start(); err != nil {
		beforeExit()
		return err
	}
	forwardSignals(cmd.Process)
	files := &FileScrubber{Dirs: fileDirs}
	proxyErr := ProxyMCP(os.Stdout, stdout, CollectTyped, files)
	waitErr := cmd.Wait()
	beforeExit()
	exitLikeChild(waitErr)
	return proxyErr
}

func RunRedacted(name string, args []string, fileDirs []string) error {
	real, err := realBinary(name)
	if err != nil {
		return err
	}
	r := New(CollectTyped())
	files := &FileScrubber{Dirs: fileDirs}
	if r.Empty() {
		return syscall.Exec(real, append([]string{real}, args...), os.Environ())
	}
	cmd := exec.Command(real, args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = &lineRedactor{w: os.Stdout, r: r}
	cmd.Stderr = &lineRedactor{w: os.Stderr, r: r}
	cmd.WaitDelay = pipeDrainDelay
	if err := cmd.Start(); err != nil {
		return err
	}
	forwardSignals(cmd.Process)
	waitErr := cmd.Wait()
	cmd.Stdout.(*lineRedactor).Flush()
	cmd.Stderr.(*lineRedactor).Flush()
	files.Scrub(New(CollectTyped()))
	exitLikeChild(waitErr)
	return nil
}

type lineRedactor struct {
	w       io.Writer
	r       *Redactor
	pending []byte
}

func (l *lineRedactor) Write(p []byte) (int, error) {
	l.pending = append(l.pending, p...)
	cut := bytes.LastIndexByte(l.pending, '\n')
	if cut < 0 {
		return len(p), nil
	}
	if _, err := io.WriteString(l.w, l.r.String(string(l.pending[:cut+1]))); err != nil {
		return 0, err
	}
	l.pending = append(l.pending[:0], l.pending[cut+1:]...)
	return len(p), nil
}

func (l *lineRedactor) Flush() {
	if len(l.pending) > 0 {
		io.WriteString(l.w, l.r.String(string(l.pending)))
		l.pending = nil
	}
}

func realBinary(name string) (string, error) {
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		path := filepath.Join(dir, name)
		info, err := os.Stat(path)
		if err != nil || info.IsDir() || info.Mode().Perm()&0o111 == 0 || isShim(path) {
			continue
		}
		return path, nil
	}
	return "", fmt.Errorf("%s: command not found", name)
}

func isShim(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	return bytes.Contains(head[:n], []byte(ShimMarker))
}

func Shim(name string, fileDirs ...string) string {
	var flags strings.Builder
	for _, d := range fileDirs {
		fmt.Fprintf(&flags, " --files %s", d)
	}
	return fmt.Sprintf("#!/bin/sh\nexec /usr/local/bin/%s%s %s \"$@\"\n", ShimMarker, flags.String(), name)
}

func forwardSignals(p *os.Process) {
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	go func() {
		for s := range signals {
			p.Signal(s)
		}
	}()
}

func exitLikeChild(err error) {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		code := exit.ExitCode()
		if code < 0 {
			code = 1
		}
		os.Exit(code)
	}
}
