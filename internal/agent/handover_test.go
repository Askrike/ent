package agent

import (
	"bufio"
	"net"
	"os"
	"os/exec"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/anforsm/bat.dev/internal/agentproto"
)

func TestDrainPolicyCutsOnlyReattachableStreamsEarly(t *testing.T) {
	p := drainPolicy{reattachIdle: 30 * time.Second, reattachMax: 15 * time.Minute, max: 24 * time.Hour}
	start := time.Now()
	cases := []struct {
		name    string
		stream  streamInfo
		elapsed time.Duration
		want    bool
	}{
		{"busy terminal shortly after handover", streamInfo{reattach: true, lastActive: start.Add(time.Minute)}, time.Minute, false},
		{"quiet terminal", streamInfo{reattach: true, lastActive: start}, time.Minute, true},
		{"busy terminal at the cap", streamInfo{reattach: true, lastActive: start.Add(15 * time.Minute)}, 15 * time.Minute, true},
		{"quiet exec", streamInfo{lastActive: start}, time.Hour, false},
		{"exec past a day", streamInfo{lastActive: start.Add(24 * time.Hour)}, 24 * time.Hour, true},
	}
	for _, c := range cases {
		if got := p.cut(c.stream, start, start.Add(c.elapsed)); got != c.want {
			t.Errorf("%s: cut = %v, want %v", c.name, got, c.want)
		}
	}
	if !p.done(0, start, start) || p.done(1, start, start.Add(time.Hour)) || !p.done(1, start, start.Add(24*time.Hour)) {
		t.Fatal("drain should end when nothing is open or after the cap")
	}
}

func TestStreamSetCountsOnlyExecAndTCP(t *testing.T) {
	var s streamSet
	a, _ := net.Pipe()
	b, _ := net.Pipe()
	c, _ := net.Pipe()
	exec := s.add(a)
	exec.classify(agentproto.Request{Op: agentproto.OpExec, Reattach: true})
	tcp := s.add(b)
	tcp.classify(agentproto.Request{Op: agentproto.OpTCP})
	resume := s.add(c)
	resume.classify(agentproto.Request{Op: agentproto.OpResume})
	if s.open() != 2 || s.handlers() != 3 {
		t.Fatalf("open=%d handlers=%d", s.open(), s.handlers())
	}
	if !exec.info().reattach || tcp.info().reattach {
		t.Fatal("reattach flag not recorded per stream")
	}
	s.remove(exec)
	if s.open() != 1 {
		t.Fatalf("open=%d after removing the exec", s.open())
	}
}

func TestStreamSetDrainClosesIdleReattachableStreams(t *testing.T) {
	var s streamSet
	server, client := net.Pipe()
	tc := s.add(server)
	tc.classify(agentproto.Request{Op: agentproto.OpExec, Reattach: true})
	go func() {
		buf := make([]byte, 1)
		client.Read(buf)
		s.remove(tc)
	}()
	done := make(chan struct{})
	go func() {
		s.drain(drainPolicy{reattachIdle: 50 * time.Millisecond, reattachMax: time.Hour, max: time.Hour}, 10*time.Millisecond)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("drain did not close the idle reattachable stream")
	}
}

func handshake(t *testing.T, conn net.Conn, req agentproto.Request) agentproto.Response {
	t.Helper()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	if err := agentproto.WriteJSONLine(conn, req); err != nil {
		t.Fatal(err)
	}
	var resp agentproto.Response
	if err := agentproto.ReadJSONLine(bufio.NewReader(conn), &resp); err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestNewAgentForwardsResumesToTheDrainingAgent(t *testing.T) {
	defer func(dir string) { DrainDir = dir }(DrainDir)
	DrainDir = t.TempDir()
	old := New()
	ln, err := old.listenDrain()
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go old.serveDrain(ln)

	first, err := net.Dial("unix", old.drainPath)
	if err != nil {
		t.Fatal(err)
	}
	opened := handshake(t, first, agentproto.Request{Op: agentproto.OpResume, Resume: &agentproto.Resume{}})
	if !opened.OK || opened.Session == "" {
		t.Fatalf("could not open a session on the old agent: %+v", opened)
	}
	first.Close()

	fresh := New()
	server, client := net.Pipe()
	go fresh.handle(server)
	resumed := handshake(t, client, agentproto.Request{Op: agentproto.OpResume, Resume: &agentproto.Resume{ID: opened.Session}})
	if !resumed.OK || resumed.Session != opened.Session {
		t.Fatalf("resume through the new agent: %+v", resumed)
	}
	client.Close()

	server, client = net.Pipe()
	go fresh.handle(server)
	unknown := handshake(t, client, agentproto.Request{Op: agentproto.OpResume, Resume: &agentproto.Resume{ID: "nope"}})
	if unknown.OK || unknown.Error != "session expired" {
		t.Fatalf("unknown session: %+v", unknown)
	}
}

func TestStatusAdvertisesHandoverAndStreams(t *testing.T) {
	a := New()
	resp := a.status()
	if !resp.Handover || resp.Streams == nil || *resp.Streams != 0 {
		t.Fatalf("status %+v", resp)
	}
}

func TestUnitFromCgroup(t *testing.T) {
	cases := map[string]string{
		"0::/system.slice/bat-agent.service\n":       "bat-agent.service",
		"0::/system.slice/bat-agent-test.service":    "bat-agent-test.service",
		"0::/bat.slice/bat-sessions.slice/x.scope\n": "bat-agent.service",
		"": "bat-agent.service",
	}
	for in, want := range cases {
		if got := unitFromCgroup(in); got != want {
			t.Errorf("unitFromCgroup(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPassingTheListenerToANewProcessKeepsAcceptInterruptible(t *testing.T) {
	ln, err := ListenTCP("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	passed, err := ln.inheritable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command("true")
	child.ExtraFiles = []*os.File{passed}
	if err := child.Run(); err != nil {
		t.Fatal(err)
	}
	passed.Close()

	raw, err := ln.Listener.(*net.TCPListener).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var flags int
	raw.Control(func(fd uintptr) { flags, _ = unix.FcntlInt(fd, unix.F_GETFL, 0) })
	if flags&unix.O_NONBLOCK == 0 {
		t.Fatal("handing the listener to a child put it in blocking mode")
	}

	client, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	served, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	served.Close()
	accepted := make(chan error, 1)
	go func() {
		_, err := ln.Accept()
		accepted <- err
	}()
	time.Sleep(100 * time.Millisecond)
	closed := make(chan struct{})
	go func() {
		ln.Close()
		close(closed)
	}()
	select {
	case <-accepted:
	case <-time.After(3 * time.Second):
		t.Fatal("Accept kept waiting after the listener was closed")
	}
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not return")
	}
}
