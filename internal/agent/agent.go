package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"

	"github.com/anforsm/bat.dev/internal/agentproto"
	"github.com/anforsm/bat.dev/internal/resume"
	"github.com/anforsm/bat.dev/internal/tunnel"
	"github.com/anforsm/bat.dev/internal/version"
)

const (
	EnvFile        = "/etc/bat/env"
	DefaultUser    = "user"
	provisionLog   = "/var/log/bat-provision.log"
	defaultPath    = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	userPathPrefix = "%s/.local/bin:%s/.cargo/bin:%s/go/bin:%s/.bun/bin:/usr/local/go/bin:"
)

const sessionLinger = 15 * time.Minute

type Agent struct {
	log              *slog.Logger
	envMu            sync.RWMutex
	sessions         *resume.Registry
	streams          streamSet
	drain            drainPolicy
	drainListener    net.Listener
	drainPath        string
	background       context.Context
	cancelBackground context.CancelFunc
	usage            *usageRecorder
}

func New() *Agent {
	ctx, cancel := context.WithCancel(context.Background())
	return &Agent{log: slog.Default(), sessions: resume.NewRegistry(sessionLinger), drain: defaultDrain, background: ctx, cancelBackground: cancel, usage: newUsageRecorder(UsageFile, time.Now())}
}

func (a *Agent) OpenStreams() int {
	return a.streams.open()
}

func (a *Agent) status() agentproto.Response {
	open := a.streams.open()
	return agentproto.Response{OK: true, Version: version.Version, Handover: true, Streams: &open}
}

func (a *Agent) Serve(ln net.Listener) error {
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		go a.handle(c)
	}
}

func (a *Agent) handle(raw net.Conn) {
	tracked := a.streams.add(raw)
	defer a.streams.remove(tracked)
	var c net.Conn = tracked
	defer c.Close()
	r := bufio.NewReader(c)
	c.SetReadDeadline(time.Now().Add(30 * time.Second))
	var req agentproto.Request
	if err := agentproto.ReadJSONLine(r, &req); err != nil {
		return
	}
	c.SetReadDeadline(time.Time{})
	tracked.classify(req)
	conn := &agentproto.Conn{Conn: c, R: r}
	switch req.Op {
	case agentproto.OpPing:
		agentproto.WriteJSONLine(c, a.status())
	case agentproto.OpStats:
		st := collectStats()
		st.CPU = a.usage.latestCPU()
		if req.UsageFrom != nil {
			st.Usage = a.usage.since(*req.UsageFrom)
		}
		resp := a.status()
		resp.Stats = &st
		agentproto.WriteJSONLine(c, resp)
	case agentproto.OpListening:
		agentproto.WriteJSONLine(c, agentproto.Response{OK: true, Version: version.Version, Listening: listeningPorts("/proc")})
	case agentproto.OpTCP:
		a.handleTCP(conn, req)
	case agentproto.OpResume:
		a.handleResume(conn, req)
	case agentproto.OpExec:
		if req.Exec == nil {
			fail(c, errors.New("missing exec"))
			return
		}
		a.handleExec(conn, *req.Exec)
	case agentproto.OpConfigure:
		if req.Configure == nil {
			fail(c, errors.New("missing configure"))
			return
		}
		if err := a.configure(*req.Configure); err != nil {
			fail(c, err)
			return
		}
		agentproto.WriteJSONLine(c, agentproto.Response{OK: true, Version: version.Version})
	default:
		fail(c, fmt.Errorf("unknown op %q", req.Op))
	}
}

func (a *Agent) handleResume(c *agentproto.Conn, req agentproto.Request) {
	if req.Resume == nil {
		fail(c, errors.New("missing resume"))
		return
	}
	id := req.Resume.ID
	if id == "" {
		var s *resume.Session
		id, s = a.sessions.Open()
		go a.handle(s)
	}
	err := a.sessions.Serve(id, req.Resume.Received, c, func(received uint64) error {
		return agentproto.WriteJSONLine(c, agentproto.Response{OK: true, Version: version.Version, Session: id, Received: received})
	})
	if err == resume.ErrExpired {
		if req.Resume.ID != "" && a.forwardResume(c, req) {
			return
		}
		fail(c, err)
	}
}

func fail(w io.Writer, err error) {
	agentproto.WriteJSONLine(w, agentproto.Response{OK: false, Error: err.Error()})
}

func (a *Agent) handleTCP(c *agentproto.Conn, req agentproto.Request) {
	host := req.Host
	if host == "" {
		host = "127.0.0.1"
	}
	target, err := dialerFor(host, req.Port).Dial("tcp", net.JoinHostPort(host, strconv.Itoa(req.Port)))
	if err != nil && host == "127.0.0.1" {
		target, err = net.DialTimeout("tcp", net.JoinHostPort("::1", strconv.Itoa(req.Port)), 5*time.Second)
	}
	if err != nil {
		fail(c, fmt.Errorf("nothing listening on port %d", req.Port))
		return
	}
	if err := agentproto.WriteJSONLine(c, agentproto.Response{OK: true}); err != nil {
		target.Close()
		return
	}
	tunnel.Pipe(c, target)
}

const desktopPort = 5901

func freshLoopbackAddress() *net.TCPAddr {
	return &net.TCPAddr{IP: net.IPv4(127, byte(1+rand.IntN(254)), byte(rand.IntN(256)), byte(2+rand.IntN(253)))}
}

func dialerFor(host string, port int) *net.Dialer {
	d := &net.Dialer{Timeout: 5 * time.Second}
	if host == "127.0.0.1" && port == desktopPort {
		d.LocalAddr = freshLoopbackAddress()
	}
	return d
}

func ReadEnvFile() map[string]string {
	out := map[string]string{}
	b, err := os.ReadFile(EnvFile + ".json")
	if err == nil {
		json.Unmarshal(b, &out)
	}
	return out
}

type account struct {
	name string
	uid  uint32
	gid  uint32
	home string
	gids []uint32
}

func lookupAccount(name string) (account, error) {
	if name == "" {
		name = DefaultUser
	}
	u, err := user.Lookup(name)
	if err != nil {
		return account{}, err
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	acc := account{name: u.Username, uid: uint32(uid), gid: uint32(gid), home: u.HomeDir}
	if ids, err := u.GroupIds(); err == nil {
		for _, g := range ids {
			if n, err := strconv.Atoi(g); err == nil {
				acc.gids = append(acc.gids, uint32(n))
			}
		}
	}
	return acc, nil
}

func (a *Agent) buildEnv(acc account, extra map[string]string, term string) []string {
	env := map[string]string{
		"HOME":    acc.home,
		"USER":    acc.name,
		"LOGNAME": acc.name,
		"SHELL":   "/bin/bash",
		"LANG":    "C.UTF-8",
		"LC_ALL":  "C.UTF-8",
		"PATH":    defaultPath,
	}
	if acc.name != "root" {
		h := acc.home
		env["PATH"] = fmt.Sprintf(userPathPrefix, h, h, h, h) + defaultPath
		env["XDG_RUNTIME_DIR"] = fmt.Sprintf("/run/user/%d", acc.uid)
	}
	for k, v := range ReadEnvFile() {
		env[k] = v
	}
	if _, err := os.Stat(filepath.Join(acc.home, ".claude", ".credentials.json")); err == nil {
		delete(env, "CLAUDE_CODE_OAUTH_TOKEN")
	}
	for k, v := range extra {
		env[k] = v
	}
	if term != "" {
		env["TERM"] = term
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+env[k])
	}
	return out
}

func (a *Agent) command(ex agentproto.Exec) (*exec.Cmd, error) {
	acc, err := lookupAccount(ex.User)
	if err != nil {
		return nil, err
	}
	var cmd *exec.Cmd
	switch {
	case len(ex.Cmd) > 0:
		cmd = exec.Command(ex.Cmd[0], ex.Cmd[1:]...)
	case ex.Shell != "":
		cmd = exec.Command("/bin/bash", "-lc", ex.Shell)
	default:
		cmd = exec.Command("/bin/bash", "-l")
	}
	cmd.Env = a.buildEnv(acc, ex.Env, ex.Term)
	if len(ex.Cmd) > 0 {
		for _, kv := range cmd.Env {
			if strings.HasPrefix(kv, "PATH=") {
				if p, err := lookPath(ex.Cmd[0], strings.TrimPrefix(kv, "PATH=")); err == nil {
					cmd.Path = p
				}
			}
		}
	}
	cwd := ex.Cwd
	if cwd == "" {
		cwd = acc.home
	} else if !filepath.IsAbs(cwd) {
		cwd = filepath.Join(acc.home, cwd)
	}
	if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("working directory %s does not exist", cwd)
	}
	cmd.Dir = cwd
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if !inSessionScope(cmd, acc) && acc.uid != uint32(os.Getuid()) {
		cmd.SysProcAttr.Credential = &syscall.Credential{Uid: acc.uid, Gid: acc.gid, Groups: acc.gids}
	}
	return cmd, nil
}

func lookPath(file, path string) (string, error) {
	if strings.Contains(file, "/") {
		return file, nil
	}
	for _, dir := range filepath.SplitList(path) {
		p := filepath.Join(dir, file)
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p, nil
		}
	}
	return "", exec.ErrNotFound
}

func (a *Agent) handleExec(c *agentproto.Conn, ex agentproto.Exec) {
	cmd, err := a.command(ex)
	if err != nil {
		fail(c, err)
		return
	}
	fw := agentproto.NewFrameWriter(c)
	var stdin io.WriteCloser
	var ptmx *os.File
	var outputDone sync.WaitGroup
	if ex.TTY {
		rows, cols := ex.Rows, ex.Cols
		if rows <= 0 {
			rows = 24
		}
		if cols <= 0 {
			cols = 80
		}
		cmd.SysProcAttr.Setctty = true
		ptmx, err = pty.StartWithAttrs(cmd, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)}, cmd.SysProcAttr)
		if err != nil {
			fail(c, err)
			return
		}
		stdin = ptmx
		agentproto.WriteJSONLine(c, agentproto.Response{OK: true})
		outputDone.Add(1)
		go func() {
			defer outputDone.Done()
			io.Copy(agentproto.StreamWriter{F: fw, Type: agentproto.FrameStdout}, ptmx)
		}()
	} else {
		stdinPipe, err := cmd.StdinPipe()
		if err != nil {
			fail(c, err)
			return
		}
		stdout, _ := cmd.StdoutPipe()
		stderr, _ := cmd.StderrPipe()
		if err := cmd.Start(); err != nil {
			fail(c, err)
			return
		}
		stdin = stdinPipe
		agentproto.WriteJSONLine(c, agentproto.Response{OK: true})
		outputDone.Add(2)
		go func() {
			defer outputDone.Done()
			io.Copy(agentproto.StreamWriter{F: fw, Type: agentproto.FrameStdout}, stdout)
		}()
		go func() {
			defer outputDone.Done()
			io.Copy(agentproto.StreamWriter{F: fw, Type: agentproto.FrameStderr}, stderr)
		}()
	}

	exited := make(chan struct{})
	go func() {
		for {
			t, payload, err := agentproto.ReadFrame(c)
			if err != nil {
				select {
				case <-exited:
				default:
					if cmd.Process != nil {
						syscall.Kill(-cmd.Process.Pid, syscall.SIGHUP)
						time.AfterFunc(5*time.Second, func() {
							select {
							case <-exited:
							default:
								syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
							}
						})
					}
				}
				return
			}
			switch t {
			case agentproto.FrameStdin:
				stdin.Write(payload)
			case agentproto.FrameCloseStdin:
				if ptmx == nil {
					stdin.Close()
				}
			case agentproto.FrameResize:
				var rs agentproto.Resize
				if json.Unmarshal(payload, &rs) == nil && ptmx != nil && rs.Rows > 0 && rs.Cols > 0 {
					pty.Setsize(ptmx, &pty.Winsize{Rows: uint16(rs.Rows), Cols: uint16(rs.Cols)})
				}
			case agentproto.FrameSignal:
				if sig, ok := signals[string(payload)]; ok && cmd.Process != nil {
					syscall.Kill(-cmd.Process.Pid, sig)
				}
			}
		}
	}()

	if ptmx == nil {
		outputDone.Wait()
	}
	waitErr := cmd.Wait()
	close(exited)
	if ptmx != nil {
		done := make(chan struct{})
		go func() {
			outputDone.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(500 * time.Millisecond):
		}
		ptmx.Close()
	}
	code := 0
	var st agentproto.ExitStatus
	if waitErr != nil {
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) {
			if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
				code = 128 + int(ws.Signal())
			} else {
				code = ee.ExitCode()
			}
		} else {
			code = -1
			st.Error = waitErr.Error()
		}
	}
	st.Code = code
	fw.WriteJSON(agentproto.FrameExit, st)
}

var signals = map[string]syscall.Signal{
	"INT":  syscall.SIGINT,
	"TERM": syscall.SIGTERM,
	"KILL": syscall.SIGKILL,
	"HUP":  syscall.SIGHUP,
	"QUIT": syscall.SIGQUIT,
}

func (a *Agent) configure(cfg agentproto.Configure) error {
	a.envMu.Lock()
	defer a.envMu.Unlock()
	if cfg.Env != nil {
		if err := writeEnv(cfg.Env); err != nil {
			return err
		}
		if err := followSandboxName(cfg.Env["BAT_SANDBOX_NAME"]); err != nil {
			return fmt.Errorf("hostname: %w", err)
		}
	}
	for _, f := range cfg.Files {
		if err := applyFile(f); err != nil {
			return fmt.Errorf("%s: %w", f.Path, err)
		}
	}
	if len(cfg.Commands) > 0 {
		go runCommands(cfg.Commands)
	}
	return nil
}

func writeEnv(env map[string]string) error {
	if err := os.MkdirAll(filepath.Dir(EnvFile), 0o755); err != nil {
		return err
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sh bytes.Buffer
	for _, k := range keys {
		fmt.Fprintf(&sh, "export %s=%s\n", k, shellQuote(env[k]))
	}
	b, _ := json.Marshal(env)
	if err := writeAtomic(EnvFile+".json", b, 0o640, 0, groupID("user")); err != nil {
		return err
	}
	return writeAtomic(EnvFile, sh.Bytes(), 0o640, 0, groupID("user"))
}

func groupID(name string) int {
	g, err := user.LookupGroup(name)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(g.Gid)
	return n
}

func shellQuote(v string) string {
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

func writeAtomic(path string, data []byte, mode os.FileMode, uid, gid int) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	os.Chown(tmp, uid, gid)
	os.Chmod(tmp, mode)
	return os.Rename(tmp, path)
}

func mkdirAllOwned(dir string, uid, gid int) error {
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err := mkdirAllOwned(filepath.Dir(dir), uid, gid); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	os.Chown(dir, uid, gid)
	return nil
}

func applyFile(f agentproto.File) error {
	uid, gid := 0, 0
	if f.Owner != "" {
		acc, err := lookupAccount(f.Owner)
		if err != nil {
			return err
		}
		uid, gid = int(acc.uid), int(acc.gid)
	}
	if f.Remove {
		err := os.Remove(f.Path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := mkdirAllOwned(filepath.Dir(f.Path), uid, gid); err != nil {
		return err
	}
	data := f.Content
	if f.MergeJSON {
		var existing map[string]any
		if b, err := os.ReadFile(f.Path); err == nil {
			json.Unmarshal(b, &existing)
		}
		var patch map[string]any
		if err := json.Unmarshal(f.Content, &patch); err != nil {
			return err
		}
		merged := mergeJSON(existing, patch)
		if isClaudeConfig(f.Path) {
			merged, _ = withAutocompactOfferAnswered(merged)
		}
		b, err := json.MarshalIndent(merged, "", "  ")
		if err != nil {
			return err
		}
		data = b
	}
	mode := os.FileMode(f.Mode)
	if mode == 0 {
		mode = 0o644
	}
	return writeAtomic(f.Path, data, mode, uid, gid)
}

func mergeJSON(dst, src map[string]any) map[string]any {
	if dst == nil {
		dst = map[string]any{}
	}
	for k, v := range src {
		if v == nil {
			delete(dst, k)
			continue
		}
		if sv, ok := v.(map[string]any); ok {
			if dv, ok := dst[k].(map[string]any); ok {
				dst[k] = mergeJSON(dv, sv)
				continue
			}
		}
		dst[k] = v
	}
	return dst
}

func runCommands(cmds []string) {
	f, err := os.OpenFile(provisionLog, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	if !WaitForNetwork(time.Minute) {
		fmt.Fprintln(f, "! network did not come up within a minute, running anyway")
	}
	for _, c := range cmds {
		fmt.Fprintf(f, "\n$ %s\n", c)
		cmd := exec.Command("/bin/bash", "-lc", c)
		inSessionScope(cmd, account{name: "root", uid: uint32(os.Getuid())})
		cmd.Stdout = f
		cmd.Stderr = f
		cmd.Env = append(os.Environ(), "HOME=/root", "PATH="+defaultPath)
		for k, v := range ReadEnvFile() {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		if err := cmd.Run(); err != nil {
			fmt.Fprintf(f, "! %v\n", err)
		}
	}
}
