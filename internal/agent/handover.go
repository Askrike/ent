package agent

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mdlayher/vsock"
	"golang.org/x/sys/unix"

	"github.com/anforsm/bat.dev/internal/agentproto"
	"github.com/anforsm/bat.dev/internal/selfupdate"
	"github.com/anforsm/bat.dev/internal/tunnel"
)

const (
	handoverEnv        = "BAT_AGENT_HANDOVER"
	handoverLaunchEnv  = "BAT_AGENT_HANDOVER_LAUNCH"
	handoverListenerFD = 3
	handoverReadyFD    = 4
	handoverTimeout    = 30 * time.Second
	listenerVsock      = "vsock"
	listenerTCP        = "tcp"
	defaultNotifySock  = "/run/systemd/notify"
)

var DrainDir = "/run/bat/agent-drain"

type Listener struct {
	net.Listener
	file *os.File
	kind string
}

func (l *Listener) Close() error {
	err := l.Listener.Close()
	l.file.Close()
	return err
}

func (l *Listener) inheritable() (*os.File, error) {
	raw, err := l.file.SyscallConn()
	if err != nil {
		return nil, err
	}
	dup := -1
	var dupErr error
	if err := raw.Control(func(fd uintptr) {
		dup, dupErr = unix.FcntlInt(fd, unix.F_DUPFD_CLOEXEC, 0)
	}); err != nil {
		return nil, err
	}
	if dupErr != nil {
		return nil, dupErr
	}
	return os.NewFile(uintptr(dup), "handover-listener"), nil
}

func ListenVsock(port uint32) (*Listener, error) {
	fd, err := unix.Socket(unix.AF_VSOCK, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	if err := unix.Bind(fd, &unix.SockaddrVM{CID: unix.VMADDR_CID_ANY, Port: port}); err != nil {
		unix.Close(fd)
		return nil, err
	}
	if err := unix.Listen(fd, unix.SOMAXCONN); err != nil {
		unix.Close(fd)
		return nil, err
	}
	return listenerFromFile(os.NewFile(uintptr(fd), "vsock-listener"), listenerVsock)
}

func ListenTCP(addr string) (*Listener, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	f, err := ln.(*net.TCPListener).File()
	if err != nil {
		ln.Close()
		return nil, err
	}
	return &Listener{Listener: ln, file: f, kind: listenerTCP}, nil
}

func listenerFromFile(f *os.File, kind string) (*Listener, error) {
	var ln net.Listener
	var err error
	switch kind {
	case listenerVsock:
		ln, err = vsock.FileListener(f)
	case listenerTCP:
		ln, err = net.FileListener(f)
	default:
		err = fmt.Errorf("unknown listener kind %q", kind)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return &Listener{Listener: ln, file: f, kind: kind}, nil
}

type Inherited struct {
	Listener *Listener
	ready    *os.File
}

func InheritListener() (*Inherited, error) {
	kind := os.Getenv(handoverEnv)
	if kind == "" {
		return nil, nil
	}
	os.Unsetenv(handoverEnv)
	ready := os.NewFile(handoverReadyFD, "handover-ready")
	if _, err := fmt.Fprintf(ready, "%d\n", os.Getpid()); err != nil {
		ready.Close()
		return nil, err
	}
	ln, err := listenerFromFile(os.NewFile(handoverListenerFD, "inherited-listener"), kind)
	if err != nil {
		ready.Close()
		return nil, err
	}
	return &Inherited{Listener: ln, ready: ready}, nil
}

func (in *Inherited) Ready() error {
	defer in.ready.Close()
	if underSystemd() {
		if err := becomeMainPID(ownUnit(), os.Getpid(), 5*time.Second); err != nil {
			return err
		}
	}
	_, err := in.ready.Write([]byte("ready\n"))
	return err
}

func IsHandoverLauncher() bool {
	return os.Getenv(handoverLaunchEnv) != ""
}

func LaunchHandover() error {
	os.Unsetenv(handoverLaunchEnv)
	cmd := exec.Command(agentExecutable(), os.Args[1:]...)
	cmd.Env = withoutEnv(os.Environ(), handoverLaunchEnv)
	cmd.ExtraFiles = []*os.File{os.NewFile(handoverListenerFD, "inherited-listener"), os.NewFile(handoverReadyFD, "handover-ready")}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Start()
}

type handoverChild struct {
	pid   int
	err   error
	ready bool
}

func readHandover(r *os.File, results chan<- handoverChild) {
	sc := bufio.NewScanner(r)
	var child handoverChild
	if sc.Scan() {
		child.pid, _ = strconv.Atoi(strings.TrimSpace(sc.Text()))
		results <- child
	}
	if sc.Scan() && sc.Text() == "ready" {
		child.ready = true
		results <- child
		return
	}
	child.err = errors.New("the new agent exited before it was ready")
	results <- child
}

func ManagesBootFiles() bool {
	return underSystemd() && ownUnit() == selfupdate.AgentUnit
}

func underSystemd() bool {
	return os.Getenv("INVOCATION_ID") != ""
}

func notifySocket() string {
	if s := os.Getenv("NOTIFY_SOCKET"); s != "" {
		return s
	}
	return defaultNotifySock
}

func sdNotify(state string) error {
	path := notifySocket()
	if strings.HasPrefix(path, "@") {
		path = "\x00" + path[1:]
	}
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		return err
	}
	defer conn.Close()
	_, err = conn.Write([]byte(state))
	return err
}

func NotifyStarted() {
	if underSystemd() {
		sdNotify("READY=1")
	}
}

func becomeMainPID(unit string, pid int, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		if err := sdNotify(fmt.Sprintf("MAINPID=%d\nREADY=1", pid)); err != nil {
			return fmt.Errorf("notify systemd: %w", err)
		}
		out, err := exec.Command("systemctl", "show", "-p", "MainPID", "--value", unit).Output()
		if err == nil && strings.TrimSpace(string(out)) == strconv.Itoa(pid) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("systemd did not accept pid %d as the main process of %s", pid, unit)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func ownUnit() string {
	b, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return selfupdate.AgentUnit
	}
	return unitFromCgroup(string(b))
}

func unitFromCgroup(cgroup string) string {
	for _, line := range strings.Split(strings.TrimSpace(cgroup), "\n") {
		if path, ok := strings.CutPrefix(line, "0::"); ok {
			if unit := filepath.Base(path); strings.HasSuffix(unit, ".service") {
				return unit
			}
		}
	}
	return selfupdate.AgentUnit
}

func agentExecutable() string {
	exe, err := os.Executable()
	if err != nil {
		return os.Args[0]
	}
	return strings.TrimSuffix(exe, " (deleted)")
}

func (a *Agent) Handover(ln *Listener, args []string) (int, error) {
	drain, err := a.listenDrain()
	if err != nil {
		return 0, fmt.Errorf("drain socket: %w", err)
	}
	listener, err := ln.inheritable()
	if err != nil {
		drain.Close()
		return 0, err
	}
	defer listener.Close()
	ready, readyW, err := os.Pipe()
	if err != nil {
		drain.Close()
		return 0, err
	}
	defer ready.Close()
	launcher := exec.Command(agentExecutable(), args...)
	launcher.Env = append(withoutEnv(withoutEnv(os.Environ(), handoverEnv), handoverLaunchEnv), handoverEnv+"="+ln.kind, handoverLaunchEnv+"=1")
	launcher.ExtraFiles = []*os.File{listener, readyW}
	launcher.Stdout, launcher.Stderr = os.Stdout, os.Stderr
	err = launcher.Run()
	readyW.Close()
	if err != nil {
		drain.Close()
		return 0, fmt.Errorf("launch the new agent: %w", err)
	}
	results := make(chan handoverChild, 2)
	go readHandover(ready, results)
	timeout := time.After(handoverTimeout)
	var child handoverChild
	for !child.ready && child.err == nil {
		select {
		case child = <-results:
		case <-timeout:
			child.err = errors.New("the new agent did not become ready in time")
		}
	}
	if child.err != nil {
		if child.pid > 0 {
			killProcess(child.pid)
		}
		drain.Close()
		return 0, child.err
	}
	a.drainListener = drain
	go a.serveDrain(drain)
	return child.pid, nil
}

func withoutEnv(env []string, key string) []string {
	out := env[:0:0]
	for _, kv := range env {
		if !strings.HasPrefix(kv, key+"=") {
			out = append(out, kv)
		}
	}
	return out
}

func (a *Agent) listenDrain() (net.Listener, error) {
	if err := os.MkdirAll(DrainDir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(DrainDir, fmt.Sprintf("%d-%d.sock", os.Getpid(), time.Now().UnixNano()))
	ln, err := net.Listen("unix", path)
	if err == nil {
		a.drainPath = path
	}
	return ln, err
}

func (a *Agent) serveDrain(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go a.handle(c)
	}
}

func (a *Agent) Drain() {
	a.cancelBackground()
	a.streams.drain(a.drain, time.Second)
	if a.drainListener != nil {
		a.drainListener.Close()
	}
}

func (a *Agent) forwardResume(c *agentproto.Conn, req agentproto.Request) bool {
	socks, _ := filepath.Glob(filepath.Join(DrainDir, "*.sock"))
	for _, sock := range socks {
		if sock == a.drainPath {
			continue
		}
		d, err := net.DialTimeout("unix", sock, 2*time.Second)
		if err != nil {
			continue
		}
		d.SetDeadline(time.Now().Add(10 * time.Second))
		if err := agentproto.WriteJSONLine(d, req); err != nil {
			d.Close()
			continue
		}
		r := bufio.NewReader(d)
		line, err := r.ReadBytes('\n')
		if err != nil || !bytes.Contains(line, []byte(`"ok":true`)) {
			d.Close()
			continue
		}
		d.SetDeadline(time.Time{})
		if _, err := c.Write(line); err != nil {
			d.Close()
			return true
		}
		tunnel.Pipe(c, &agentproto.Conn{Conn: d, R: r})
		return true
	}
	return false
}

func killProcess(pid int) {
	if p, err := os.FindProcess(pid); err == nil {
		p.Kill()
	}
}
